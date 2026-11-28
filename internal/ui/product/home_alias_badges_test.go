package product

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"runix/internal/launchable"
	"runix/internal/search"
	"runix/internal/usage"
)

type aliasBadgeProvider struct {
	update func(launchable.ProviderUpdate)
}

func (*aliasBadgeProvider) ID() string { return "fixture" }

func (p *aliasBadgeProvider) Start(_ context.Context, update func(launchable.ProviderUpdate)) error {
	p.update = update
	return nil
}

func (*aliasBadgeProvider) Execute(context.Context, string, uint64) (launchable.ExecutionResult, error) {
	return launchable.ExecutionResult{}, nil
}

func (*aliasBadgeProvider) Close() {}

type aliasBadgeProjectionSuite struct{ suite.Suite }

func TestAliasBadgeProjectionSuite(t *testing.T) { suite.Run(t, new(aliasBadgeProjectionSuite)) }

func (s *aliasBadgeProjectionSuite) TestAllTypesKeepIdentityMetadataAcrossRenameAndAvailability() {
	ctx := context.Background()
	store, err := usage.Open(ctx, usage.Environment{StateHome: s.T().TempDir()})
	s.Require().NoError(err)
	defer func() { s.NoError(store.Close(ctx)) }()
	types := []string{"Application", "Command", "Shortcut"}
	for _, kind := range types {
		_, err = store.SetAlias(ctx, launchable.Identity{ProviderID: "fixture", ItemID: kind}, "alias "+kind)
		s.Require().NoError(err)
	}
	preferences := usage.NewPreferences(store, nil)
	defer func() { s.NoError(preferences.Close(ctx)) }()
	s.Require().Eventually(func() bool { return preferences.Aliases().Known() }, time.Second, time.Millisecond)
	provider := &aliasBadgeProvider{}
	registry, err := launchable.NewRegistry(provider)
	s.Require().NoError(err)
	defer registry.Close()
	updates := make(chan launchable.Update, 1)
	s.Require().NoError(registry.Start(ctx, func(update launchable.Update) { updates <- update }))
	publish := func(generation uint64, kinds []string) *launchable.Catalog {
		items := make([]launchable.Item, len(kinds))
		for index, kind := range kinds {
			items[index] = launchable.Item{
				ID: kind, Title: kind + " renamed", Type: kind,
				Subtitle: "Description", PrimaryAction: "Open", IconName: "runix-settings",
				Fields: []search.Field{{Kind: search.FieldName, Value: kind + " renamed"}},
			}
		}
		snapshot, snapshotErr := launchable.NewSnapshot(generation, items, nil)
		s.Require().NoError(snapshotErr)
		provider.update(launchable.ProviderUpdate{Snapshot: snapshot})
		select {
		case update := <-updates:
			return update.Catalog
		case <-time.After(time.Second):
			s.FailNow("catalog publication timed out")
			return nil
		}
	}
	counts := &usage.Snapshot{}
	input := newCatalogSearch(publish(1, types[:2]), counts, preferences.Snapshot(), nil)
	s.Len(input.find(ctx, ""), 2, "unavailable aliases must not create rows")
	input = newCatalogSearch(publish(2, types), counts, preferences.Snapshot(), input)
	for _, query := range []string{"", "renamed", "alias"} {
		rows := input.find(ctx, query)
		s.Require().Len(rows, 3)
		for _, record := range rows {
			saved, ok := input.aliasSource.Get(launchable.Identity{
				ProviderID: record.ProviderID, ItemID: record.DisplayID,
			})
			s.True(ok)
			s.Equal(saved.Text, record.Alias)
			original, target, exists := input.catalog.Lookup(record.ID)
			s.True(exists)
			s.Equal(uint64(2), target.Generation)
			s.Equal(original.CatalogGeneration, record.CatalogGeneration)
			s.Equal(original.Title, record.Title)
			s.Equal(original.Subtitle, record.Subtitle)
			s.Equal(original.IconName, record.IconName)
			s.Equal(original.Type, record.Type)
			s.Equal(original.PrimaryAction, record.PrimaryAction)
			s.Empty(original.Alias, "catalog lookup must retain provider-owned metadata")
			switch query {
			case "":
				s.Empty(record.TitleRanges)
				s.Empty(record.AliasRanges)
			case "renamed":
				s.Equal(
					[]search.TextRange{{Start: len(record.Type) + 1, End: len(record.Type) + 8}},
					record.TitleRanges,
				)
				s.Empty(record.AliasRanges)
			case "alias":
				s.Empty(record.TitleRanges)
				s.Equal([]search.TextRange{{Start: 0, End: 5}}, record.AliasRanges)
			}
		}
	}
}
