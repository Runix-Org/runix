package usage

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"

	"runix/internal/launchable"
	"runix/internal/notifications"

	"github.com/stretchr/testify/suite"
)

type StoreSuite struct{ suite.Suite }

func TestStoreSuite(t *testing.T) { suite.Run(t, new(StoreSuite)) }

func (s *StoreSuite) env() Environment {
	return Environment{StateHome: filepath.Join(s.T().TempDir(), "missing", "state")}
}

func (s *StoreSuite) open(env Environment) *Store {
	store, err := Open(context.Background(), env)
	s.Require().NoError(err)
	s.T().Cleanup(func() { s.NoError(store.Close(context.Background())) })
	return store
}

func (s *StoreSuite) raw(env Environment) *sql.DB {
	path, err := env.Path()
	s.Require().NoError(err)
	s.Require().NoError(prepareFile(path))
	db, err := sql.Open("sqlite", path)
	s.Require().NoError(err)
	db.SetMaxOpenConns(1)
	s.T().Cleanup(func() { s.NoError(db.Close()) })
	return db
}

func (s *StoreSuite) exec(db *sql.DB, query string, args ...any) {
	_, err := db.ExecContext(context.Background(), query, args...)
	s.Require().NoError(err)
}

func (s *StoreSuite) mode(path string, expected os.FileMode) {
	info, err := os.Stat(path)
	s.Require().NoError(err)
	s.Equal(expected, info.Mode().Perm(), path)
}

func (s *StoreSuite) TestStatePathsAndPrivateCreation() {
	home := s.T().TempDir()
	for _, state := range []string{"", "relative", "../state"} {
		s.Run(state, func() {
			env := Environment{StateHome: state, Home: home}
			path, err := env.Path()
			s.Require().NoError(err)
			s.Equal(filepath.Join(home, ".local/state/runix/db.sqlite"), path)
			s.open(env)
			for _, dir := range []string{".local", ".local/state", ".local/state/runix"} {
				s.mode(filepath.Join(home, dir), 0o700)
			}
			s.mode(path, 0o600)
		})
	}
	for _, env := range []Environment{{}, {Home: "relative"}, {StateHome: "relative", Home: ""}} {
		store, err := Open(context.Background(), env)
		s.Error(err)
		s.Nil(store)
	}
	env := s.env()
	path, err := env.Path()
	s.Require().NoError(err)
	s.Require().NoError(os.MkdirAll(filepath.Dir(path), 0o750))
	s.Require().NoError(os.Chmod(filepath.Dir(path), 0o750))
	s.open(env)
	s.mode(filepath.Dir(path), 0o750)
	s.mode(path, 0o600)
}

func (s *StoreSuite) TestUnsuitableTargetsPreserveData() {
	for _, kind := range []string{"directory", "symlink", "dangling symlink", "fifo", "parent file"} {
		s.Run(kind, func() {
			env := s.env()
			path, err := env.Path()
			s.Require().NoError(err)
			s.Require().NoError(os.MkdirAll(filepath.Dir(path), 0o700))
			target := filepath.Join(s.T().TempDir(), "target")
			data := []byte("do not overwrite")
			s.Require().NoError(os.WriteFile(target, data, 0o600))
			switch kind {
			case "directory":
				s.Require().NoError(os.Mkdir(path, 0o700))
			case "symlink":
				s.Require().NoError(os.Symlink(target, path))
			case "dangling symlink":
				s.Require().NoError(os.Symlink(target+"-missing", path))
			case "fifo":
				s.Require().NoError(syscall.Mkfifo(path, 0o600))
			case "parent file":
				env.StateHome = target
			}
			store, openErr := Open(context.Background(), env)
			s.Error(openErr)
			s.Nil(store)
			preserved, readErr := os.ReadFile(target)
			s.Require().NoError(readErr)
			s.Equal(data, preserved)
			info, statErr := os.Lstat(path)
			if kind != "parent file" {
				s.Require().NoError(statErr)
				s.False(info.Mode().IsRegular())
			}
		})
	}
}

