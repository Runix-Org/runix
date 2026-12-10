package launchable

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"runix/internal/frecency"
	"runix/internal/search"

	"github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"
)

type (
	LaunchableSuite struct{ suite.Suite }
	testProvider    struct {
		id             string
		mu             sync.Mutex
		update         func(ProviderUpdate)
		calls          []string
		closed         bool
		blockExecute   bool
		executeStarted chan struct{}
		startError     error
	}
)

func (p *testProvider) ID() string { return p.id }
func (p *testProvider) Start(_ context.Context, update func(ProviderUpdate)) error {
	p.mu.Lock()
	p.update = update
	p.mu.Unlock()
	return p.startError
}

func (p *testProvider) emit(update ProviderUpdate) {
	p.mu.Lock()
	callback := p.update
	p.mu.Unlock()
	if callback != nil {
		callback(update)
	}
}

func (p *testProvider) Execute(ctx context.Context, id string, _ uint64) (ExecutionResult, error) {
	p.mu.Lock()
	p.calls = append(p.calls, id)
	started, block := p.executeStarted, p.blockExecute
	p.mu.Unlock()
	if started != nil {
		close(started)
	}
	if !block {
		return ExecutionResult{}, nil
	}
	<-ctx.Done()
	return ExecutionResult{}, ctx.Err()
}
func (p *testProvider) Close() { p.mu.Lock(); p.closed = true; p.mu.Unlock() }
func testSnapshot(generation uint64, ids ...string) *Snapshot {
	items := make([]Item, len(ids))
	for i, id := range ids {
		items[i] = Item{ID: id, Title: id, Fields: []search.Field{{Kind: search.FieldName, Value: id}}}
	}
	snapshot, _ := NewSnapshot(generation, items, nil)
	return snapshot
}
func TestLaunchableSuite(t *testing.T) { suite.Run(t, new(LaunchableSuite)) }

func (s *LaunchableSuite) update(updates <-chan Update) Update {
	s.T().Helper()
	select {
	case update := <-updates:
		return update
	case <-time.After(time.Second):
		s.FailNow("timed out waiting for catalog update")
	}
	return Update{}
}

func (s *LaunchableSuite) target(catalog *Catalog, id Identity) Target {
	_, target, ok := catalog.Lookup(id.String())
	s.Require().True(ok)
	return target
}

func (s *LaunchableSuite) TestIdentityAndSnapshotImmutability() {
	id := Identity{ProviderID: "provider_1", ItemID: "item/with spaces"}
	parsed, err := ParseIdentity(id.String())
	s.Require().NoError(err)
	s.Equal(id, parsed)
	fields := []search.Field{{Kind: search.FieldName, Value: "before"}}
	snapshot, err := NewSnapshot(1, []Item{{ID: "one", Fields: fields}}, nil)
	s.Require().NoError(err)
	fields[0].Value = "after"
	items := snapshot.Items()
	items[0].Fields[0].Value = "mutated"
	s.Equal("before", snapshot.Items()[0].Fields[0].Value)
	_, err = NewSnapshot(1, []Item{{ID: "x"}, {ID: "x"}}, nil)
	s.Error(err)
	_, err = ParseIdentity("not-an-identity")
	s.Error(err)
}

func (s *LaunchableSuite) TestProviderAndItemValidation() {
	s.Run("invalid provider IDs", func() {
		for _, id := range []string{"", "Upper", "1provider", "bad.id"} {
			s.Run(id, func() { _, err := NewRegistry(&testProvider{id: id}); s.Error(err) })
		}
	})
	s.Run("duplicate provider IDs", func() {
		_, err := NewRegistry(&testProvider{id: "alpha"}, &testProvider{id: "alpha"})
		s.Error(err)
	})
	s.Run("duplicate item IDs", func() {
		_, err := NewSnapshot(1, []Item{{ID: "same"}, {ID: "same"}}, nil)
		s.Error(err)
	})
}

