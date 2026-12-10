package searchview

import (
	"testing"

	"github.com/stretchr/testify/suite"
	"runix/internal/launchable"
	"runix/internal/search"
)

type ActivationSuite struct{ suite.Suite }

func TestActivationSuite(t *testing.T) { suite.Run(t, new(ActivationSuite)) }

func (s *ActivationSuite) TestExactClickedIdentityAndBusyRejection() {
	var calls []Activation
	a := &Adapter{
		value: snapshot{
			Generation: 4, AppliedGeneration: 4, SelectedIndex: 0, Query: "c", QueryRevision: 7,
			SelectedID: "first", ActivationEnabled: true,
		},
		records: []search.Record{
			{ID: "first", CatalogGeneration: 10},
			{ID: "clicked", CatalogGeneration: 20, RelevanceClass: 4},
		},
	}
	selected := ""
	a.selected = func(id string) { selected = id }
	a.activate = func(captured Activation) {
		s.Equal(captured.Record.ID, selected, "activation must first select the exact clicked item")
		calls = append(calls, captured)
		a.value.Query = "ca"
		a.value.QueryRevision++
		a.value.ActivationEnabled = false
	}
	s.True(a.activateTarget("clicked", 4))
	s.False(a.activateTarget("clicked", 4))
	s.Equal([]Activation{{
		Record: search.Record{ID: "clicked", CatalogGeneration: 20, RelevanceClass: 4},
		Query:  "c", QueryRevision: 7, ProjectionRevision: 4,
	}}, calls)
}

func (s *ActivationSuite) TestCaptureTargetRequiresCurrentSelectedDisplayedRecord() {
	targetID := "selected"
	a := &Adapter{
		value: snapshot{
			Generation: 8, AppliedGeneration: 8, SelectedID: targetID,
			SelectedIndex: 1, ActivationEnabled: true,
		},
		records: []search.Record{{ID: "other"}, {ID: targetID, CatalogGeneration: 21}},
	}
	record, ok := a.CaptureTarget(targetID, 8)
	s.True(ok)
	s.Equal(search.Record{ID: targetID, CatalogGeneration: 21}, record)

	for _, scenario := range []string{
		"stale generation", "loading", "disabled", "different selection", "missing id", "removed record",
	} {
		s.Run(scenario, func() {
			candidate := *a
			candidate.records = append([]search.Record(nil), a.records...)
			id, generation := targetID, uint64(8)
			switch scenario {
			case "stale generation":
				generation = 7
			case "loading":
				candidate.value.Loading = true
			case "disabled":
				candidate.value.ActivationEnabled = false
			case "different selection":
				candidate.value.SelectedID = "other"
			case "missing id":
				id = ""
			case "removed record":
				candidate.records = candidate.records[:1]
			}
			captured, ok := candidate.CaptureTarget(id, generation)
			s.False(ok)
			s.Empty(captured)
		})
	}
}

func (s *ActivationSuite) TestExactAliasIDComesOnlyFromAcceptedExactMatches() {
	records := []search.Record{
		{ID: "prefix", AliasMatch: search.PrefixAliasMatch},
		{ID: "ordinary"},
		{ID: "exact", AliasMatch: search.ExactAliasMatch},
	}
	s.Equal("exact", exactAliasID(records))
	s.Empty(exactAliasID([]search.Record{{ID: "prefix", AliasMatch: search.PrefixAliasMatch}}))
}

func (s *ActivationSuite) TestRefreshFallsBackToNearestPreviousPosition() {
	records := []search.Record{{ID: "first"}, {ID: "next"}, {ID: "last"}}
	s.Equal(1, refreshIndex(records, "removed", 1))
	s.Equal(2, refreshIndex(records, "removed", 8))
	s.Equal(0, refreshIndex(records, "removed", -1))
	s.Equal(-1, refreshIndex(nil, "removed", 1))
	s.Equal(2, refreshIndex(records, "last", 0))
	s.Equal(0, refreshIndex([]search.Record{{ID: "last"}, {ID: "first"}}, "last", 2))
}

func (s *ActivationSuite) TestStalePressNeverActivatesReplacement() {
	for _, scenario := range []string{"replaced query", "loading", "removed identity", "missing identity"} {
		s.Run(scenario, func() {
			a := &Adapter{
				value:   snapshot{Generation: 5, AppliedGeneration: 5, ActivationEnabled: true},
				records: []search.Record{{ID: "replacement", CatalogGeneration: 30}},
			}
			calls := 0
			a.activate = func(Activation) { calls++ }
			id, generation := "replacement", uint64(5)
			switch scenario {
			case "replaced query":
				generation = 4
			case "loading":
				a.value.Loading = true
			case "removed identity":
				id = "removed"
			case "missing identity":
				id = ""
			}
			s.False(a.activateTarget(id, generation))
			s.Zero(calls)
		})
	}
}

func (s *ActivationSuite) TestCommittedTextStartsFreshSelectionButSameTextDoesNot() {
	records := []search.Record{{ID: "first"}, {ID: "last"}}
	a := &Adapter{records: records, value: snapshot{
		Query: "item", SelectedIndex: 1, SelectedID: "last", ExactAliasID: "old-owner",
	}}
	s.False(a.changeQuery("item"))
	s.Equal("last", a.value.SelectedID)
	s.False(a.value.Loading)
	for _, text := range []string{"ITEM", "ITEM ", ""} {
		a.selectRow(1)
		revision := a.value.QueryRevision
		s.True(a.changeQuery(text))
		s.Empty(a.value.ExactAliasID)
		s.Equal(revision+1, a.value.QueryRevision)
		s.Empty(a.value.SelectedID)
		s.Equal(-1, a.value.SelectedIndex)
		s.True(a.value.Loading)
		// A catalog refresh of this pending query must still choose the first fresh row.
		s.Equal(0, refreshIndex(records, a.value.SelectedID, a.value.SelectedIndex))
		s.False(a.changeQuery(text))
		s.Equal(revision+1, a.value.QueryRevision)
	}
}

func (s *ActivationSuite) TestCollectionScopeParsesShortcutGroups() {
	s.Equal(launchable.ScopeAll, collectionScope("all"))
	s.Equal(launchable.ShortcutGroupScope("work"), collectionScope("shortcuts-group:work"))
	s.Equal(launchable.ScopeAll, collectionScope("shortcuts-group:"))
}

func (s *ActivationSuite) TestObsoleteCompletionCannotReplaceCurrentProjection() {
	a := &Adapter{
		records: []search.Record{{ID: "current", TitleRanges: []search.TextRange{{Start: 3, End: 5}}}},
		value: snapshot{
			Generation: 8, AppliedGeneration: 7, Loading: true,
			SelectedIndex: -1, Query: "new",
		},
	}
	a.apply(search.Update{Generation: 7, Records: []search.Record{
		{ID: "obsolete", TitleRanges: []search.TextRange{{Start: 0, End: 2}}},
	}})
	s.Equal([]search.Record{{ID: "current", TitleRanges: []search.TextRange{{Start: 3, End: 5}}}}, a.records)
	s.True(a.value.Loading)
	s.Equal("new", a.value.Query)
	s.Empty(a.value.SelectedID)
}