func (s *StoreSuite) TestPersistenceNamespacesAndOwnedSnapshot() {
	env := s.env()
	store := s.open(env)
	ctx := context.Background()
	a := launchable.Identity{ProviderID: "desktop", ItemID: "app.desktop"}
	b := launchable.Identity{ProviderID: "links", ItemID: a.ItemID}
	for i, id := range []launchable.Identity{a, a, b} {
		s.Require().NoError(store.Increment(ctx, SuccessEvent{Identity: id, UnixMS: int64(i)}))
	}
	counts, err := store.Load(ctx)
	s.Require().NoError(err)
	s.Equal(map[launchable.Identity]Statistics{
		a: {Count: 2, LastSuccess: sql.NullInt64{Int64: 1, Valid: true}},
		b: {Count: 1, LastSuccess: sql.NullInt64{Int64: 2, Valid: true}},
	}, counts)
	counts[a] = Statistics{Count: 99}
	s.Require().NoError(store.Close(ctx))
	reopened := s.open(env)
	counts, err = reopened.Load(ctx)
	s.Require().NoError(err)
	s.Equal(int64(2), counts[a].Count)
}

func (s *StoreSuite) TestGeometryRoundTripResetAndCounts() {
	env := s.env()
	store := s.open(env)
	id := launchable.Identity{ProviderID: "desktop", ItemID: "app"}
	s.Require().NoError(store.Increment(context.Background(), SuccessEvent{Identity: id, UnixMS: 1}))
	geometry := WindowGeometry{X: -40, Y: 18, Width: 1280, Height: 720, Positioned: true}
	s.Require().NoError(store.SaveWindowGeometry(context.Background(), geometry))
	loaded, err := store.LoadWindowGeometry(context.Background())
	s.Require().NoError(err)
	s.Equal(&geometry, loaded)
	settings := WindowGeometry{X: 120, Y: 80, Width: 1000, Height: 700, Positioned: true}
	s.Require().NoError(store.SaveSettingsWindowGeometry(context.Background(), settings))
	settingsLoaded, err := store.LoadSettingsWindowGeometry(context.Background())
	s.Require().NoError(err)
	s.Equal(&settings, settingsLoaded)
	reopened, err := Open(context.Background(), env)
	s.Require().NoError(err)
	s.T().Cleanup(func() { s.NoError(reopened.Close(context.Background())) })
	loaded, err = reopened.LoadWindowGeometry(context.Background())
	s.Require().NoError(err)
	s.Equal(&geometry, loaded)
	settingsLoaded, err = reopened.LoadSettingsWindowGeometry(context.Background())
	s.Require().NoError(err)
	s.Equal(&settings, settingsLoaded)
	s.Require().NoError(reopened.ResetSettingsWindowGeometry(context.Background()))
	settingsLoaded, err = reopened.LoadSettingsWindowGeometry(context.Background())
	s.Require().NoError(err)
	s.Nil(settingsLoaded)
	s.Require().NoError(reopened.ResetWindowGeometry(context.Background()))
	loaded, err = reopened.LoadWindowGeometry(context.Background())
	s.Require().NoError(err)
	s.Nil(loaded)
	counts, err := reopened.Load(context.Background())
	s.Require().NoError(err)
	s.Equal(int64(1), counts[id].Count)
}

func (s *StoreSuite) TestInvalidGeometryAndV2Rollback() {
	store := s.open(s.env())
	err := store.SaveWindowGeometry(context.Background(), WindowGeometry{Width: 0, Height: 100})
	s.Error(err)
	loaded, err := store.LoadWindowGeometry(context.Background())
	s.Require().NoError(err)
	s.Nil(loaded)

	env := s.env()
	db := s.raw(env)
	s.exec(db, `CREATE TABLE launch_usage(
		provider_id TEXT NOT NULL CHECK(length(provider_id)>0),
		item_id TEXT NOT NULL CHECK(length(item_id)>0),
		launch_count INTEGER NOT NULL CHECK(launch_count>0), PRIMARY KEY(provider_id,item_id)) STRICT;
		CREATE TABLE window_geometry(id TEXT); PRAGMA user_version=1`)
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
}

func (s *StoreSuite) TestPopulatedV1UpgradePreservesUsage() {
	env := s.env()
	db := s.raw(env)
	s.exec(db, createUsage+`; INSERT INTO launch_usage VALUES ('desktop','kept',5); PRAGMA user_version=1`)
	s.Require().NoError(db.Close())
	store := s.open(env)
	counts, err := store.Load(context.Background())
	s.Require().NoError(err)
	s.Equal(int64(5), counts[launchable.Identity{ProviderID: "desktop", ItemID: "kept"}].Count)
	geometry, err := store.LoadWindowGeometry(context.Background())
	s.Require().NoError(err)
	s.Nil(geometry)
}