func (s *LaunchableSuite) TestRegistryIsolatesGenerationsAndRoutesByIdentity() {
	a, b := &testProvider{id: "alpha"}, &testProvider{id: "beta"}
	r, err := NewRegistry(a, b)
	s.Require().NoError(err)
	defer r.Close()
	updates := make(chan Update, 8)
	s.Require().NoError(r.Start(context.Background(), func(update Update) { updates <- update }))
	a.emit(ProviderUpdate{Snapshot: testSnapshot(1, "same")})
	first := s.update(updates)
	oldA := s.target(first.Catalog, Identity{"alpha", "same"})
	b.emit(ProviderUpdate{Snapshot: testSnapshot(7, "same")})
	second := s.update(updates)
	s.Equal(2, second.Catalog.Count())
	oldB := s.target(second.Catalog, Identity{"beta", "same"})
	_, err = r.Execute(context.Background(), oldA)
	s.NoError(err)
	_, err = r.Execute(context.Background(), oldB)
	s.NoError(err)
	a.emit(ProviderUpdate{Snapshot: testSnapshot(2, "same")})
	_, err = r.Execute(context.Background(), oldA)
	s.Error(err, "source update must stale prior target before publication")
	third := s.update(updates)
	_, updatedA, ok := third.Catalog.Lookup((Identity{"alpha", "same"}).String())
	s.Require().True(ok)
	s.Equal(uint64(2), updatedA.Generation)
	_, err = r.Execute(context.Background(), oldA)
	s.Error(err)
	_, err = r.Execute(context.Background(), oldB)
	s.NoError(err, "updating alpha must not stale beta")
	a.mu.Lock()
	aCalls := append([]string(nil), a.calls...)
	a.mu.Unlock()
	b.mu.Lock()
	bCalls := append([]string(nil), b.calls...)
	b.mu.Unlock()
	s.Equal([]string{"same"}, aCalls)
	s.Equal([]string{"same", "same"}, bCalls)
}

func (s *LaunchableSuite) TestRegistryCoalescesIconInvalidations() {
	p := &testProvider{id: "icons"}
	r, err := NewRegistry(p)
	s.Require().NoError(err)
	defer r.Close()
	updates := make(chan Update, 8)
	s.Require().NoError(r.Start(context.Background(), func(update Update) { updates <- update }))
	p.emit(ProviderUpdate{Snapshot: testSnapshot(1, "one"), InvalidatedIcons: []string{"icon-a", "icon-b"}})
	update := s.update(updates)
	s.ElementsMatch([]string{"icon-a", "icon-b"}, update.InvalidatedIcons)
}

func (s *LaunchableSuite) TestCatalogDiagnosticsAndSearchIndexReuse() {
	items := []Item{{ID: "one", Title: "Alpha", Fields: []search.Field{{Kind: search.FieldName, Value: "Alpha"}}}}
	first, err := NewSnapshot(1, items, []Diagnostic{{ProviderID: "alpha", Code: "read"}})
	s.Require().NoError(err)
	a := buildCatalog(map[string]*Snapshot{"alpha": first}, nil)
	s.Len(a.Diagnostics(), 1)
	second, err := NewSnapshot(2, items, nil)
	s.Require().NoError(err)
	b := buildCatalog(map[string]*Snapshot{"alpha": second}, a)
	s.Same(a.index, b.index)
	s.Equal(uint64(2), b.Records()[0].CatalogGeneration)
	for _, result := range [][]search.Record{
		b.Search(context.Background(), "alp", search.Personalization{}),
		b.SearchWithAliases(context.Background(), "alp", "", search.Personalization{}, nil),
	} {
		s.Require().Len(result, 1)
		s.Equal(uint64(2), result[0].CatalogGeneration)
		s.Equal([]search.TextRange{{Start: 0, End: 3}}, result[0].TitleRanges)
	}
	explained, _ := b.Explain(context.Background(), "alp", "", search.Personalization{}, nil)
	s.Require().Len(explained, 1)
	s.Equal([]search.TextRange{{Start: 0, End: 3}}, explained[0].TitleRanges)
}

