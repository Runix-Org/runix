package usage

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"sync"
	"time"

	"runix/internal/launchable"
	"runix/internal/notifications"
)

func (s *StoreSuite) TestAliasesPersistNormalizeAndReturnOwnedSnapshots() {
	ctx := context.Background()
	env := s.env()
	store := s.open(env)
	first := launchable.Identity{ProviderID: "desktop", ItemID: "one"}
	second := launchable.Identity{ProviderID: "shortcut", ItemID: "two"}
	got, err := store.SetAlias(ctx, first, "Straße")
	s.Require().NoError(err)
	s.Equal(Alias{Text: "straße", Key: "strasse"}, got[first])
	got[second] = Alias{Text: "corruption", Key: "corruption"}
	_, err = store.SetAlias(ctx, second, "Other")
	s.Require().NoError(err)
	unchanged, err := store.SetAlias(ctx, first, "straße")
	s.Require().NoError(err)
	s.Equal(Alias{Text: "straße", Key: "strasse"}, unchanged[first])
	spelling, err := store.SetAlias(ctx, first, "STRASSE")
	s.Require().NoError(err)
	s.Equal("strasse", spelling[first].Key)
	s.Equal("strasse", spelling[first].Text)
	s.Require().NoError(store.Close(ctx))
	store = s.open(env)
	loaded, err := store.LoadAliases(ctx)
	s.Require().NoError(err)
	s.Equal(map[launchable.Identity]Alias{
		first:  {Text: "strasse", Key: "strasse"},
		second: {Text: "other", Key: "other"},
	}, loaded)
}

func (s *StoreSuite) TestAliasConflictPreservesBothOwnersAndStaleUpdates() {
	ctx := context.Background()
	env := s.env()
	firstStore := s.open(env)
	secondStore := s.open(env)
	first := launchable.Identity{ProviderID: "desktop", ItemID: "first"}
	second := launchable.Identity{ProviderID: "desktop", ItemID: "second"}
	_, err := firstStore.SetAlias(ctx, first, "Reserved")
	s.Require().NoError(err)
	_, err = firstStore.SetAlias(ctx, second, "Other")
	s.Require().NoError(err)
	_, err = secondStore.SetAlias(ctx, first, "Reserved")
	s.Require().NoError(err)
	_, err = secondStore.SetAlias(ctx, first, "Other")
	var conflict *AliasConflictError
	s.Require().True(errors.As(err, &conflict))
	s.Equal(second, conflict.Identity)
	s.Equal(Alias{Text: "other", Key: "other"}, conflict.Alias)
	loaded, loadErr := firstStore.LoadAliases(ctx)
	s.Require().NoError(loadErr)
	s.Equal(Alias{Text: "reserved", Key: "reserved"}, loaded[first])
	s.Equal(Alias{Text: "other", Key: "other"}, loaded[second])
	updated, updateErr := secondStore.SetAlias(ctx, second, "Changed")
	s.Require().NoError(updateErr)
	s.Equal(Alias{Text: "reserved", Key: "reserved"}, updated[first])
}

func (s *StoreSuite) TestIndependentStoresRaceForCanonicalAlias() {
	ctx := context.Background()
	env := s.env()
	stores := []*Store{s.open(env), s.open(env)}
	ids := []launchable.Identity{
		{ProviderID: "desktop", ItemID: "one"},
		{ProviderID: "desktop", ItemID: "two"},
	}
	start := make(chan struct{})
	var group sync.WaitGroup
	results := make([]error, 2)
	for i := range stores {
		group.Add(1)
		go func(i int) {
			defer group.Done()
			<-start
			_, results[i] = stores[i].SetAlias(ctx, ids[i], []string{"Straße", "STRASSE"}[i])
		}(i)
	}
	close(start)
	group.Wait()
	successes := 0
	conflicts := 0
	for _, err := range results {
		if err == nil {
			successes++
		} else {
			var conflict *AliasConflictError
			if errors.As(err, &conflict) {
				conflicts++
			}
		}
	}
	s.Equal(1, successes)
	s.Equal(1, conflicts)
	aliases, err := stores[0].LoadAliases(ctx)
	s.Require().NoError(err)
	s.Len(aliases, 1)
}

