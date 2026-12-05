package usage

import (
	"context"
	"database/sql"
	"sync"

	"runix/internal/datadb"
	"runix/internal/launchable"
)

func (s *StoreSuite) TestOrderedMutationsPersistAndDoNotChangeUsage() {
	ctx := context.Background()
	env := s.env()
	store := s.open(env)
	prefs := s.openPreferences(env)
	first := launchable.Identity{ProviderID: "desktop", ItemID: "shared"}
	missing := launchable.Identity{ProviderID: "removed-provider", ItemID: "missing-app"}
	structural := launchable.Identity{ProviderID: "plugin", ItemID: "shared"}
	last := launchable.Identity{ProviderID: "desktop", ItemID: "last"}
	want := []launchable.Identity{first, missing, structural, last}
	for _, id := range want {
		s.Require().NoError(store.Increment(ctx, SuccessEvent{Identity: id, UnixMS: 77}))
	}
	for i, id := range want {
		order, err := prefs.SetFavorite(ctx, id, true)
		s.Require().NoError(err)
		s.Equal(want[:i+1], order)
	}
	order, err := prefs.SetFavorite(ctx, missing, false)
	s.Require().NoError(err)
	s.Equal([]launchable.Identity{first, structural, last}, order)
	want = []launchable.Identity{first, structural, last, missing}
	order, err = prefs.SetFavorite(ctx, missing, true)
	s.Require().NoError(err)
	s.Equal(want, order)
	order, err = prefs.SetFavorite(ctx, structural, true)
	s.Require().NoError(err)
	s.Equal(want, order, "pinning an existing item must not move it")
	prefs = s.openPreferences(env)
	order, err = prefs.LoadFavorites(ctx)
	s.Require().NoError(err)
	s.Equal(want, order)
	stats, err := store.Load(ctx)
	s.Require().NoError(err)
	for _, id := range want {
		s.Equal(int64(1), stats[id].Count)
		s.Equal(sql.NullInt64{Int64: 77, Valid: true}, stats[id].LastSuccess)
	}
}

func (s *StoreSuite) TestConcurrentAppendAndStaleUnpinPreserveOtherChanges() {
	ctx := context.Background()
	env := s.env()
	a, b := s.openPreferences(env), s.openPreferences(env)
	stale := launchable.Identity{ProviderID: "desktop", ItemID: "stale"}
	other := launchable.Identity{ProviderID: "desktop", ItemID: "other"}
	_, err := a.SetFavorite(ctx, stale, true)
	s.Require().NoError(err)
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for _, item := range []struct {
		store *PreferenceStore
		id    launchable.Identity
	}{
		{a, launchable.Identity{ProviderID: "p", ItemID: "a"}},
		{b, launchable.Identity{ProviderID: "p", ItemID: "b"}},
	} {
		wg.Go(func() {
			_, setErr := item.store.SetFavorite(ctx, item.id, true)
			errs <- setErr
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		s.Require().NoError(err)
	}
	// An unpin deletes one identity; it cannot overwrite another store's committed pins.
	_, err = a.SetFavorite(ctx, other, true)
	s.Require().NoError(err)
	order, err := b.SetFavorite(ctx, stale, false)
	s.Require().NoError(err)
	s.NotContains(order, stale)
	s.Contains(order, other)
	s.Contains(order, launchable.Identity{ProviderID: "p", ItemID: "a"})
	s.Contains(order, launchable.Identity{ProviderID: "p", ItemID: "b"})
	persisted, err := a.LoadFavorites(ctx)
	s.Require().NoError(err)
	s.Equal(order, persisted)
	s.Len(persisted, 3)
}

func (s *StoreSuite) TestRollbackCancellationAndClosedOwner() {
	ctx := context.Background()
	preferences := s.openPreferences(s.env())
	a := launchable.Identity{ProviderID: "desktop", ItemID: "a"}
	b := launchable.Identity{ProviderID: "desktop", ItemID: "b"}
	_, err := preferences.SetFavorite(ctx, a, true)
	s.Require().NoError(err)
	s.Require().NoError(preferences.data.Write(ctx, func(tx *sql.Tx) error {
		_, triggerErr := tx.ExecContext(ctx, `CREATE TRIGGER reject_favorite AFTER INSERT ON favorite_preferences
			WHEN NEW.item_id='b' BEGIN SELECT RAISE(ABORT,'blocked'); END`)
		return triggerErr
	}))
	order, err := preferences.SetFavorite(ctx, b, true)
	s.Error(err)
	s.Nil(order, "a rolled-back transaction must not publish its tentative order")
	order, err = preferences.LoadFavorites(ctx)
	s.Require().NoError(err)
	s.Equal([]launchable.Identity{a}, order)
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	order, err = preferences.SetFavorite(canceled, a, false)
	s.ErrorIs(err, context.Canceled)
	s.Nil(order)
	order, err = preferences.LoadFavorites(ctx)
	s.Require().NoError(err)
	s.Equal([]launchable.Identity{a}, order)
	s.Require().NoError(preferences.data.Close(ctx))
	_, err = preferences.SetFavorite(ctx, a, false)
	s.ErrorIs(err, datadb.ErrClosed)
	_, err = preferences.LoadFavorites(ctx)
	s.ErrorIs(err, datadb.ErrClosed)
}
