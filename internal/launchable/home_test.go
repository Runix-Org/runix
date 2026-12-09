package launchable

import (
	"context"
	"fmt"
	"testing"

	"runix/internal/search"

	"github.com/stretchr/testify/suite"
)

type HomeSuite struct{ suite.Suite }

func TestHomeSuite(t *testing.T) { suite.Run(t, new(HomeSuite)) }

func (s *HomeSuite) TestNotesRequireFavoriteOrSuccessfulOpeningOnHome() {
	app := homeRecord("desktop", "app", "Application")
	unopened := homeRecord("note", "new", "Unopened note")
	opened := homeRecord("note", "opened", "Opened note")
	pinned := homeRecord("note", "pinned", "Pinned note")
	catalog := &Catalog{records: []search.Record{unopened, app, opened, pinned}}
	rows := catalog.Home(context.Background(), []Identity{{"note", "pinned"}},
		map[string]int64{opened.ID: 1}, nil)
	s.Require().Len(rows, 3)
	s.Equal(pinned.ID, rows[0].ID)
	s.Equal("Favorites", rows[0].Section)
	s.Equal(opened.ID, rows[1].ID)
	s.Equal("Suggestions", rows[1].Section)
	s.Equal(app.ID, rows[2].ID)
	s.Equal("All Items", rows[2].Section)
}

func homeRecord(provider, item, title string) search.Record {
	return search.Record{
		ID: (Identity{provider, item}).String(), ProviderID: provider, DisplayID: item,
		Title: title, Type: "application", PrimaryAction: "launch",
	}
}

func (s *HomeSuite) TestHomeUsesWholeCatalogAndComposesOrderedSections() {
	records := make([]search.Record, 0, 205)
	for i := range 205 {
		records = append(records, homeRecord("apps", fmt.Sprintf("item-%03d", i), fmt.Sprintf("Item %03d", i)))
	}
	catalog := &Catalog{records: records}
	pins := []Identity{{"apps", "item-204"}, {"missing", "gone"}, {"apps", "item-002"}, {"apps", "item-204"}}
	counts := map[string]int64{
		records[0].ID: 8, records[1].ID: 8, records[2].ID: 100, records[203].ID: 9, records[204].ID: 1,
	}
	last := map[string]int64{records[0].ID: 10, records[1].ID: 20, records[203].ID: 30}
	got := catalog.Home(context.Background(), pins, counts, last)
	s.Require().Len(got, 205)
	s.Equal(records[204].ID, got[0].ID)
	s.Equal("Favorites", got[0].Section)
	s.True(got[0].Pinned)
	s.Equal(records[2].ID, got[1].ID)
	s.Equal("Favorites", got[1].Section)
	s.Equal(records[203].ID, got[2].ID)
	s.Equal("Suggestions", got[2].Section)
	s.Equal(records[1].ID, got[3].ID)
	s.Equal(records[0].ID, got[4].ID)
	s.Equal("All Items", got[len(got)-1].Section)
	seen := make(map[string]bool, len(got))
	for _, record := range got {
		s.False(seen[record.ID])
		seen[record.ID] = true
	}
}

func (s *HomeSuite) TestHomeScopedIncludesEveryEligibleRecord() {
	for _, tc := range []struct {
		provider string
		scope    Scope
	}{{"desktop", ScopeApplications}, {"shortcut", ScopeShortcuts}} {
		s.Run(tc.provider, func() {
			records := make([]search.Record, 0, 206)
			for i := range 205 {
				records = append(records, homeRecord(
					tc.provider, fmt.Sprintf("item-%03d", i), fmt.Sprintf("Item %03d", i),
				))
			}
			records = append(records, homeRecord("runix", "command", "Command"))
			catalog := &Catalog{records: records}
			counts := make(map[string]int64)
			for i := range 8 {
				counts[records[i].ID] = 1
			}
			pins := []Identity{{"runix", "command"}, {tc.provider, "item-204"}}
			rows := catalog.HomeScoped(context.Background(), tc.scope, pins, counts, nil)
			s.Require().Len(rows, 205)
			s.Equal(records[204].ID, rows[0].ID)
			s.Equal("Favorites", rows[0].Section)
			s.True(rows[0].Pinned)
			seen := make(map[string]bool, len(rows))
			for i, row := range rows {
				s.Equal(tc.provider, row.ProviderID)
				s.False(seen[row.ID])
				seen[row.ID] = true
				if i > 0 && i <= SuggestionsLimit {
					s.Equal("Suggestions", row.Section)
				} else if i > SuggestionsLimit {
					s.Equal("All Items", row.Section)
				}
			}
		})
	}
}