func (s *LaunchableSuite) TestCatalogAliasSearchPreservesMatchAndFreshPresentation() {
	first, err := NewSnapshot(1, []Item{{ID: "app", Title: "Old name"}}, nil)
	s.Require().NoError(err)
	a := buildCatalog(map[string]*Snapshot{"provider": first}, nil)
	second, err := NewSnapshot(2, []Item{{ID: "app", Title: "New name"}}, nil)
	s.Require().NoError(err)
	b := buildCatalog(map[string]*Snapshot{"provider": second}, a)
	lookup := func(r search.Record) (search.Alias, bool) {
		return search.Alias{Key: "network", Length: 7}, r.ID == (Identity{"provider", "app"}).String()
	}
	got := b.SearchWithAliases(context.Background(), "net", "net", search.Personalization{}, lookup)
	s.Require().Len(got, 1)
	s.Equal("New name", got[0].Title)
	s.Equal(search.PrefixAliasMatch, got[0].AliasMatch)
	s.Equal(uint8(2), got[0].RelevanceClass)
}

func (s *LaunchableSuite) TestShortcutVisibilityPrecedesAliasesAndHomeRanking() {
	fields := []search.Field{{Kind: search.FieldName, Value: "Orchid"}}
	items := []Item{
		{ID: "visible", Title: "Orchid", PrimaryAction: "launch", GroupID: "work", Fields: fields},
		{
			ID: "root-hidden", Title: "Orchid", PrimaryAction: "launch", GroupID: "work",
			HideInRoot: true, Fields: fields,
		},
		{
			ID: "search-hidden", Title: "Orchid", PrimaryAction: "launch", GroupID: "work",
			HideInSearch: true, Fields: fields,
		},
		{
			ID: "both-hidden", Title: "Orchid", PrimaryAction: "launch", GroupID: "work",
			HideInRoot: true, HideInSearch: true, Fields: fields,
		},
	}
	snapshot, err := NewSnapshot(1, items, nil)
	s.Require().NoError(err)
	catalog := buildCatalog(map[string]*Snapshot{"shortcut": snapshot}, nil)
	s.Equal(4, catalog.Count(), "visibility must not remove executable catalog entries")
	for _, item := range items {
		_, ok := catalog.ExecutableTarget(Identity{"shortcut", item.ID})
		s.True(ok, "hidden entries remain executable by stable identity")
	}
	exactName := catalog.Search(context.Background(), "orchid", search.Personalization{})
	s.ElementsMatch([]string{"visible", "search-hidden"}, displayIDs(exactName),
		"Root exact-name matching must apply HideInRoot")
	visits := make(map[string]int)
	aliases := func(record search.Record) (search.Alias, bool) {
		visits[record.DisplayID]++
		return search.Alias{Key: "orchid", Length: 6}, true
	}
	root := catalog.SearchWithAliases(context.Background(), "no-match", "orchid", search.Personalization{}, aliases)
	s.ElementsMatch([]string{"visible", "search-hidden"}, displayIDs(root))
	s.ElementsMatch([]string{"visible", "search-hidden"}, displayKeys(visits),
		"aliases must not be queried for records hidden from Root")
	clear(visits)
	aggregate := catalog.SearchScoped(context.Background(), ScopeShortcuts, "no-match", "orchid",
		search.Personalization{}, aliases)
	s.ElementsMatch([]string{"visible", "root-hidden"}, displayIDs(aggregate))
	s.ElementsMatch([]string{"visible", "root-hidden"}, displayKeys(visits),
		"aliases must not be queried for records hidden from aggregate shortcuts")
	group := catalog.SearchScoped(context.Background(), ShortcutGroupScope("work"), "no-match", "orchid",
		search.Personalization{}, aliases)
	s.Len(group, 4, "the owning group ignores both visibility flags")
	s.ElementsMatch([]string{"visible", "root-hidden", "search-hidden", "both-hidden"}, displayKeys(visits))
	updatedItems := snapshot.Items()
	updatedItems[0].HideInRoot = true
	updated, err := NewSnapshot(2, updatedItems, nil)
	s.Require().NoError(err)
	refreshed := buildCatalog(map[string]*Snapshot{"shortcut": updated}, catalog)
	s.Same(catalog.index, refreshed.index, "visibility-only updates may reuse searchable index")
	s.False(refreshed.Eligible(ScopeAll, Identity{"shortcut", "visible"}))
	s.True(refreshed.Eligible(ShortcutGroupScope("work"), Identity{"shortcut", "visible"}))
	s.ElementsMatch([]string{"search-hidden"},
		displayIDs(refreshed.Search(context.Background(), "orchid", search.Personalization{})),
		"Root eligibility must use the current catalog flags, not indexed metadata")

	pins := []Identity{{"shortcut", "root-hidden"}, {"shortcut", "both-hidden"}}
	counts := map[string]int64{
		(Identity{"shortcut", "root-hidden"}).String(): 100,
		(Identity{"shortcut", "both-hidden"}).String(): 200,
		(Identity{"shortcut", "visible"}).String():     1,
	}
	home := catalog.Home(context.Background(), pins, counts, nil)
	s.ElementsMatch([]string{"visible", "search-hidden"}, displayIDs(home),
		"hidden pinned or high-usage shortcuts must not enter Root Home")
}

