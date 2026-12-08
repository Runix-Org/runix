package product

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"runix/internal/launchable"
	"runix/internal/querykey"
	"runix/internal/search"
	"runix/internal/ui/searchview"
	"runix/internal/usage"
)

type searchLearningSuite struct{ suite.Suite }

func TestSearchLearningSuite(t *testing.T) { suite.Run(t, new(searchLearningSuite)) }

func (s *searchLearningSuite) TestRepairKindCarriesNonlearningActivationProvenance() {
	captured := searchview.Activation{
		Record: search.Record{
			ProviderID: "fixture", DisplayID: "app", RelevanceClass: 4, RepairKind: "layout",
		},
		Query: "ашкуащч", QueryRevision: 1, ProjectionRevision: 1,
	}
	query := rootSearchQuery(captured, &usage.Session{})
	s.True(query.Repair)
	s.Equal("layout", query.RepairKind)
	s.Equal(captured.QueryRevision, query.QueryRevision)
	s.Equal(captured.ProjectionRevision, query.ProjectionRevision)
	captured.Scope = launchable.ScopeCommands
	s.Equal(launchable.QueryContext{}, rootSearchQuery(captured, &usage.Session{}),
		"specialized collections must never teach Root Search")
}

func (s *searchLearningSuite) TestPersonalizationKeepsOriginalQueryForLazyIntentCheck() {
	ctx := context.Background()
	var gotQuery string
	var gotContext context.Context
	input := &catalogSearch{
		history: &usage.Snapshot{},
		calculatorIntent: func(callbackContext context.Context, query string) bool {
			gotContext, gotQuery = callbackContext, query
			return false
		},
	}
	personalization := input.personalization("sqrt(625)", 1)
	s.True(personalization.LayoutAllowed(ctx, "sqrt(625)"))
	s.Equal(ctx, gotContext)
	s.Equal("sqrt(625)", gotQuery)
}