func (s *StoreSuite) TestAliasMutationAndRemovalRollbackOnConstraintFailure() {
	ctx := context.Background()
	env := s.env()
	store := s.open(env)
	id := launchable.Identity{ProviderID: "desktop", ItemID: "one"}
	_, err := store.SetAlias(ctx, id, "Original")
	s.Require().NoError(err)
	db := s.raw(env)
	s.exec(db, `CREATE TRIGGER reject_alias_update BEFORE UPDATE ON alias_preferences
		BEGIN SELECT RAISE(ABORT, 'rejected'); END`)
	_, err = store.SetAlias(ctx, id, "Replacement")
	s.Require().Error(err)
	loaded, loadErr := store.LoadAliases(ctx)
	s.Require().NoError(loadErr)
	s.Equal(Alias{Text: "original", Key: "original"}, loaded[id])
	s.exec(db, `DROP TRIGGER reject_alias_update`)
	s.exec(db, `CREATE TRIGGER reject_alias_delete BEFORE DELETE ON alias_preferences
		BEGIN SELECT RAISE(ABORT, 'rejected'); END`)
	removed, removeErr := store.RemoveAlias(ctx, id)
	s.Require().Error(removeErr)
	s.Nil(removed)
	loaded, loadErr = store.LoadAliases(ctx)
	s.Require().NoError(loadErr)
	s.Equal(Alias{Text: "original", Key: "original"}, loaded[id])
}

func (s *StoreSuite) TestPopulatedV7UpgradePreservesExistingState() {
	ctx := context.Background()
	env := s.env()
	store := s.open(env)
	known := launchable.Identity{ProviderID: "removed", ItemID: "unavailable"}
	unknown := launchable.Identity{ProviderID: "desktop", ItemID: "no-success"}
	secondFavorite := launchable.Identity{ProviderID: "shortcut", ItemID: "also-unavailable"}
	s.Require().NoError(store.SaveDefaultBrowser(ctx, "browser.desktop"))
	s.Require().NoError(store.Increment(ctx, SuccessEvent{Identity: known, UnixMS: 321}))
	s.Require().NoError(store.Increment(ctx, SuccessEvent{Identity: unknown}))
	for _, id := range []launchable.Identity{known, secondFavorite} {
		_, err := store.SetFavorite(ctx, id, true)
		s.Require().NoError(err)
	}
	s.Require().NoError(store.Close(ctx))
	db := s.raw(env)
	s.exec(db, `UPDATE launch_usage SET last_success_ms=NULL WHERE provider_id='desktop';
		UPDATE favorite_preferences SET position=4 WHERE item_id='also-unavailable'`)
	entry := notificationEntry(9, notifications.Info, time.Unix(1000, 0).UTC())
	encoded, err := json.Marshal(entry)
	s.Require().NoError(err)
	s.exec(db, `INSERT INTO window_geometry VALUES(1,-10,20,800,600,1);
		INSERT INTO settings_window_geometry VALUES(1,30,40,900,700,1);
		INSERT INTO notification_owners VALUES('owner',1);
		INSERT INTO notification_meta VALUES('next_id',4294967296);
		INSERT INTO notification_tombstones VALUES(7,'owner');`)
	s.exec(db, "INSERT INTO notification_history VALUES(9,'owner',1,?,?)",
		entry.CompletedAt.UnixNano(), string(encoded))
	s.exec(db, `ALTER TABLE launch_usage RENAME TO usage_v9; `+createUsageCurrent+`;
		INSERT INTO launch_usage SELECT provider_id,item_id,launch_count,last_success_ms FROM usage_v9;
		DROP TABLE usage_v9; DROP TABLE alias_preferences; DROP TABLE query_preferences; PRAGMA user_version=7`)
	s.Require().NoError(db.Close())
	store = s.open(env)
	stats, err := store.Load(ctx)
	s.Require().NoError(err)
	s.Equal(int64(321), stats[known].LastSuccess.Int64)
	s.False(stats[unknown].LastSuccess.Valid)
	favorites, err := store.LoadFavorites(ctx)
	s.Require().NoError(err)
	s.Equal([]launchable.Identity{known, secondFavorite}, favorites)
	g, err := store.LoadWindowGeometry(ctx)
	s.Require().NoError(err)
	s.Equal(&WindowGeometry{X: -10, Y: 20, Width: 800, Height: 600, Positioned: true}, g)
	g, err = store.LoadSettingsWindowGeometry(ctx)
	s.Require().NoError(err)
	s.Equal(&WindowGeometry{X: 30, Y: 40, Width: 900, Height: 700, Positioned: true}, g)
	browser, err := store.LoadDefaultBrowser(ctx)
	s.Require().NoError(err)
	s.Equal("browser.desktop", browser)
	var saved string
	s.Require().NoError(store.db.QueryRowContext(ctx,
		"SELECT entry FROM notification_history WHERE id=9").Scan(&saved))
	s.Equal(string(encoded), saved)
	var tombstone string
	s.Require().NoError(store.db.QueryRowContext(ctx,
		"SELECT owner FROM notification_tombstones WHERE id=7").Scan(&tombstone))
	s.Equal("owner", tombstone)
	var nextID int64
	s.Require().NoError(store.db.QueryRowContext(ctx,
		"SELECT value FROM notification_meta WHERE name='next_id'").Scan(&nextID))
	s.Equal(int64(4294967296), nextID)
	aliases, err := store.LoadAliases(ctx)
	s.Require().NoError(err)
	s.Empty(aliases)
	var version int
	s.Require().NoError(store.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version))
	s.Equal(11, version)
}

