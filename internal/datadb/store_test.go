package datadb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	_ "modernc.org/sqlite"
)

type storeSuite struct {
	suite.Suite
	root string
	env  Environment
}

func TestStoreSuite(t *testing.T) { suite.Run(t, new(storeSuite)) }

func (s *storeSuite) SetupTest() {
	s.root = s.T().TempDir()
	s.env = Environment{DataHome: filepath.Join(s.root, "data"), Home: s.root}
}

func (s *storeSuite) open() *Store {
	store, err := Open(context.Background(), s.env)
	s.Require().NoError(err)
	return store
}

func (s *storeSuite) target() string {
	path, err := s.env.Path()
	s.Require().NoError(err)
	return path
}

func (s *storeSuite) raw(path string) *sql.DB {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	s.Require().NoError(err)
	s.Require().NoError(file.Close())
	db, err := sql.Open("sqlite", path)
	s.Require().NoError(err)
	s.T().Cleanup(func() { _ = db.Close() })
	return db
}

func (s *storeSuite) TestFreshReopenSchemaPragmasAndIntegrity() {
	store := s.open()
	ctx := context.Background()
	check := func() {
		s.Require().NoError(store.Read(ctx, func(tx *sql.Tx) error {
			for pragma, expected := range map[string]int{
				"user_version": 9, "foreign_keys": 1,
				"synchronous": 2, "auto_vacuum": 2,
			} {
				var got int
				if err := tx.QueryRowContext(ctx, "PRAGMA "+pragma).Scan(&got); err != nil {
					return err
				}
				if got != expected {
					return fmt.Errorf("%s=%d, want %d", pragma, got, expected)
				}
			}
			var integrity string
			if err := tx.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&integrity); err != nil {
				return err
			}
			if integrity != "ok" {
				return fmt.Errorf("integrity_check=%q", integrity)
			}
			var fk string
			if err := tx.QueryRowContext(ctx, "PRAGMA foreign_key_check").Scan(&fk); err != sql.ErrNoRows {
				return fmt.Errorf("foreign_key_check: %w", err)
			}
			var version, sourceID string
			if err := tx.QueryRowContext(ctx, "SELECT sqlite_version(),sqlite_source_id()").
				Scan(&version, &sourceID); err != nil {
				return err
			}
			s.T().Logf("SQLite %s; source ID %s", version, sourceID)
			options, err := tx.QueryContext(ctx, "PRAGMA compile_options")
			if err != nil {
				return err
			}
			for options.Next() {
				var option string
				if err = options.Scan(&option); err != nil {
					_ = options.Close()
					return err
				}
				s.T().Log(option)
			}
			if err = errors.Join(options.Err(), options.Close()); err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, `CREATE VIRTUAL TABLE temp.store_fts_probe USING fts5(value)`); err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, "DROP TABLE temp.store_fts_probe")
			return err
		}))
		var journal string
		s.Require().NoError(s.raw(s.target()).QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&journal))
		s.Equal("wal", journal)
	}
	check()
	s.Require().NoError(store.Close(ctx))
	store = s.open()
	check()
	s.Require().NoError(store.Close(ctx))
}