func displayIDs(records []search.Record) []string {
	result := make([]string, len(records))
	for i, record := range records {
		result[i] = record.DisplayID
	}
	return result
}

func displayKeys(values map[string]int) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	return keys
}

func (s *LaunchableSuite) TestCatalogRestoresLayoutRepairProvenance() {
	snapshot, err := NewSnapshot(1, []Item{{
		ID: "firefox", Title: "Firefox", Fields: []search.Field{{Kind: search.FieldName, Value: "Firefox"}},
	}}, nil)
	s.Require().NoError(err)
	catalog := buildCatalog(map[string]*Snapshot{"fixture": snapshot}, nil)
	personalization := search.Personalization{LayoutAllowed: func(context.Context, string) bool { return true }}
	query := "ашкуащч"

	rows := catalog.Search(context.Background(), query, personalization)
	s.Require().Len(rows, 1)
	s.Equal("layout", rows[0].RepairKind)
	s.True(rows[0].Repair)
	s.NotEmpty(rows[0].TitleRanges)

	rows = catalog.SearchWithAliases(context.Background(), query, "", personalization, nil)
	s.Require().Len(rows, 1)
	s.Equal("layout", rows[0].RepairKind)

	rows, explanations := catalog.Explain(context.Background(), query, "", personalization, nil)
	s.Require().Len(rows, 1)
	s.Equal("layout", rows[0].RepairKind)
	s.Require().Len(explanations, 1)
	s.Equal("layout", explanations[0].RepairKind)
}

