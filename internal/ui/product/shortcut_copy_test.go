package product

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"runix/internal/launchable"
	"runix/internal/search"
)

type shortcutCopySuite struct{ suite.Suite }

func TestShortcutCopySuite(t *testing.T) { suite.Run(t, new(shortcutCopySuite)) }

type shortcutCopyProvider struct{ snapshot *launchable.Snapshot }

func (p *shortcutCopyProvider) ID() string { return "shortcut" }
func (p *shortcutCopyProvider) Start(_ context.Context, publish func(launchable.ProviderUpdate)) error {
	publish(launchable.ProviderUpdate{Snapshot: p.snapshot})
	return nil
}

func (*shortcutCopyProvider) Execute(context.Context, string, uint64) (launchable.ExecutionResult, error) {
	return launchable.ExecutionResult{}, nil
}
func (*shortcutCopyProvider) Close() {}

func (s *shortcutCopySuite) TestResolveCapturedShortcutIdentityAndGeneration() {
	provider := &shortcutCopyProvider{}
	snapshot, err := launchable.NewSnapshot(7, []launchable.Item{{
		ID: "saved-id", Title: "Saved", PrimaryAction: "Open",
	}}, nil)
	s.Require().NoError(err)
	provider.snapshot = snapshot
	registry, err := launchable.NewRegistry(provider)
	s.Require().NoError(err)
	defer registry.Close()
	updates := make(chan launchable.Update, 1)
	s.Require().NoError(registry.Start(context.Background(), func(update launchable.Update) { updates <- update }))
	var catalog *launchable.Catalog
	s.Eventually(func() bool {
		select {
		case update := <-updates:
			catalog = update.Catalog
			return true
		default:
			return false
		}
	}, time.Second*2, time.Millisecond)
	id := (launchable.Identity{ProviderID: "shortcut", ItemID: "saved-id"}).String()
	displayed, target, ok := catalog.Lookup(id)
	s.Require().True(ok)
	resolved, ok := capturedShortcutTarget(id, displayed, catalog)
	s.Require().True(ok)
	s.Equal(target, resolved)

	s.Run("different identity", func() {
		_, ok := capturedShortcutTarget((launchable.Identity{ProviderID: "shortcut", ItemID: "other"}).String(),
			displayed, catalog)
		s.False(ok)
	})
	s.Run("non-shortcut identity", func() {
		_, ok := capturedShortcutTarget(id, search.Record{
			CatalogGeneration: displayed.CatalogGeneration,
			ProviderID:        "desktop",
		}, catalog)
		s.False(ok)
	})
	s.Run("changed captured identity", func() {
		stale := displayed
		stale.ID = "other"
		_, ok := capturedShortcutTarget(id, stale, catalog)
		s.False(ok)
	})
	s.Run("stale displayed generation", func() {
		stale := displayed
		stale.CatalogGeneration++
		_, ok := capturedShortcutTarget(id, stale, catalog)
		s.False(ok)
	})
}