func (s *HomeSuite) TestShortcutScopeFiltersAliasesBeforeCorrectionAndRanking() {
	shortcut := homeRecord("shortcut", "browser", "Firefox")
	other := homeRecord("runix", "literal", "friefox")
	aliased := homeRecord("shortcut", "aliased", "Unrelated")
	records := []search.Record{shortcut, other, aliased}
	catalog := &Catalog{records: records, index: search.NewIndex(records, search.DefaultPolicy())}
	catalog.byID = make(map[string]search.Record, len(records))
	for _, record := range records {
		catalog.byID[record.ID] = record
	}
	aliases := func(record search.Record) (search.Alias, bool) {
		return search.Alias{Key: "browser", Length: 7}, record.ID == other.ID || record.ID == aliased.ID
	}
	rows := catalog.SearchScoped(
		context.Background(), ScopeShortcuts, "browser", "browser", search.Personalization{}, aliases,
	)
	s.Require().Len(rows, 1)
	s.Equal(aliased.ID, rows[0].ID)
	s.Equal(search.ExactAliasMatch, rows[0].AliasMatch)
	rows = catalog.SearchScoped(context.Background(), ScopeShortcuts, "friefox", "", search.Personalization{}, nil)
	s.Require().Len(rows, 1)
	s.Equal(shortcut.ID, rows[0].ID)
	s.True(rows[0].Repair)
}

func (s *HomeSuite) TestSuggestionsTieBreakAndRefillToFive() {
	records := []search.Record{
		homeRecord("z", "unknown", "Alpha"), homeRecord("a", "unknown", "Alpha"),
		homeRecord("a", "new", "Beta"), homeRecord("a", "old", "Gamma"),
		homeRecord("a", "low", "Delta"), homeRecord("a", "extra", "Epsilon"),
		homeRecord("a", "favorite", "First"), homeRecord("a", "none", "Zulu"),
		homeRecord("a", "another", "alpha"),
	}
	counts := map[string]int64{
		records[0].ID: 4, records[1].ID: 4, records[2].ID: 4, records[3].ID: 4,
		records[4].ID: 3, records[5].ID: 2, records[6].ID: 10,
		records[8].ID: 4,
	}
	last := map[string]int64{records[2].ID: 30, records[3].ID: 20, records[4].ID: 40}
	got := (&Catalog{records: records}).Home(context.Background(), []Identity{{"a", "favorite"}}, counts, last)
	s.Require().Len(got, len(records))
	want := []string{
		records[6].ID, records[2].ID, records[3].ID, records[8].ID, records[1].ID,
		records[0].ID, records[4].ID, records[5].ID, records[7].ID,
	}
	ids := make([]string, len(got))
	for i, record := range got {
		ids[i] = record.ID
	}
	s.Equal(want, ids)
	for i := range 5 {
		s.Equal("Suggestions", got[i+1].Section)
	}
	s.Equal(records[4].ID, got[6].ID)
	s.Equal("All Items", got[6].Section)
	refilled := (&Catalog{records: records}).Home(context.Background(),
		[]Identity{{"a", "favorite"}, {"a", "another"}}, counts, last)
	s.Equal(records[4].ID, refilled[6].ID)
	s.Equal("Suggestions", refilled[6].Section)
}

func (s *HomeSuite) TestHomePresentationDoesNotChangeNonemptySearchRanking() {
	records := []search.Record{
		homeRecord("apps", "first", "Editor"), homeRecord("apps", "second", "Editor"),
		homeRecord("apps", "third", "Text Editor"),
	}
	catalog := &Catalog{records: records, index: search.NewIndex(records, search.DefaultPolicy())}
	counts := map[string]int64{records[2].ID: 50}
	before := catalog.Search(context.Background(), "editor", search.Personalization{})
	catalog.Home(context.Background(), []Identity{{"apps", "first"}}, counts, nil)
	after := catalog.Search(context.Background(), "editor", search.Personalization{})
	s.Require().Len(before, len(after))
	for i := range before {
		s.Equal(before[i].ID, after[i].ID)
		s.Empty(after[i].Section)
		s.False(after[i].Pinned)
	}
}

func (s *HomeSuite) TestEmptyGroupsAbsentPinsMixedTypesAndCancellation() {
	records := []search.Record{
		homeRecord("apps", "app", "App"), homeRecord("runix", "action", "Action"),
		homeRecord("shortcut", "url", "URL"),
	}
	records[1].Type, records[2].Type = "Command", "Shortcut"
	catalog := &Catalog{records: records}
	got := catalog.Home(context.Background(), []Identity{{"apps", "returned"}}, nil, nil)
	s.Require().Len(got, 3)
	s.Equal("Action", got[0].Title)
	s.Equal("All Items", got[0].Section)
	s.False(got[0].Pinned)
	returningPins := []Identity{{"apps", "returned"}, {"runix", "action"}}
	got = catalog.Home(context.Background(), returningPins, nil, nil)
	s.Require().Len(got, 3)
	s.Equal("Favorites", got[0].Section)
	s.Equal("action", got[0].DisplayID)
	s.Equal("All Items", got[1].Section)
	records = append(records, homeRecord("apps", "returned", "Returned"))
	got = (&Catalog{records: records}).Home(context.Background(), returningPins, nil, nil)
	s.Equal((Identity{"apps", "returned"}).String(), got[0].ID)
	s.Equal("Favorites", got[0].Section)
	s.Equal((Identity{"runix", "action"}).String(), got[1].ID)
	s.Equal("Favorites", got[1].Section)
	s.Equal("All Items", got[2].Section)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s.Nil(catalog.Home(ctx, nil, nil, nil))
	s.Nil((*Catalog)(nil).Home(context.Background(), nil, nil, nil))
}
