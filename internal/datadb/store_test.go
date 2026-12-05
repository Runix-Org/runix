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

	"github.com/stretchr/testify/suite"
	_ "modernc.org/sqlite"
)

const legacyShortcuts = `CREATE TABLE shortcuts (
 id TEXT PRIMARY KEY NOT NULL,
 revision INTEGER NOT NULL CHECK(revision > 0),
 name TEXT NOT NULL,
 name_key TEXT NOT NULL UNIQUE,
 url TEXT NOT NULL,
 description TEXT NOT NULL,
 browser_id TEXT NOT NULL,
 private INTEGER NOT NULL CHECK(private IN (0,1))
) STRICT`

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

func (s *storeSuite) seedLegacy(rows ...shortcutRow) string {
	path := filepath.Join(s.env.DataHome, "runix", "shortcuts.sqlite")
	s.Require().NoError(os.MkdirAll(filepath.Dir(path), 0o700))
	db := s.raw(path)
	_, err := db.ExecContext(s.T().Context(), legacyShortcuts+"; PRAGMA user_version=1")
	s.Require().NoError(err)
	for _, row := range rows {
		_, err = db.ExecContext(s.T().Context(), `INSERT INTO shortcuts
			(id,revision,name,name_key,url,description,browser_id,private) VALUES(?,?,?,?,?,?,?,?)`,
			row.id, row.revision, row.name, row.nameKey, row.url, row.description, row.browserID, row.private)
		s.Require().NoError(err)
	}
	s.Require().NoError(db.Close())
	return path
}

type shortcutRow struct {
	id, name, nameKey, url, description, browserID string
	revision                                       int
	private                                        int
}

func (s *storeSuite) readRow(id string) shortcutRow {
	var row shortcutRow
	err := s.raw(s.target()).QueryRowContext(s.T().Context(),
		`SELECT id,revision,name,name_key,url,description,browser_id,private
		FROM shortcuts WHERE id=?`, id).Scan(&row.id, &row.revision, &row.name, &row.nameKey,
		&row.url, &row.description, &row.browserID, &row.private)
	s.Require().NoError(err)
	return row
}