func (s *LaunchableSuite) TestCatalogSearchUsesRelevanceBeforeCountsAndKeepsStableIdentities() {
	items := []Item{
		{ID: "exact", Title: "Code", Fields: []search.Field{{Kind: search.FieldName, Value: "Code"}}},
		{ID: "whole", Title: "Visual Studio Code", Fields: []search.Field{
			{Kind: search.FieldName, Value: "Visual Studio Code"},
		}},
		{ID: "codecs", Title: "Codecs Settings", Fields: []search.Field{
			{Kind: search.FieldName, Value: "Codecs Settings"},
		}},
		{ID: "semantic", Title: "Settings", Fields: []search.Field{
			{Kind: search.FieldName, Value: "Settings"}, {Kind: search.FieldGenericName, Value: "Web Browser"},
		}},
		{ID: "weak", Title: "Xbrowser Settings", Fields: []search.Field{
			{Kind: search.FieldName, Value: "Xbrowser Settings"},
		}},
		{ID: "same", Title: "Same", Fields: []search.Field{{Kind: search.FieldName, Value: "Same"}}},
	}
	items = append(items, Item{ID: "calendar", Title: "Calendar", Fields: []search.Field{
		{Kind: search.FieldName, Value: "Calendar"},
	}})
	for index := range 205 {
		id := fmt.Sprintf("filler-%03d", index)
		items = append(items, Item{
			ID: id, Title: "Codecs " + id,
			Fields: []search.Field{{Kind: search.FieldName, Value: "Codecs " + id}},
		})
	}
	snapshot, err := NewSnapshot(1, items, nil)
	s.Require().NoError(err)
	catalog := buildCatalog(map[string]*Snapshot{
		"zeta": snapshot,
		"alpha": func() *Snapshot {
			copy, snapshotErr := NewSnapshot(1, []Item{{
				ID: "same", Title: "Same",
				Fields: []search.Field{{Kind: search.FieldName, Value: "Same"}},
			}}, nil)
			s.Require().NoError(snapshotErr)
			return copy
		}(),
	}, nil)
	personalization := search.Personalization{}
	code := catalog.Search(context.Background(), "code", personalization)
	s.Require().Len(code, 200)
	s.Equal((Identity{"zeta", "exact"}).String(), code[0].ID)
	s.Equal((Identity{"zeta", "whole"}).String(), code[1].ID)
	s.Equal((Identity{"zeta", "filler-000"}).String(), code[2].ID)
	calendar := catalog.Search(context.Background(), "calendar", personalization)
	s.Require().Len(calendar, 1)
	s.Equal((Identity{"zeta", "calendar"}).String(), calendar[0].ID)
	browser := catalog.Search(context.Background(), "browser", personalization)
	s.Require().Len(browser, 2)
	s.Equal((Identity{"zeta", "semantic"}).String(), browser[0].ID)
	s.Equal((Identity{"zeta", "weak"}).String(), browser[1].ID)
	identities := catalog.Search(context.Background(), "same", personalization)
	s.Require().Len(identities, 2)
	s.Equal((Identity{"alpha", "same"}).String(), identities[0].ID)
	s.Equal((Identity{"zeta", "same"}).String(), identities[1].ID)
}

func (s *LaunchableSuite) TestUnchangedSnapshotAndIconOnlyUpdates() {
	synctest.Test(s.T(), func(t *testing.T) {
		p := &testProvider{id: "icons"}
		r, err := NewRegistry(p)
		require.NoError(t, err)
		defer r.Close()
		updates := make(chan Update, 8)
		require.NoError(t, r.Start(t.Context(), func(update Update) { updates <- update }))
		snapshot := testSnapshot(1, "one")
		p.emit(ProviderUpdate{Snapshot: snapshot})
		initial := <-updates
		p.emit(ProviderUpdate{Snapshot: snapshot})
		synctest.Wait()
		require.Empty(t, updates, "unchanged snapshot emitted an update")
		p.emit(ProviderUpdate{Snapshot: snapshot, InvalidatedIcons: []string{"theme:app", "theme:app", "theme:other"}})
		iconUpdate := <-updates
		require.Same(t, initial.Catalog, iconUpdate.Catalog)
		require.ElementsMatch(t, []string{"theme:app", "theme:other"}, iconUpdate.InvalidatedIcons)
	})
}

func (s *LaunchableSuite) TestRegistryCloseCancelsAndJoinsExecution() {
	p := &testProvider{id: "active", blockExecute: true, executeStarted: make(chan struct{})}
	r, err := NewRegistry(p)
	s.Require().NoError(err)
	updates := make(chan Update, 4)
	s.Require().NoError(r.Start(context.Background(), func(update Update) { updates <- update }))
	defer r.Close()
	p.emit(ProviderUpdate{Snapshot: testSnapshot(1, "one")})
	initial := s.update(updates)
	target := s.target(initial.Catalog, Identity{"active", "one"})
	executeDone := make(chan error, 1)
	go func() {
		_, executeErr := r.Execute(context.Background(), target)
		executeDone <- executeErr
	}()
	select {
	case <-p.executeStarted:
	case <-time.After(time.Second):
		s.FailNow("execution did not start")
	}
	closed := make(chan struct{})
	go func() { r.Close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(time.Second):
		s.FailNow("registry close did not join execution")
	}
	select {
	case executeErr := <-executeDone:
		s.ErrorIs(executeErr, context.Canceled)
	case <-time.After(time.Second):
		s.FailNow("execute did not return after close")
	}
	p.mu.Lock()
	providerClosed := p.closed
	p.mu.Unlock()
	s.True(providerClosed)
	_, err = r.Execute(context.Background(), target)
	s.Error(err)
}