func (s *storeSuite) TestCallbackRollbackSharedWritesCancellationAndCloseAdmission() {
	store := s.open()
	ctx := context.Background()
	boom := errors.New("rollback")
	err := store.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO shortcuts VALUES('rolled',1,'R','r','https://r','','',0)`)
		if err != nil {
			return err
		}
		return boom
	})
	s.ErrorIs(err, boom)
	s.Require().NoError(store.Read(ctx, func(tx *sql.Tx) error {
		var count int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM shortcuts WHERE id='rolled'").Scan(&count); err != nil {
			return err
		}
		if count != 0 {
			return fmt.Errorf("rollback left %d rows", count)
		}
		return nil
	}))
	var workers sync.WaitGroup
	results := make(chan error, 2)
	for i := range 2 {
		workers.Go(func() {
			results <- store.Write(ctx, func(tx *sql.Tx) error {
				_, writeErr := tx.ExecContext(ctx, `INSERT INTO shortcuts VALUES(?,1,?,?,?,'','',0)`,
					fmt.Sprintf("id-%d", i), fmt.Sprintf("Name %d", i), fmt.Sprintf("name-%d", i),
					"https://example.test")
				return writeErr
			})
		})
	}
	workers.Wait()
	close(results)
	for result := range results {
		s.Require().NoError(result)
	}
	s.Require().NoError(store.Read(ctx, func(tx *sql.Tx) error {
		var count int
		if readErr := tx.QueryRowContext(ctx, "SELECT count(*) FROM shortcuts").Scan(&count); readErr != nil {
			return readErr
		}
		s.Equal(2, count)
		return nil
	}))
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	s.ErrorIs(store.Read(cancelled, func(*sql.Tx) error { return nil }), context.Canceled)
	s.Require().NoError(store.Close(ctx))
	s.ErrorIs(store.Write(ctx, func(*sql.Tx) error { return nil }), ErrClosed)
}

func (s *storeSuite) TestRejectUnsupportedAndCorruptDatabase() {
	path := s.target()
	s.Require().NoError(os.MkdirAll(filepath.Dir(path), 0o700))
	db := s.raw(path)
	_, err := db.ExecContext(s.T().Context(), "PRAGMA user_version=99")
	s.Require().NoError(err)
	_, err = Open(context.Background(), s.env)
	s.Error(err)
	_ = db.Close()
	_ = os.Remove(path)
	db = s.raw(path)
	_, err = db.ExecContext(s.T().Context(), "CREATE TABLE wrong(x)")
	s.Require().NoError(err)
	_ = db.Close()
	_, err = Open(context.Background(), s.env)
	s.Error(err)
}

func (s *storeSuite) TestRejectSymlinkAndReadOnlyTarget() {
	path := s.target()
	s.Require().NoError(os.MkdirAll(filepath.Dir(path), 0o700))
	real := filepath.Join(s.root, "real.sqlite")
	s.Require().NoError(os.WriteFile(real, []byte("not sqlite"), 0o600))
	s.Require().NoError(os.Symlink(real, path))
	_, err := Open(context.Background(), s.env)
	s.Error(err)
	_ = os.Remove(path)
	s.Require().NoError(os.WriteFile(path, []byte(""), 0o400))
	_, err = Open(context.Background(), s.env)
	s.Error(err)
}

func (s *storeSuite) TestPhysicalConnectionPoliciesSurviveReplacement() {
	store := s.open()
	defer func() { s.NoError(store.Close(context.Background())) }()
	store.db.SetMaxIdleConns(0)
	for range 2 {
		err := store.Write(context.Background(), func(tx *sql.Tx) error {
			var foreignKeys, busy int
			if err := tx.QueryRowContext(s.T().Context(), "PRAGMA foreign_keys").Scan(&foreignKeys); err != nil {
				return err
			}
			if err := tx.QueryRowContext(s.T().Context(), "PRAGMA busy_timeout").Scan(&busy); err != nil {
				return err
			}
			s.Equal(1, foreignKeys)
			s.Equal(1000, busy)
			_, err := tx.ExecContext(s.T().Context(), `CREATE TABLE parent(id INTEGER PRIMARY KEY);
				CREATE TABLE child(parent_id INTEGER REFERENCES parent(id)); INSERT INTO child VALUES(42)`)
			return err
		})
		s.ErrorContains(err, "FOREIGN KEY constraint failed")
	}
}

func (s *storeSuite) TestBackgroundWriteSkipsBusyAdmissionImmediately() {
	store := s.open()
	defer func() { s.NoError(store.Close(context.Background())) }()
	entered, release := make(chan struct{}), make(chan struct{})
	writer := make(chan error, 1)
	go func() {
		writer <- store.Write(context.Background(), func(*sql.Tx) error {
			close(entered)
			<-release
			return nil
		})
	}()
	<-entered
	start := time.Now()
	admitted, err := store.BackgroundWrite(context.Background(), func(*sql.Tx) error { return nil })
	elapsed := time.Since(start)
	close(release)
	s.Require().NoError(<-writer)
	s.False(admitted)
	s.NoError(err)
	s.Less(elapsed, 100*time.Millisecond)
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = store.BackgroundWrite(canceled, func(*sql.Tx) error { return nil })
	s.ErrorIs(err, context.Canceled)
	s.Require().NoError(store.Close(context.Background()))
	_, err = store.BackgroundWrite(context.Background(), func(*sql.Tx) error { return nil })
	s.ErrorIs(err, ErrClosed)
}