func (s *StoreSuite) TestAliasRemovalReleasesCanonicalKey() {
	ctx := context.Background()
	store := s.open(s.env())
	first := launchable.Identity{ProviderID: "desktop", ItemID: "first"}
	second := launchable.Identity{ProviderID: "desktop", ItemID: "second"}
	_, err := store.SetAlias(ctx, first, "Reserved")
	s.Require().NoError(err)
	removed, err := store.RemoveAlias(ctx, first)
	s.Require().NoError(err)
	s.Empty(removed)
	owned, err := store.SetAlias(ctx, second, "RESERVED")
	s.Require().NoError(err)
	s.Equal(Alias{Text: "reserved", Key: "reserved"}, owned[second])
}

func (s *StoreSuite) TestInvalidAliasDatabasesRemainUnchanged() {
	for _, kind := range []string{"table", "data", "version", "migration"} {
		s.Run(kind, func() {
			env := s.env()
			store := s.open(env)
			s.Require().NoError(store.Close(context.Background()))
			db := s.raw(env)
			switch kind {
			case "table":
				s.exec(db, "DROP TABLE alias_preferences; CREATE TABLE alias_preferences(item TEXT) STRICT")
			case "data":
				s.exec(db, `INSERT INTO alias_preferences VALUES('desktop','item','invalid','wrong')`)
			case "migration":
				s.exec(db, `DROP TABLE launch_usage; `+createUsageCurrent+`;
					INSERT INTO launch_usage VALUES('desktop','item',15,0); PRAGMA user_version=8;
					INSERT INTO alias_preferences VALUES('desktop','item','invalid','wrong')`)
			case "version":
				s.exec(db, "PRAGMA user_version=12")
			}
			s.Require().NoError(db.Close())
			path, pathErr := env.Path()
			s.Require().NoError(pathErr)
			before, readErr := os.ReadFile(path)
			s.Require().NoError(readErr)
			bad, openErr := Open(context.Background(), env)
			s.Error(openErr)
			s.Nil(bad)
			after, readErr := os.ReadFile(path)
			s.Require().NoError(readErr)
			s.Equal(before, after)
		})
	}
}