func (s *LaunchableSuite) TestUsageRefreshPreservesSourceGenerationAndNamespaces() {
	catalog := buildCatalog(map[string]*Snapshot{
		"alpha": testSnapshot(3, "same"),
		"beta":  testSnapshot(7, "same"),
	}, nil)
	id := Identity{"beta", "same"}
	_, before, ok := catalog.Lookup(id.String())
	s.Require().True(ok)
	revision := catalog.Generation()
	initial := catalog.Search(context.Background(), "same", search.Personalization{})
	s.Require().Len(initial, 2)
	s.Equal((Identity{"alpha", "same"}).String(), initial[0].ID)
	ranked := catalog.Search(context.Background(), "same", search.Personalization{
		Frecency: map[string]frecency.Value{id.String(): {Score: 10}},
	})
	s.Require().Len(ranked, 2)
	s.Equal(id.String(), ranked[0].ID)
	s.Equal(uint64(7), ranked[0].CatalogGeneration)
	_, after, ok := catalog.Lookup(id.String())
	s.True(ok)
	s.Equal(before, after)
	s.Equal(revision, catalog.Generation())
}

func (s *LaunchableSuite) TestProviderStartFailureRetainsOtherProviderResults() {
	failed := &testProvider{id: "desktop", startError: errors.New("controlled discovery failure")}
	usable := &testProvider{id: "runix"}
	r, err := NewRegistry(failed, usable)
	s.Require().NoError(err)
	defer r.Close()
	updates := make(chan Update, 8)
	s.Require().NoError(r.Start(context.Background(), func(update Update) { updates <- update }))
	usable.emit(ProviderUpdate{Snapshot: testSnapshot(1, "settings")})
	var catalog *Catalog
	for {
		catalog = s.update(updates).Catalog
		if catalog.Count() == 1 && len(catalog.Diagnostics()) == 1 {
			break
		}
	}
	s.False(catalog.Loading())
	s.True(catalog.Unavailable())
	s.True(catalog.ScopeUnavailable(ScopeApplications))
	s.False(catalog.ScopeUnavailable(ScopeCommands))
	results := catalog.Search(context.Background(), "settings", search.Personalization{})
	s.Require().Len(results, 1)
	s.Equal((Identity{"runix", "settings"}).String(), results[0].ID)
	s.Equal("desktop", catalog.Diagnostics()[0].ProviderID)
	s.Equal("controlled discovery failure", catalog.Diagnostics()[0].Message)
	_, err = r.Execute(context.Background(), s.target(catalog, Identity{"runix", "settings"}))
	s.NoError(err)
}