func (s *StoreSuite) TestLegacyMigrationPreservesCounts() {
	env := s.env()
	db := s.raw(env)
	s.exec(db, `CREATE TABLE launch_usage(provider_id TEXT NOT NULL, item_id TEXT NOT NULL,
		launch_count INTEGER NOT NULL, PRIMARY KEY(provider_id, item_id));
		INSERT INTO launch_usage VALUES ('desktop', 'missing.desktop', 42), ('links', 'missing.desktop', 7)`)
	s.Require().NoError(db.Close())
	store := s.open(env)
	counts, err := store.Load(context.Background())
	s.Require().NoError(err)
	s.Equal(int64(42), counts[launchable.Identity{ProviderID: "desktop", ItemID: "missing.desktop"}].Count)
	s.Equal(int64(7), counts[launchable.Identity{ProviderID: "links", ItemID: "missing.desktop"}].Count)
	var version int
	s.Require().NoError(store.db.QueryRowContext(context.Background(), "PRAGMA user_version").Scan(&version))
	s.Equal(7, version)
	s.Require().NoError(store.Increment(context.Background(), SuccessEvent{
		Identity: launchable.Identity{ProviderID: "desktop", ItemID: "missing.desktop"},
		UnixMS:   1,
	}))
}

func (s *StoreSuite) TestRejectedDatabasesRemainUnchanged() {
	for _, kind := range []string{"newer", "negative version", "foreign", "bad shape", "invalid legacy", "corrupt"} {
		s.Run(kind, func() {
			env := s.env()
			db := s.raw(env)
			switch kind {
			case "newer":
				s.exec(db, createUsage+`; INSERT INTO launch_usage VALUES ('desktop', 'app', 9);
					PRAGMA user_version = 8`)
			case "negative version":
				s.exec(db, "PRAGMA user_version = -1")
			case "foreign":
				s.exec(db, "CREATE TABLE unrelated(data TEXT); INSERT INTO unrelated VALUES ('keep')")
			case "bad shape":
				s.exec(db, "CREATE TABLE launch_usage(value TEXT); PRAGMA user_version = 1")
			case "invalid legacy":
				s.exec(db, `CREATE TABLE launch_usage(provider_id TEXT, item_id TEXT, launch_count);
					INSERT INTO launch_usage VALUES ('desktop', 'app', 1.5)`)
			}
			s.Require().NoError(db.Close())
			path, err := env.Path()
			s.Require().NoError(err)
			if kind == "corrupt" {
				s.Require().NoError(os.WriteFile(path, []byte("not a SQLite database"), 0o600))
			}
			before, err := os.ReadFile(path)
			s.Require().NoError(err)
			store, openErr := Open(context.Background(), env)
			s.Error(openErr)
			s.Nil(store)
			after, err := os.ReadFile(path)
			s.Require().NoError(err)
			s.Equal(before, after)
		})
	}
}

func (s *StoreSuite) TestOverflowAndInvalidCounts() {
	store := s.open(s.env())
	id := launchable.Identity{ProviderID: "desktop", ItemID: "app"}
	s.exec(store.db,
		"INSERT INTO launch_usage(provider_id,item_id,launch_count,last_success_ms) VALUES (?, ?, ?, ?)",
		id.ProviderID, id.ItemID, int64(math.MaxInt64), int64(4))
	s.ErrorIs(store.Increment(context.Background(), SuccessEvent{Identity: id, UnixMS: 10}), ErrOverflow)
	counts, err := store.Load(context.Background())
	s.Require().NoError(err)
	s.Equal(int64(math.MaxInt64), counts[id].Count)
	s.Equal(sql.NullInt64{Int64: 4, Valid: true}, counts[id].LastSuccess)
	for _, bad := range []launchable.Identity{{}, {ProviderID: "desktop"}, {ItemID: "app"}} {
		s.Error(store.Increment(context.Background(), SuccessEvent{Identity: bad}))
	}
	s.exec(store.db, "PRAGMA ignore_check_constraints = ON; UPDATE launch_usage SET launch_count = -1")
	_, err = store.Load(context.Background())
	s.ErrorContains(err, "invalid identity, launch count")
}

