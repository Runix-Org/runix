package product

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"runix/internal/launchable"
	"runix/internal/runixcommands"
	"runix/internal/search"
	"runix/internal/usage"
)

type aliasProjectionSuite struct{ suite.Suite }

func TestAliasProjectionSuite(t *testing.T) { suite.Run(t, new(aliasProjectionSuite)) }

func (s *aliasProjectionSuite) TestCommittedChangesPreserveCapturedSearchAndHome() {
	ctx := context.Background()
	store, err := usage.Open(ctx, usage.Environment{StateHome: s.T().TempDir()})
	s.Require().NoError(err)
	defer func() { s.NoError(store.Close(ctx)) }()
	settings := launchable.Identity{ProviderID: "runix", ItemID: "settings"}
	historyID := launchable.Identity{ProviderID: "runix", ItemID: "notifications-history"}
	_, err = store.SetAlias(ctx, settings, "Straße")
	s.Require().NoError(err)
	_, err = store.SetFavorite(ctx, historyID, true)
	s.Require().NoError(err)
	preferences := usage.NewPreferences(store, nil)
	defer func() { s.NoError(preferences.Close(ctx)) }()
	s.Require().Eventually(func() bool {
		return preferences.Snapshot().Known() && preferences.Aliases().Known()
	}, time.Second, time.Millisecond)
	registry, err := launchable.NewRegistry(runixcommands.NewProvider())
	s.Require().NoError(err)
	defer registry.Close()
	s.Require().NoError(registry.Start(ctx, func(launchable.Update) {}))
	s.Require().Eventually(func() bool { return registry.Catalog().Count() == 3 }, time.Second, time.Millisecond)
	counts := &usage.Snapshot{Counts: map[string]int64{historyID.String(): 1000}}
	before := newCatalogSearch(registry.Catalog(), counts, preferences.Snapshot(), nil)
	withAlias := func(records []search.Record, text string) []search.Record {
		projected := slices.Clone(records)
		for index := range projected {
			if projected[index].ID == settings.String() {
				projected[index].Alias = text
			}
		}
		return projected
	}
	rows := before.find(ctx, "STRASSE")
	s.Require().Len(rows, 1)
	s.Equal(settings.String(), rows[0].ID)
	s.Equal(search.ExactAliasMatch, rows[0].AliasMatch)
	s.Equal("straße", rows[0].Alias)
	s.Equal(search.PrefixAliasMatch, before.find(ctx, "stras")[0].AliasMatch)
	home := before.find(ctx, "")
	s.Equal(withAlias(registry.Catalog().Home(ctx, []launchable.Identity{historyID},
		counts.Counts, counts.LastSuccess), "straße"), home)
	for _, query := range []string{"settings!", "settings\t", "", " \t ", "strase", "trasse"} {
		if search.DefaultPolicy().Normalize(query) == "" {
			s.Equal(home, before.find(ctx, query))
		} else {
			s.Equal(withAlias(registry.Catalog().Search(ctx, query, counts.Counts), "straße"),
				before.find(ctx, query), query)
		}
	}

	operation, err := preferences.SetAlias(settings, "新 設定")
	s.Require().NoError(err)
	s.Require().Eventually(func() bool {
		op := preferences.Aliases().Operation()
		return op.ID == operation && !op.Pending
	}, time.Second, time.Millisecond)
	s.Require().NoError(preferences.Aliases().Operation().Err)
	after := newCatalogSearch(registry.Catalog(), counts, preferences.Snapshot(), before)
	s.Empty(after.find(ctx, "strasse"))
	s.Equal(settings.String(), after.find(ctx, "新 設")[0].ID)
	s.Equal(withAlias(home, "新 設定"), after.find(ctx, ""))
	s.Equal(rows, before.find(ctx, "STRASSE"), "an outstanding worker keeps its captured committed preferences")

	operation, err = preferences.SetAlias(historyID, "新 設定")
	s.Require().NoError(err)
	s.Require().Eventually(func() bool {
		op := preferences.Aliases().Operation()
		return op.ID == operation && !op.Pending
	}, time.Second, time.Millisecond)
	s.Require().Error(preferences.Aliases().Operation().Err)
	failed := newCatalogSearch(registry.Catalog(), counts, preferences.Snapshot(), after)
	s.Equal(after.find(ctx, "新 設定"), failed.find(ctx, "新 設定"))
	s.Equal(withAlias(home, "新 設定"), failed.find(ctx, ""), "failed writes retain the committed badge")

	operation, err = preferences.RemoveAlias(settings)
	s.Require().NoError(err)
	s.Require().Eventually(func() bool {
		op := preferences.Aliases().Operation()
		return op.ID == operation && !op.Pending
	}, time.Second, time.Millisecond)
	s.Require().NoError(preferences.Aliases().Operation().Err)
	removed := newCatalogSearch(registry.Catalog(), counts, preferences.Snapshot(), failed)
	s.Empty(removed.find(ctx, "新 設定"))
	s.Equal(withAlias(home, ""), removed.find(ctx, ""))
	s.Equal(map[string]int64{historyID.String(): 1000}, counts.Counts)
	longAlias := strings.Repeat("界", 64)
	operation, err = preferences.SetAlias(settings, longAlias)
	s.Require().NoError(err)
	s.Require().Eventually(func() bool {
		op := preferences.Aliases().Operation()
		return op.ID == operation && !op.Pending
	}, time.Second, time.Millisecond)
	s.Require().NoError(preferences.Aliases().Operation().Err)
	long := newCatalogSearch(registry.Catalog(), counts, preferences.Snapshot(), removed)
	s.Equal(withAlias(home, longAlias), long.find(ctx, ""))
	s.Equal(longAlias, long.find(ctx, longAlias)[0].Alias)
	for _, record := range registry.Catalog().Home(ctx, nil, nil, nil) {
		s.Empty(record.Alias, "presentation must not mutate provider records")
	}
}