func (s *LaunchableSuite) TestPendingProviderDoesNotHideUsableCommands() {
	desktop := &testProvider{id: "desktop"}
	commands := &testProvider{id: "runix"}
	shortcuts := &testProvider{id: "shortcut"}
	r, err := NewRegistry(desktop, commands, shortcuts)
	s.Require().NoError(err)
	defer r.Close()
	updates := make(chan Update, 8)
	s.Require().NoError(r.Start(context.Background(), func(update Update) { updates <- update }))
	commandSnapshot, snapshotErr := NewSnapshot(1, []Item{{
		ID: "settings", Title: "settings", PrimaryAction: "open",
		Fields: []search.Field{{Kind: search.FieldName, Value: "settings"}},
	}}, nil)
	s.Require().NoError(snapshotErr)
	commands.emit(ProviderUpdate{Snapshot: commandSnapshot})
	pending := s.update(updates).Catalog
	s.True(pending.Loading())
	s.False(pending.Unavailable())
	s.True(pending.ScopeLoading(ScopeApplications))
	s.False(pending.ScopeLoading(ScopeCommands))
	s.True(pending.ScopeLoading(ScopeShortcuts))
	results := pending.Search(context.Background(), "settings", search.Personalization{})
	s.Require().Len(results, 1)
	s.Equal((Identity{"runix", "settings"}).String(), results[0].ID)
	commandsScoped := pending.SearchScoped(
		context.Background(), ScopeCommands, "settings", "", search.Personalization{}, nil,
	)
	s.Equal(results, commandsScoped)
	s.Empty(pending.SearchScoped(context.Background(), ScopeShortcuts, "settings", "", search.Personalization{}, nil))
	shortcutSnapshot, snapshotErr := NewSnapshot(1, []Item{{
		ID: "saved-link", Title: "saved-link", PrimaryAction: "open",
		Fields: []search.Field{{Kind: search.FieldName, Value: "saved-link"}},
	}}, nil)
	s.Require().NoError(snapshotErr)
	shortcuts.emit(ProviderUpdate{Snapshot: shortcutSnapshot})
	readyShortcuts := s.update(updates).Catalog
	s.False(readyShortcuts.ScopeLoading(ScopeShortcuts))
	shortcutRows := readyShortcuts.SearchScoped(
		context.Background(), ScopeShortcuts, "", "", search.Personalization{}, nil,
	)
	s.Require().Len(shortcutRows, 1)
	s.Equal((Identity{"shortcut", "saved-link"}).String(), shortcutRows[0].ID)
	desktop.emit(ProviderUpdate{Snapshot: testSnapshot(1)})
	ready := s.update(updates).Catalog
	s.False(ready.Loading())
	s.False(ready.Unavailable())
	s.Equal(results, ready.Search(context.Background(), "settings", search.Personalization{}))
}

func (s *LaunchableSuite) TestProviderFieldsDoNotExposeOpaqueIdentity() {
	snapshot, err := NewSnapshot(1, []Item{{
		ID: "opaqueidentity", Title: "Documentation", Subtitle: "Engineering reference",
		Fields: []search.Field{
			{Kind: search.FieldName, Value: "Documentation"},
			{Kind: search.FieldComment, Value: "Engineering reference"},
		},
	}}, nil)
	s.Require().NoError(err)
	catalog := buildCatalog(map[string]*Snapshot{"shortcut": snapshot}, nil)
	s.Len(catalog.Search(context.Background(), "reference", search.Personalization{}), 1)
	s.Empty(catalog.Search(context.Background(), "opaqueidentity", search.Personalization{}))
	_, _, exists := catalog.Lookup((Identity{"shortcut", "opaqueidentity"}).String())
	s.True(exists, "nonsearchable identity must remain available for activation")
}

func (s *LaunchableSuite) TestCatalogExecutableTargetRequiresPrimaryAction() {
	identity := Identity{ProviderID: "apps", ItemID: "editor"}
	_, ok := (*Catalog)(nil).ExecutableTarget(identity)
	s.False(ok)
	catalog := buildCatalog(map[string]*Snapshot{"apps": mustSnapshot(s.T(), 3,
		Item{ID: "editor", Title: "Editor", PrimaryAction: "launch"},
		Item{ID: "heading", Title: "Applications"},
	)}, nil)
	target, ok := catalog.ExecutableTarget(identity)
	s.True(ok)
	s.Equal(Target{Identity: identity, Generation: 3}, target)
	_, ok = catalog.ExecutableTarget(Identity{ProviderID: "apps", ItemID: "heading"})
	s.False(ok)
	_, ok = catalog.ExecutableTarget(Identity{ProviderID: "apps", ItemID: "missing"})
	s.False(ok)
	_, ok = catalog.ExecutableTarget(Identity{ProviderID: "Bad provider", ItemID: "editor"})
	s.False(ok)
}

func mustSnapshot(t *testing.T, generation uint64, items ...Item) *Snapshot {
	t.Helper()
	snapshot, err := NewSnapshot(generation, items, nil)
	if err != nil {
		t.Fatal(err)
	}
	return snapshot
}
