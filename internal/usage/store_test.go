package usage

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"

	"runix/internal/frecency"
	"runix/internal/launchable"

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
	var version int
	s.Require().NoError(store.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version))
	s.Equal(14, version)
	b := launchable.Identity{ProviderID: "links", ItemID: a.ItemID}
	for i, id := range []launchable.Identity{a, a, b} {
		s.Require().NoError(store.Increment(ctx, SuccessEvent{Identity: id, UnixMS: int64(i)}))
	}
	counts, err := store.Load(ctx)
	s.Require().NoError(err)
	s.Equal(int64(2), counts[a].Count)
	s.Equal(sql.NullInt64{Int64: 1, Valid: true}, counts[a].LastSuccess)
	s.Equal(int64(1), counts[b].Count)
	s.Equal(sql.NullInt64{Int64: 2, Valid: true}, counts[b].LastSuccess)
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

func (s *StoreSuite) TestRejectedDatabasesRemainUnchanged() {
	for _, kind := range []string{
		"newer", "negative version", "version 1", "version 2", "version 3", "version 4", "version 5",
		"version 6", "version 7", "version 8", "version 9", "version 10", "version 15",
		"populated unversioned", "foreign", "corrupt",
	} {
		s.Run(kind, func() {
			env := s.env()
			db := s.raw(env)
			switch kind {
			case "newer":
				s.exec(db, createUsageV11+`; PRAGMA user_version=15`)
			case "negative version":
				s.exec(db, "PRAGMA user_version=-1")
			case "populated unversioned":
				s.exec(db, "CREATE TABLE unrelated(data TEXT); INSERT INTO unrelated VALUES('keep')")
			case "foreign":
				s.exec(db, "CREATE TABLE unrelated(data TEXT); "+
					"INSERT INTO unrelated VALUES ('keep'); PRAGMA user_version=11")
			case "corrupt":
				// Raw bytes replace the database after it is closed below.
			default:
				s.exec(db, fmt.Sprintf("PRAGMA user_version=%s", kind[len("version "):]))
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
		`INSERT INTO launch_usage(provider_id,item_id,launch_count,last_success_ms,frecency_score,frecency_reference_ms)
		VALUES (?, ?, ?, ?, 0, 0)`, id.ProviderID, id.ItemID, int64(math.MaxInt64), int64(4))
	s.ErrorIs(store.Increment(context.Background(), SuccessEvent{Identity: id, UnixMS: 10}), ErrOverflow)
	counts, err := store.Load(context.Background())
	s.Require().NoError(err)
	s.Equal(int64(math.MaxInt64), counts[id].Count)
	s.Equal(sql.NullInt64{Int64: 4, Valid: true}, counts[id].LastSuccess)
	s.Equal(frecency.Value{}, counts[id].Frecency)
	for _, bad := range []launchable.Identity{{}, {ProviderID: "desktop"}, {ItemID: "app"}} {
		s.Error(store.Increment(context.Background(), SuccessEvent{Identity: bad}))
	}
	s.exec(store.db, "PRAGMA ignore_check_constraints = ON; UPDATE launch_usage SET launch_count = -1")
	_, err = store.Load(context.Background())
	s.Error(err)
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
	s.Equal(int64(39), counts[id].Frecency.ReferenceMS)
	expected := 0.0
	for stamp := range 40 {
		expected += math.Exp2(-float64(39-stamp) / float64(frecency.HalfLife.Milliseconds()))
	}
	s.InDelta(expected, counts[id].Frecency.Score, 1e-12)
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
		s.Equal(int64(i+1), stats[id].Count)
		s.Equal(sql.NullInt64{Int64: latest, Valid: true}, stats[id].LastSuccess)
	}
	s.Require().NoError(store.Close(ctx))
	store = s.open(env)
	stats, err := store.Load(ctx)
	s.Require().NoError(err)
	s.Equal(int64(5), stats[id].Count)
	s.Equal(sql.NullInt64{Int64: 99, Valid: true}, stats[id].LastSuccess)
}

func (s *StoreSuite) TestInitializedZeroFrecencyDoesNotReseedAfterRestart() {
	env := s.env()
	store := s.open(env)
	ctx := context.Background()
	id := launchable.Identity{ProviderID: "desktop", ItemID: "reset"}
	s.exec(store.db, `INSERT INTO launch_usage
		(provider_id,item_id,launch_count,last_success_ms,frecency_score,frecency_reference_ms)
		VALUES('desktop','reset',100,0,0,1234)`)
	s.Require().NoError(store.Close(ctx))
	store = s.open(env)
	defer store.Close(ctx)
	stats, err := store.Load(ctx)
	s.Require().NoError(err)
	s.Equal(int64(100), stats[id].Count)
	s.Equal(sql.NullInt64{Int64: 0, Valid: true}, stats[id].LastSuccess)
	s.Equal(frecency.Value{ReferenceMS: 1234}, stats[id].Frecency)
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
	s.Equal(int64(1), stats[id].Count)
	s.Equal(sql.NullInt64{Int64: 10, Valid: true}, stats[id].LastSuccess)
	s.Equal(1.0, stats[id].Frecency.Score)
	s.Equal(int64(10), stats[id].Frecency.ReferenceMS)
}

func (s *StoreSuite) TestInvalidFrecencyDatabaseRemainsUnchanged() {
	for _, value := range []float64{-1, math.Inf(1)} {
		s.Run(fmt.Sprint(value), func() {
			env := s.env()
			store := s.open(env)
			s.Require().NoError(store.Close(context.Background()))
			db := s.raw(env)
			s.exec(db, "PRAGMA ignore_check_constraints=ON")
			s.exec(db, `INSERT INTO launch_usage
				(provider_id,item_id,launch_count,last_success_ms,frecency_score,frecency_reference_ms)
				VALUES('desktop','app',1,0,?,0)`, value)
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
