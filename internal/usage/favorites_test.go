package usage

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"sync"
	"time"

	"runix/internal/launchable"
	"runix/internal/notifications"
)

func (s *StoreSuite) TestOrderedMutationsPersistAndDoNotChangeUsage() {
	ctx := context.Background()
	env := s.env()
	store := s.open(env)
	first := launchable.Identity{ProviderID: "desktop", ItemID: "shared"}
	missing := launchable.Identity{ProviderID: "removed-provider", ItemID: "missing-app"}
	structural := launchable.Identity{ProviderID: "plugin", ItemID: "shared"}
	last := launchable.Identity{ProviderID: "desktop", ItemID: "last"}
	want := []launchable.Identity{first, missing, structural, last}
	for _, id := range want {
		s.Require().NoError(store.Increment(ctx, SuccessEvent{Identity: id, UnixMS: 77}))
	}
	for i, id := range want {
		order, err := store.SetFavorite(ctx, id, true)
		s.Require().NoError(err)
		s.Equal(want[:i+1], order)
	}
	order, err := store.SetFavorite(ctx, missing, false)
	s.Require().NoError(err)
	s.Equal([]launchable.Identity{first, structural, last}, order)
	want = []launchable.Identity{first, structural, last, missing}
	order, err = store.SetFavorite(ctx, missing, true)
	s.Require().NoError(err)
	s.Equal(want, order)
	order, err = store.SetFavorite(ctx, structural, true)
	s.Require().NoError(err)
	s.Equal(want, order, "pinning an existing item must not move it")
	s.Require().NoError(store.Close(ctx))
	store = s.open(env)
	order, err = store.LoadFavorites(ctx)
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
	a, b := s.open(env), s.open(env)
	stale := launchable.Identity{ProviderID: "desktop", ItemID: "stale"}
	other := launchable.Identity{ProviderID: "desktop", ItemID: "other"}
	_, err := a.SetFavorite(ctx, stale, true)
	s.Require().NoError(err)
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for _, item := range []struct {
		store *Store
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

func (s *StoreSuite) TestRollbackCancellationAndClosedStore() {
	ctx := context.Background()
	store := s.open(s.env())
	a := launchable.Identity{ProviderID: "desktop", ItemID: "a"}
	b := launchable.Identity{ProviderID: "desktop", ItemID: "b"}
	_, err := store.SetFavorite(ctx, a, true)
	s.Require().NoError(err)
	s.exec(store.db, `CREATE TRIGGER reject_favorite AFTER INSERT ON favorite_preferences
		WHEN NEW.item_id='b' BEGIN SELECT RAISE(ABORT,'blocked'); END`)
	order, err := store.SetFavorite(ctx, b, true)
	s.Error(err)
	s.Nil(order, "a rolled-back transaction must not publish its tentative order")
	order, err = store.LoadFavorites(ctx)
	s.Require().NoError(err)
	s.Equal([]launchable.Identity{a}, order)
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	order, err = store.SetFavorite(canceled, a, false)
	s.ErrorIs(err, context.Canceled)
	s.Nil(order)
	order, err = store.LoadFavorites(ctx)
	s.Require().NoError(err)
	s.Equal([]launchable.Identity{a}, order)
	s.Require().NoError(store.Close(ctx))
	_, err = store.SetFavorite(ctx, a, false)
	s.ErrorIs(err, ErrClosed)
	_, err = store.LoadFavorites(ctx)
	s.ErrorIs(err, ErrClosed)
}

func (s *StoreSuite) TestPopulatedV6UpgradePreservesAllState() {
	ctx := context.Background()
	env := s.env()
	store := s.open(env)
	known := launchable.Identity{ProviderID: "desktop", ItemID: "known"}
	unknown := launchable.Identity{ProviderID: "desktop", ItemID: "unknown"}
	s.Require().NoError(store.Increment(ctx, SuccessEvent{Identity: known, UnixMS: 51}))
	s.Require().NoError(store.Increment(ctx, SuccessEvent{Identity: unknown}))
	s.Require().NoError(store.Close(ctx))

	db := s.raw(env)
	s.exec(db, "UPDATE launch_usage SET last_success_ms=NULL WHERE provider_id='desktop' AND item_id='unknown'")
	entry := notificationEntry(9, notifications.Info, time.Unix(1000, 0).UTC())
	encoded, err := json.Marshal(entry)
	s.Require().NoError(err)
	s.exec(db, `INSERT INTO window_geometry VALUES(1,-10,20,800,600,1);
		INSERT INTO settings_window_geometry VALUES(1,30,40,900,700,1);
		INSERT INTO browser_preference VALUES(1,'browser.desktop');
		INSERT INTO notification_owners VALUES('owner',1);
		INSERT INTO notification_meta VALUES('next_id',4294967296);
		INSERT INTO notification_tombstones VALUES(7,'owner');`)
	s.exec(db, "INSERT INTO notification_history VALUES(9,'owner',1,?,?)",
		entry.CompletedAt.UnixNano(), string(encoded))
	// Restore v6 so Open exercises both preference migrations.
	s.exec(db, `ALTER TABLE launch_usage RENAME TO usage_v9; `+createUsageCurrent+`;
		INSERT INTO launch_usage SELECT provider_id,item_id,launch_count,last_success_ms FROM usage_v9;
		DROP TABLE usage_v9; DROP TABLE alias_preferences; DROP TABLE favorite_preferences;
		DROP TABLE query_preferences; PRAGMA user_version=6`)
	s.Require().NoError(db.Close())

	store = s.open(env)
	stats, err := store.Load(ctx)
	s.Require().NoError(err)
	s.Equal(int64(1), stats[known].Count)
	s.Equal(sql.NullInt64{Int64: 51, Valid: true}, stats[known].LastSuccess)
	s.Equal(int64(1), stats[unknown].Count)
	g, err := store.LoadWindowGeometry(ctx)
	s.Require().NoError(err)
	s.Equal(&WindowGeometry{X: -10, Y: 20, Width: 800, Height: 600, Positioned: true}, g)
	g, err = store.LoadSettingsWindowGeometry(ctx)
	s.Require().NoError(err)
	s.Equal(&WindowGeometry{X: 30, Y: 40, Width: 900, Height: 700, Positioned: true}, g)
	browser, err := store.LoadDefaultBrowser(ctx)
	s.Require().NoError(err)
	s.Equal("browser.desktop", browser)
	var owner, saved string
	s.Require().NoError(store.db.QueryRowContext(ctx,
		"SELECT owner FROM notification_owners WHERE owner='owner'").Scan(&owner))
	s.Equal("owner", owner)
	s.Require().NoError(store.db.QueryRowContext(ctx,
		"SELECT owner FROM notification_tombstones WHERE id=7").Scan(&owner))
	s.Equal("owner", owner)
	var nextID int64
	s.Require().NoError(store.db.QueryRowContext(ctx,
		"SELECT value FROM notification_meta WHERE name='next_id'").Scan(&nextID))
	s.Equal(int64(4294967296), nextID)
	s.Require().NoError(store.db.QueryRowContext(ctx,
		"SELECT entry FROM notification_history WHERE id=9").Scan(&saved))
	s.Equal(string(encoded), saved)
	var version int
	s.Require().NoError(store.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version))
	s.Equal(10, version)
	var usageCount int
	s.Require().NoError(store.db.QueryRowContext(ctx,
		"SELECT count(*) FROM launch_usage WHERE launch_count=1").Scan(&usageCount))
	s.Equal(2, usageCount)
}

func (s *StoreSuite) TestInvalidFavoriteMigrationPreservesDatabaseBytes() {
	for _, kind := range []string{"table", "data", "version"} {
		s.Run(kind, func() {
			env := s.env()
			store := s.open(env)
			s.Require().NoError(store.Close(context.Background()))
			db := s.raw(env)
			switch kind {
			case "table":
				s.exec(db, "DROP TABLE favorite_preferences; CREATE TABLE favorite_preferences(item TEXT)")
			case "data":
				s.exec(db, "PRAGMA ignore_check_constraints=ON; INSERT INTO favorite_preferences VALUES('','bad',0)")
			case "version":
				s.exec(db, "PRAGMA user_version=11")
			}
			s.Require().NoError(db.Close())
			path, err := env.Path()
			s.Require().NoError(err)
			before, err := os.ReadFile(path)
			s.Require().NoError(err)
			bad, openErr := Open(context.Background(), env)
			s.Error(openErr)
			s.Nil(bad)
			after, err := os.ReadFile(path)
			s.Require().NoError(err)
			s.Equal(before, after)
		})
	}
}