func (s *searchLearningSuite) TestSuccessfulRootChoicesCommitExactIndependentRanking() {
	ctx := context.Background()
	env := usage.Environment{StateHome: s.T().TempDir()}
	calendar := launchable.Identity{ProviderID: "fixture", ItemID: "calendar"}
	calculator := launchable.Identity{ProviderID: "fixture", ItemID: "calculator"}
	obs := launchable.Identity{ProviderID: "fixture", ItemID: "obs"}
	obsidian := launchable.Identity{ProviderID: "fixture", ItemID: "obsidian"}
	store, err := usage.Open(ctx, env)
	s.Require().NoError(err)
	repairKey, eligibleRepair := querykey.Prepare("сфдсгдфещк")
	s.Require().True(eligibleRepair)
	_, err = store.SelectQueryPreference(ctx, usage.QuerySelection{
		Key: repairKey, Identity: calendar, TimeMS: time.Now().UnixMilli(),
	})
	s.Require().NoError(err)
	for range 12 {
		s.Require().NoError(store.Increment(ctx, usage.SuccessEvent{
			Identity: calendar, UnixMS: time.Now().UnixMilli(),
		}))
	}
	s.Require().NoError(store.Close(ctx))
	providerSnapshot, err := launchable.NewSnapshot(1, []launchable.Item{
		{
			ID: calendar.ItemID, Title: "Calendar", Type: "Application",
			Fields: []search.Field{{Kind: search.FieldName, Value: "Calendar"}},
		},
		{
			ID: calculator.ItemID, Title: "Calculator", Type: "Application",
			Fields: []search.Field{{Kind: search.FieldName, Value: "Calculator"}},
		},
		{
			ID: obs.ItemID, Title: "OBS Studio", Type: "Application",
			Fields: []search.Field{{Kind: search.FieldName, Value: "OBS Studio"}},
		},
		{
			ID: obsidian.ItemID, Title: "Obsidian", Type: "Application",
			Fields: []search.Field{{Kind: search.FieldName, Value: "Obsidian"}},
		},
	}, nil)
	s.Require().NoError(err)
	registry, err := launchable.NewRegistry(&projectionProvider{snapshot: providerSnapshot})
	s.Require().NoError(err)
	defer registry.Close()
	s.Require().NoError(registry.Start(ctx, func(launchable.Update) {}))
	s.Require().Eventually(func() bool { return registry.Catalog().Count() == 4 }, time.Second, time.Millisecond)
	history := testPreferenceSession(s.T(), env)
	defer history.Close()
	s.Require().Eventually(func() bool {
		return history.QueryPreferences().Known() && history.Favorites().Aliases().Known() &&
			history.Snapshot().Counts[calendar.String()] == 12
	}, time.Second, time.Millisecond)
	projection := func() *catalogSearch {
		input := newCatalogSearch(registry.Catalog(), history.Snapshot(), history.Favorites(), nil)
		input.learning = history.QueryPreferences()
		return input
	}
	first := func(query string) string {
		rows := projection().find(ctx, query)
		s.Require().NotEmpty(rows)
		return rows[0].ID
	}
	posted := make(chan func(), 1)
	controller := launchable.NewLaunchController(registry.Execute, func(deliver func()) { posted <- deliver }, nil)
	defer controller.Stop()
	controller.SetCatalog(registry.Catalog())
	controller.SetSuccessHandler(history.Success)
	controller.VisibilityChanged(true)
	choose := func(query string, id launchable.Identity, learns bool) {
		rows := projection().find(ctx, query)
		var chosen search.Record
		for _, row := range rows {
			if row.ID == id.String() {
				chosen = row
				break
			}
		}
		s.Require().NotEmpty(chosen.ID)
		before := history.Snapshot().Counts[id.String()]
		previousOperation := history.QueryPreferences().Operation().ID
		captured := searchview.Activation{
			Record: chosen, Query: query, QueryRevision: 1, ProjectionRevision: 1,
		}
		s.Require().True(controller.Submit(chosen.ID, chosen.CatalogGeneration, rootSearchQuery(captured, history)))
		select {
		case deliver := <-posted:
			deliver()
		case <-time.After(time.Second):
			s.FailNow("successful handoff did not complete")
		}
		s.Equal(before+1, history.Snapshot().Counts[id.String()])
		if learns {
			s.Require().Eventually(func() bool {
				op := history.QueryPreferences().Operation()
				return op.ID > previousOperation && !op.Pending && op.Err == nil
			}, time.Second, time.Millisecond)
		}
	}
	s.Equal(calendar.String(), first("c"))
	choose("c", calculator, true)
	choose("c", calculator, true)
	s.Equal(calculator.String(), first("c"))
	s.Equal(calendar.String(), first("ca"), "prefixes do not inherit an exact-query preference")
	s.Equal(calendar.String(), first("calendar"))
	choose("ca", calendar, true)
	s.Equal(calculator.String(), first("c"))
	choose("obs", obs, true)
	s.Equal(obsidian.String(), first("obsi"))
	cKey, ok := querykey.Prepare("c")
	s.Require().True(ok)
	beforeAlias, ok := history.QueryPreferences().Lookup(cKey, calculator)
	s.Require().True(ok)
	aliasOperation, err := history.SetAlias(calendar, "c")
	s.Require().NoError(err)
	s.Require().Eventually(func() bool {
		op := history.Aliases().Operation()
		return op.ID == aliasOperation && !op.Pending && op.Err == nil
	}, time.Second, time.Millisecond)
	s.Equal(calendar.String(), first("c"))
	choose("c", calendar, false)
	afterAlias, ok := history.QueryPreferences().Lookup(cKey, calculator)
	s.True(ok)
	s.Equal(beforeAlias, afterAlias, "alias activation cannot weaken ordinary query preferences")
	_, learnedAlias := history.QueryPreferences().Lookup(cKey, calendar)
	s.False(learnedAlias)
	beforeRepair, exists := history.QueryPreferences().Lookup(repairKey, calendar)
	s.Require().True(exists)
	choose("сфдсгдфещк", calculator, false)
	afterRepair, exists := history.QueryPreferences().Lookup(repairKey, calendar)
	s.True(exists)
	s.Equal(beforeRepair, afterRepair, "a corrected choice cannot weaken a competing learned preference")
	_, learnedRepair := history.QueryPreferences().Lookup(repairKey, calculator)
	s.False(learnedRepair)
	history.Close()
	persisted, err := usage.Open(ctx, env)
	s.Require().NoError(err)
	defer func() { s.NoError(persisted.Close(ctx)) }()
	preferences, err := persisted.LoadQueryPreferences(ctx, time.Now().UnixMilli())
	s.Require().NoError(err)
	value, ok := preferences.Lookup(cKey, calculator)
	s.True(ok)
	s.Equal(beforeAlias, value)
	counts, err := persisted.Load(ctx)
	s.Require().NoError(err)
	s.Equal(int64(3), counts[calculator].Count)
	s.Equal(int64(14), counts[calendar].Count)
	s.Equal(int64(1), counts[obs].Count)
	s.NotContains(counts, obsidian)
}