func (s *StoreSuite) TestConcurrentConnectionsDoNotLoseIncrements() {
	env := s.env()
	a, b := s.open(env), s.open(env)
	id := launchable.Identity{ProviderID: "desktop", ItemID: "shared.desktop"}
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for worker, store := range []*Store{a, b} {
		wg.Go(func() {
			for i := range 20 {
				stamp := int64(worker*20 + i)
				if err := store.Increment(context.Background(), SuccessEvent{Identity: id, UnixMS: stamp}); err != nil {
					errs <- err
					return
				}
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		s.Require().NoError(err)
	}
	counts, err := a.Load(context.Background())
	s.Require().NoError(err)
	s.Equal(int64(40), counts[id].Count)
	s.Equal(sql.NullInt64{Int64: 39, Valid: true}, counts[id].LastSuccess)
}

func (s *StoreSuite) TestLockContentionIsBoundedAndDoesNotIncrement() {
	env := s.env()
	store := s.open(env)
	db := s.raw(env)
	s.exec(db, "BEGIN EXCLUSIVE")
	id := launchable.Identity{ProviderID: "desktop", ItemID: "locked"}
	start := time.Now()
	s.Error(store.Increment(context.Background(), SuccessEvent{Identity: id, UnixMS: 1}))
	s.Less(time.Since(start), 2*time.Second)
	_, err := store.Load(context.Background())
	s.Error(err)
	other, err := Open(context.Background(), env)
	s.Error(err)
	s.Nil(other)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	s.ErrorIs(store.Increment(ctx, SuccessEvent{Identity: id}), context.DeadlineExceeded)
	s.exec(db, "ROLLBACK")
	counts, err := store.Load(context.Background())
	s.Require().NoError(err)
	s.Empty(counts)
	s.Require().NoError(store.Increment(context.Background(), SuccessEvent{Identity: id, UnixMS: 1}))
}

func (s *StoreSuite) TestCancellationSerializationAndClose() {
	store := s.open(s.env())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := Open(ctx, s.env())
	s.ErrorIs(err, context.Canceled)
	_, err = store.Load(ctx)
	s.ErrorIs(err, context.Canceled)
	id := launchable.Identity{ProviderID: "desktop", ItemID: "app"}
	s.ErrorIs(store.Increment(ctx, SuccessEvent{Identity: id}), context.Canceled)
	s.ErrorIs(store.Close(ctx), context.Canceled)
	store.gate <- struct{}{}
	deadline, stop := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer stop()
	_, err = store.Load(deadline)
	s.ErrorIs(err, context.DeadlineExceeded)
	s.ErrorIs(store.Close(deadline), context.DeadlineExceeded)
	<-store.gate
	s.Require().NoError(store.Increment(context.Background(), SuccessEvent{Identity: id, UnixMS: 1}))
	s.Require().NoError(store.Close(context.Background()))
	_, err = store.Load(context.Background())
	s.ErrorIs(err, ErrClosed)
	s.ErrorIs(store.Increment(context.Background(), SuccessEvent{Identity: id}), ErrClosed)
	s.NoError(store.Close(context.Background()))
}

func (s *StoreSuite) TestPopulatedV4AndV5UpgradePreservesAllState() {
	for _, version := range []int{4, 5} {
		s.Run(fmt.Sprint(version), func() {
			ctx := context.Background()
			env := s.env()
			db := s.raw(env)
			s.exec(db, createUsage+`; INSERT INTO launch_usage VALUES('desktop','old',8);`+
				createWindowGeometry+`; INSERT INTO window_geometry VALUES(1,-10,20,800,600,1);`+
				createBrowserPreference+`; INSERT INTO browser_preference VALUES(1,'browser.desktop');`+
				createNotificationOwners+`; INSERT INTO notification_owners VALUES('owner',1);`+
				createNotificationTombstones+`; INSERT INTO notification_tombstones VALUES(7,'owner');`+
				createNotificationMeta+`; INSERT INTO notification_meta VALUES('next_id',4294967296);`+
				createNotificationHistory)
			if version == 5 {
				s.exec(db,
					createSettingsWindowGeometry+`; INSERT INTO settings_window_geometry VALUES(1,30,40,900,700,1)`)
			}
			entry := notificationEntry(9, notifications.Info, time.Unix(1000, 0).UTC())
			encoded, err := json.Marshal(entry)
			s.Require().NoError(err)
			s.exec(db, "INSERT INTO notification_history VALUES(9,'owner',1,?,?)",
				entry.CompletedAt.UnixNano(), string(encoded))
			s.exec(db, fmt.Sprintf("PRAGMA user_version=%d", version))
			s.Require().NoError(db.Close())
			store := s.open(env)
			stats, err := store.Load(ctx)
			s.Require().NoError(err)
			id := launchable.Identity{ProviderID: "desktop", ItemID: "old"}
			s.Equal(Statistics{Count: 8}, stats[id])
			g, err := store.LoadWindowGeometry(ctx)
			s.Require().NoError(err)
			s.Equal(&WindowGeometry{X: -10, Y: 20, Width: 800, Height: 600, Positioned: true}, g)
			g, err = store.LoadSettingsWindowGeometry(ctx)
			s.Require().NoError(err)
			if version == 5 {
				s.Equal(&WindowGeometry{X: 30, Y: 40, Width: 900, Height: 700, Positioned: true}, g)
			} else {
				s.Nil(g)
			}
			browser, err := store.LoadDefaultBrowser(ctx)
			s.Require().NoError(err)
			s.Equal("browser.desktop", browser)
			var owner, saved string
			s.Require().NoError(store.db.QueryRowContext(ctx,
				"SELECT owner FROM notification_tombstones WHERE id=7").Scan(&owner))
			s.Equal("owner", owner)
			s.Require().NoError(store.db.QueryRowContext(ctx,
				"SELECT entry FROM notification_history WHERE id=9").Scan(&saved))
			s.Equal(string(encoded), saved)
			s.Require().NoError(store.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version))
			s.Equal(7, version)
			s.Require().NoError(store.Increment(ctx, SuccessEvent{Identity: id, UnixMS: 123}))
			stats, err = store.Load(ctx)
			s.Require().NoError(err)
			s.Equal(Statistics{Count: 9, LastSuccess: sql.NullInt64{Int64: 123, Valid: true}}, stats[id])
		})
	}
}

func (s *StoreSuite) TestLastSuccessKeepsMaximumTimestamp() {
	env := s.env()
	store := s.open(env)
	ctx := context.Background()
	id := launchable.Identity{ProviderID: "desktop", ItemID: "dated"}
	for i, stamp := range []int64{-8, 0, 12, 99, 44} {
		s.Require().NoError(store.Increment(ctx, SuccessEvent{Identity: id, UnixMS: stamp}))
		stats, err := store.Load(ctx)
		s.Require().NoError(err)
		latest := stamp
		if i == 4 {
			latest = 99
		}
		s.Equal(Statistics{Count: int64(i + 1), LastSuccess: sql.NullInt64{Int64: latest, Valid: true}}, stats[id])
	}
	s.Require().NoError(store.Close(ctx))
	store = s.open(env)
	stats, err := store.Load(ctx)
	s.Require().NoError(err)
	s.Equal(Statistics{Count: 5, LastSuccess: sql.NullInt64{Int64: 99, Valid: true}}, stats[id])
}

func (s *StoreSuite) TestFailedSuccessDoesNotPartiallyUpdateStatistics() {
	ctx := context.Background()
	store := s.open(s.env())
	id := launchable.Identity{ProviderID: "desktop", ItemID: "app"}
	s.Require().NoError(store.Increment(ctx, SuccessEvent{Identity: id, UnixMS: 10}))
	s.exec(store.db, `CREATE TRIGGER reject_success AFTER UPDATE ON launch_usage
		BEGIN SELECT RAISE(ABORT, 'fixture write failure'); END`)
	s.Error(store.Increment(ctx, SuccessEvent{Identity: id, UnixMS: 20}))
	stats, err := store.Load(ctx)
	s.Require().NoError(err)
	s.Equal(Statistics{Count: 1, LastSuccess: sql.NullInt64{Int64: 10, Valid: true}}, stats[id])
}

func (s *StoreSuite) TestInvalidUsageUpgradeDoesNotRepairDatabase() {
	for _, kind := range []string{
		"old count", "current count", "missing timestamp", "timestamp type", "required timestamp",
	} {
		s.Run(kind, func() {
			env := s.env()
			store := s.open(env)
			s.Require().NoError(store.Close(context.Background()))
			db := s.raw(env)
			s.exec(db, "DROP TABLE launch_usage")
			switch kind {
			case "old count":
				s.exec(db, createUsage+`; PRAGMA ignore_check_constraints=ON;
					INSERT INTO launch_usage VALUES('desktop','app',-1); PRAGMA user_version=5`)
			case "current count":
				s.exec(db, createUsageCurrent+`; PRAGMA ignore_check_constraints=ON;
					INSERT INTO launch_usage VALUES('desktop','app',-1,123)`)
			case "missing timestamp":
				s.exec(db, createUsage)
			case "timestamp type":
				s.exec(db, `CREATE TABLE launch_usage(provider_id TEXT NOT NULL, item_id TEXT NOT NULL,
					launch_count INTEGER NOT NULL, last_success_ms TEXT, PRIMARY KEY(provider_id,item_id)) STRICT;
					INSERT INTO launch_usage VALUES('desktop','app',1,'bad')`)
			case "required timestamp":
				s.exec(db, `CREATE TABLE launch_usage(provider_id TEXT NOT NULL, item_id TEXT NOT NULL,
					launch_count INTEGER NOT NULL, last_success_ms INTEGER NOT NULL,
					PRIMARY KEY(provider_id,item_id)) STRICT`)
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