func (s *storeSuite) TestFreshReopenSchemaPragmasAndIntegrity() {
	store := s.open()
	ctx := context.Background()
	check := func() {
		s.Require().NoError(store.Read(ctx, func(tx *sql.Tx) error {
			for pragma, expected := range map[string]int{
				"user_version": 7, "foreign_keys": 1,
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

func (s *storeSuite) TestSchemaFourUpgradeAddsNotesAtomically() {
	path := s.target()
	s.Require().NoError(os.MkdirAll(filepath.Dir(path), 0o700))
	db := s.raw(path)
	_, err := db.ExecContext(s.T().Context(), ShortcutsTable+"; "+importsTable+"; "+
		FavoritePreferencesTable+"; "+AliasPreferencesTable+"; "+BrowserPreferenceTable+"; "+
		TrayColorPreferenceTable+"; PRAGMA user_version=4")
	s.Require().NoError(err)
	s.Require().NoError(db.Close())
	store := s.open()
	s.Require().NoError(store.Read(s.T().Context(), func(tx *sql.Tx) error {
		var version, tables int
		if err := tx.QueryRowContext(s.T().Context(), "PRAGMA user_version").Scan(&version); err != nil {
			return err
		}
		if err := tx.QueryRowContext(s.T().Context(), `SELECT count(*) FROM sqlite_schema WHERE type='table'
			AND name IN ('notes','notes_search')`).Scan(&tables); err != nil {
			return err
		}
		if version != 7 || tables != 2 {
			return fmt.Errorf("version=%d, Notes tables=%d", version, tables)
		}
		return nil
	}))
	s.Require().NoError(store.Close(s.T().Context()))
}

func (s *storeSuite) TestSchemaOneMigrationPreservesShortcutAndDoesNotReplay() {
	want := shortcutRow{"stable-id", "A Name", "a name", "https://example.test/", "desc", "browser-x", 7, 1}
	source := s.seedLegacy(want)
	store := s.open()
	s.Equal(want, s.readRow(want.id))
	var version int
	s.Require().NoError(s.raw(source).QueryRowContext(s.T().Context(), "PRAGMA user_version").Scan(&version))
	s.Equal(2, version)
	var token string
	s.Require().NoError(s.raw(source).QueryRowContext(s.T().Context(), "SELECT token FROM runix_cutover").Scan(&token))
	s.NotEmpty(token)
	var triggerCount int
	s.Require().NoError(s.raw(source).QueryRowContext(s.T().Context(),
		`SELECT count(*) FROM sqlite_schema WHERE type='trigger'
		AND name LIKE 'runix_retired_%'`).Scan(&triggerCount))
	s.Equal(3, triggerCount)
	s.Require().NoError(store.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.ExecContext(s.T().Context(),
			"UPDATE shortcuts SET name='Edited', name_key='edited', revision=8 WHERE id=?", want.id)
		return err
	}))
	s.Require().NoError(store.Close(context.Background()))
	store = s.open()
	s.Equal("Edited", s.readRow(want.id).name)
	s.Equal(8, s.readRow(want.id).revision)
	s.Require().NoError(store.Close(context.Background()))
}

func (s *storeSuite) TestPopulatedTargetConflictPreservesBoth() {
	old := shortcutRow{"old", "Old", "old", "https://old.test", "", "", 1, 0}
	newRow := shortcutRow{"new", "New", "new", "https://new.test", "", "", 2, 1}
	store := s.open()
	s.Require().NoError(store.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.ExecContext(s.T().Context(), `INSERT INTO shortcuts VALUES(?,?,?,?,?,?,?,?)`,
			newRow.id, newRow.revision,
			newRow.name, newRow.nameKey, newRow.url, newRow.description, newRow.browserID, newRow.private)
		return err
	}))
	s.Require().NoError(store.Close(context.Background()))
	s.seedLegacy(old)
	_, err := Open(context.Background(), s.env)
	s.Error(err, "an independently populated DATA target must conflict with the legacy source")
	s.Equal(newRow, s.readRow(newRow.id))
	var sourceCount int
	s.Require().NoError(s.raw(filepath.Join(s.env.DataHome, "runix", "shortcuts.sqlite")).
		QueryRowContext(s.T().Context(), "SELECT count(*) FROM shortcuts WHERE id=?", old.id).Scan(&sourceCount))
	s.Equal(1, sourceCount, "conflict must preserve the old source row")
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

func (s *storeSuite) TestLockedLegacyOpenPreservesSourceAndDoesNotPublishTarget() {
	row := shortcutRow{"locked", "Locked", "locked", "https://locked.test", "", "", 1, 0}
	source := s.seedLegacy(row)
	locked := s.raw(source)
	_, err := locked.ExecContext(s.T().Context(), "BEGIN IMMEDIATE")
	s.Require().NoError(err)
	_, err = Open(context.Background(), s.env)
	s.Error(err)
	var count int
	s.Require().NoError(locked.QueryRowContext(s.T().Context(), "SELECT count(*) FROM shortcuts").Scan(&count))
	s.Equal(1, count)
	_, err = locked.ExecContext(s.T().Context(), "ROLLBACK")
	s.Require().NoError(err)
	_ = locked.Close()
	target := s.raw(s.target())
	var targetRows int
	s.Require().NoError(target.QueryRowContext(s.T().Context(), "SELECT count(*) FROM shortcuts").Scan(&targetRows))
	s.Equal(0, targetRows, "a failed source lock must not publish imported content")
	var receiptCount int
	s.Require().NoError(target.QueryRowContext(s.T().Context(),
		"SELECT count(*) FROM data_imports").Scan(&receiptCount))
	s.Equal(0, receiptCount)
}

func (s *storeSuite) TestFrozenActiveConnectionRejectsWrites() {
	row := shortcutRow{"frozen", "Frozen", "frozen", "https://frozen.test", "", "", 1, 0}
	source := s.seedLegacy(row)
	active := s.raw(source)
	_, err := active.ExecContext(s.T().Context(), "PRAGMA journal_mode=WAL")
	s.Require().NoError(err)
	store := s.open()
	for _, statement := range []string{
		`INSERT INTO shortcuts VALUES('late',1,'Late','late','https://late.test','','',0)`,
		`UPDATE shortcuts SET name='Changed' WHERE id='frozen'`,
		`DELETE FROM shortcuts WHERE id='frozen'`,
	} {
		_, err = active.ExecContext(s.T().Context(), statement)
		s.ErrorContains(err, "restart runix")
	}
	var count int
	s.Require().NoError(active.QueryRowContext(s.T().Context(),
		"SELECT count(*) FROM shortcuts WHERE id='frozen'").Scan(&count))
	s.Equal(1, count)
	_, err = active.ExecContext(s.T().Context(), "PRAGMA user_version")
	s.NoError(err)
	s.Require().NoError(store.Close(context.Background()))
}

func (s *storeSuite) TestInterruptedFreezeResumesWithoutLosingRows() {
	want := shortcutRow{"resume", "Resume", "resume", "https://resume.test", "Keep", "missing.desktop", 9, 1}
	source := s.seedLegacy(want)
	token, err := freezeLegacy(context.Background(), s.raw(source), s.target(), "")
	s.Require().NoError(err)
	s.NotEmpty(token)
	store := s.open()
	s.Equal(want, s.readRow(want.id))
	s.Require().NoError(store.Close(context.Background()))
	store = s.open()
	s.Equal(want, s.readRow(want.id))
	s.Require().NoError(store.Close(context.Background()))
}

func (s *storeSuite) TestExistingVacuumModesAndSamePathSchemaOneUpgrade() {
	for _, samePath := range []bool{false, true} {
		for _, mode := range []int{0, 1, 2} {
			s.Run(fmt.Sprintf("same-path-%t-mode-%d", samePath, mode), func() {
				s.SetupTest()
				path := s.target()
				if !samePath {
					path = filepath.Join(filepath.Dir(path), "shortcuts.sqlite")
				}
				s.Require().NoError(os.MkdirAll(filepath.Dir(path), 0o700))
				db := s.raw(path)
				_, err := db.ExecContext(s.T().Context(),
					fmt.Sprintf("PRAGMA auto_vacuum=%d;", mode)+legacyShortcuts+"; PRAGMA user_version=1")
				s.Require().NoError(err)
				s.Require().NoError(db.Close())
				store := s.open()
				s.Require().NoError(store.Read(context.Background(), func(tx *sql.Tx) error {
					var got int
					if readErr := tx.QueryRowContext(s.T().Context(), "PRAGMA auto_vacuum").Scan(&got); readErr != nil {
						return readErr
					}
					s.Equal(mode, got)
					return nil
				}))
				s.Require().NoError(store.Close(context.Background()))
			})
		}
	}
}

func (s *storeSuite) TestInvalidLegacyInputsDoNotBecomeEmptyStorage() {
	for _, kind := range []string{"unsupported", "corrupt", "symlink", "read-only"} {
		s.Run(kind, func() {
			s.SetupTest()
			path := s.seedLegacy(shortcutRow{"keep", "Keep", "keep", "https://keep.test", "", "", 1, 0})
			switch kind {
			case "unsupported":
				_, err := s.raw(path).ExecContext(s.T().Context(), "PRAGMA user_version=99")
				s.Require().NoError(err)
			case "corrupt":
				s.Require().NoError(os.WriteFile(path, []byte("not sqlite"), 0o600))
			case "symlink":
				s.Require().NoError(os.Rename(path, path+".original"))
				s.Require().NoError(os.Symlink(path+".original", path))
			case "read-only":
				s.Require().NoError(os.Chmod(path, 0o400))
			}
			before, err := os.ReadFile(path)
			s.Require().NoError(err)
			store, err := Open(context.Background(), s.env)
			s.Error(err)
			s.Nil(store)
			after, err := os.ReadFile(path)
			s.Require().NoError(err)
			s.Equal(before, after)
		})
	}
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
