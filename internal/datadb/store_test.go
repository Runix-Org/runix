package datadb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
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

func (s *storeSuite) makeLegacyShortcuts(db *sql.DB) {
	ctx := context.Background()
	_, err := db.ExecContext(ctx, `ALTER TABLE shortcuts RENAME TO shortcuts_grouped`)
	s.Require().NoError(err)
	_, err = db.ExecContext(ctx, legacyShortcutsTable)
	s.Require().NoError(err)
	_, err = db.ExecContext(ctx, `INSERT INTO shortcuts
		(id,revision,name,name_key,url,description,browser_id,private)
		SELECT id,revision,name,name_key,url,description,browser_id,private FROM shortcuts_grouped`)
	s.Require().NoError(err)
	_, err = db.ExecContext(ctx, "DROP TABLE shortcuts_grouped")
	s.Require().NoError(err)
	_, err = db.ExecContext(ctx, "DROP TABLE shortcut_groups")
	s.Require().NoError(err)
}

func (s *storeSuite) TestFreshReopenSchemaPragmasAndIntegrity() {
	store := s.open()
	ctx := context.Background()
	check := func() {
		s.Require().NoError(store.Read(ctx, func(tx *sql.Tx) error {
			for pragma, expected := range map[string]int{
				"user_version": 11, "foreign_keys": 1,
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
			var groupID, name, icon string
			var root, search, system int
			if err := tx.QueryRowContext(ctx, `SELECT id,name,icon,show_in_root,include_in_search,system
				FROM shortcut_groups WHERE id=?`, GeneralGroupID).Scan(
				&groupID, &name, &icon, &root, &search, &system); err != nil {
				return err
			}
			if groupID != GeneralGroupID || name != "General" || icon != DefaultGroupIcon ||
				root != 1 || search != 1 || system != 1 {
				return fmt.Errorf("unexpected General group: %q %q %q %d %d %d",
					groupID, name, icon, root, search, system)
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

func (s *storeSuite) TestSchemaTenMigrationRollsBackOnLaterValidationFailure() {
	ctx := context.Background()
	store := s.open()
	s.Require().NoError(store.Close(ctx))
	db := s.raw(s.target())
	s.makeLegacyShortcuts(db)
	_, err := db.ExecContext(ctx, "DROP TABLE settings")
	s.Require().NoError(err)
	_, err = db.ExecContext(ctx, "CREATE TABLE settings (key TEXT PRIMARY KEY, value TEXT) STRICT")
	s.Require().NoError(err)
	_, err = db.ExecContext(ctx, "PRAGMA user_version=10")
	s.Require().NoError(err)
	s.Require().NoError(db.Close())
	_, err = Open(ctx, s.env)
	s.Error(err)
	db = s.raw(s.target())
	var version int
	s.Require().NoError(db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version))
	s.Equal(10, version)
	tx, err := db.BeginTx(ctx, nil)
	s.Require().NoError(err)
	s.Require().NoError(validateTable(ctx, tx, "shortcuts", legacyShortcutsTable))
	s.Require().NoError(tx.Rollback())
}

func (s *storeSuite) TestLegacyShortcutSchemaRejectedBeforeMigration() {
	ctx := context.Background()
	store := s.open()
	s.Require().NoError(store.Close(ctx))
	db := s.raw(s.target())
	s.makeLegacyShortcuts(db)
	_, err := db.ExecContext(ctx, "ALTER TABLE shortcuts ADD COLUMN unexpected TEXT")
	s.Require().NoError(err)
	_, err = db.ExecContext(ctx, "PRAGMA user_version=10")
	s.Require().NoError(err)
	s.Require().NoError(db.Close())
	_, err = Open(ctx, s.env)
	s.Error(err)
	db = s.raw(s.target())
	var version int
	s.Require().NoError(db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version))
	s.Equal(10, version)
	var groups int
	s.Require().NoError(db.QueryRowContext(ctx,
		"SELECT count(*) FROM sqlite_schema WHERE type='table' AND name='shortcut_groups'").Scan(&groups))
	s.Zero(groups)
}

func (s *storeSuite) TestShortcutGroupForeignKeyAndBooleanConstraints() {
	store := s.open()
	ctx := context.Background()
	s.Require().NoError(store.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO shortcuts
			(id,revision,name,name_key,url,description,browser_id,private,group_id)
			VALUES('orphan',1,'Orphan','orphan','','','',0,'missing')`)
		s.Error(err)
		_, err = tx.ExecContext(ctx, `INSERT INTO shortcut_groups(id,name,name_key,show_in_root)
			VALUES('bad','Bad','bad',2)`)
		s.Error(err)
		_, err = tx.ExecContext(ctx, `INSERT INTO shortcuts
			(id,revision,name,name_key,url,description,browser_id,private,group_id)
			VALUES('member',1,'Member','member','','','',0,?)`, GeneralGroupID)
		s.NoError(err)
		_, err = tx.ExecContext(ctx, "DELETE FROM shortcut_groups WHERE id=?", GeneralGroupID)
		s.Error(err)
		return nil
	}))
	s.Require().NoError(store.Close(ctx))
}

func (s *storeSuite) TestSchemaTenMigrationPreservesShortcutAndUnrelatedData() {
	s.checkGroupMigrationPreservesContent(10)
}

func (s *storeSuite) TestSchemaNineGroupMigrationPreservesContent() {
	s.checkGroupMigrationPreservesContent(9)
}

func (s *storeSuite) checkGroupMigrationPreservesContent(legacyVersion int) {
	ctx := context.Background()
	statePath := filepath.Join(s.root, "state.sqlite")
	state := s.raw(statePath)
	_, err := state.ExecContext(ctx, `CREATE TABLE settings(key TEXT PRIMARY KEY,value TEXT) STRICT;
		INSERT INTO settings VALUES('history','retained'); PRAGMA user_version=15`)
	s.Require().NoError(err)
	s.Require().NoError(state.Close())
	stateBefore, err := os.ReadFile(statePath)
	s.Require().NoError(err)
	store := s.open()
	s.Require().NoError(store.Write(ctx, func(tx *sql.Tx) error {
		if _, writeErr := tx.ExecContext(ctx, `INSERT INTO shortcuts
			(id,revision,name,name_key,url,description,browser_id,private,group_id)
			VALUES('kept',7,'Kept','kept','https://example.test','description','browser',1,?)`,
			GeneralGroupID); writeErr != nil {
			return writeErr
		}
		if _, writeErr := tx.ExecContext(ctx,
			`INSERT INTO notes(id,content,title,created_ms,updated_ms,revision)
			VALUES('note','body','title',1,2,3)`); writeErr != nil {
			return writeErr
		}
		if _, writeErr := tx.ExecContext(ctx, `INSERT INTO media_objects
			(id,sha256,format,width,height,size_bytes,created_ms) VALUES('media',?,'png',1,1,1,4)`,
			make([]byte, 32)); writeErr != nil {
			return writeErr
		}
		if _, writeErr := tx.ExecContext(ctx,
			"INSERT INTO media_blobs(media_id,payload) VALUES('media',?)", []byte{1}); writeErr != nil {
			return writeErr
		}
		for _, statement := range []string{
			`INSERT INTO alias_preferences VALUES('shortcut','kept','saved','saved')`,
			`INSERT INTO browser_preference VALUES(1,'browser.desktop')`,
			`INSERT INTO appearance_preference VALUES(1,'{"theme":"retained"}')`,
			`INSERT INTO tray_color_preference VALUES(1,'auto')`,
			`INSERT INTO note_attachments VALUES('attachment','note','media','image.png',5,NULL)`,
		} {
			if _, writeErr := tx.ExecContext(ctx, statement); writeErr != nil {
				return writeErr
			}
		}
		if _, writeErr := tx.ExecContext(ctx,
			`INSERT INTO settings(key,value) VALUES('preserve','{"keep":true}')`); writeErr != nil {
			return writeErr
		}
		_, writeErr := tx.ExecContext(ctx, `INSERT INTO favorite_preferences(provider_id,item_id,position)
			VALUES('provider','item',0)`)
		return writeErr
	}))
	s.Require().NoError(store.Close(ctx))
	db := s.raw(s.target())
	s.makeLegacyShortcuts(db)
	_, err = db.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version=%d", legacyVersion))
	s.Require().NoError(err)
	s.Require().NoError(db.Close())
	migrated := s.open()
	s.Require().NoError(migrated.Read(ctx, func(tx *sql.Tx) error {
		var revision, private, version int
		var mediaPayload []byte
		var name, url, description, browser, group, note, setting, favorite string
		if readErr := tx.QueryRowContext(ctx, `SELECT revision,name,url,description,browser_id,private,group_id
			FROM shortcuts WHERE id='kept'`).Scan(
			&revision, &name, &url, &description, &browser, &private, &group); readErr != nil {
			return readErr
		}
		s.Equal(7, revision)
		s.Equal("Kept", name)
		s.Equal("https://example.test", url)
		s.Equal("description", description)
		s.Equal("browser", browser)
		s.Equal(1, private)
		s.Equal(GeneralGroupID, group)
		if readErr := tx.QueryRowContext(ctx, "SELECT content FROM notes WHERE id='note'").Scan(&note); readErr != nil {
			return readErr
		}
		if readErr := tx.QueryRowContext(ctx,
			"SELECT value FROM settings WHERE key='preserve'").Scan(&setting); readErr != nil {
			return readErr
		}
		if readErr := tx.QueryRowContext(ctx,
			"SELECT item_id FROM favorite_preferences WHERE provider_id='provider'").Scan(&favorite); readErr != nil {
			return readErr
		}
		if readErr := tx.QueryRowContext(ctx,
			"SELECT payload FROM media_blobs WHERE media_id='media'").Scan(&mediaPayload); readErr != nil {
			return readErr
		}
		s.Equal([]byte{1}, mediaPayload)
		if readErr := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); readErr != nil {
			return readErr
		}
		s.Equal("body", note)
		s.Equal(`{"keep":true}`, setting)
		s.Equal("item", favorite)
		s.Equal(11, version)
		for query, expected := range map[string]string{
			"SELECT alias_text FROM alias_preferences WHERE item_id='kept'": "saved",
			"SELECT desktop_id FROM browser_preference":                     "browser.desktop",
			"SELECT value FROM appearance_preference":                       `{"theme":"retained"}`,
			"SELECT mode FROM tray_color_preference":                        "auto",
			"SELECT filename FROM note_attachments WHERE id='attachment'":   "image.png",
		} {
			var value string
			if readErr := tx.QueryRowContext(ctx, query).Scan(&value); readErr != nil {
				return readErr
			}
			s.Equal(expected, value)
		}
		var integrity string
		if readErr := tx.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&integrity); readErr != nil {
			return readErr
		}
		s.Equal("ok", integrity)
		rows, readErr := tx.QueryContext(ctx, "PRAGMA foreign_key_check")
		if readErr != nil {
			return readErr
		}
		s.False(rows.Next())
		if readErr = errors.Join(rows.Err(), rows.Close()); readErr != nil {
			return readErr
		}
		return nil
	}))
	s.Require().NoError(migrated.Close(ctx))
	reopened := s.open()
	s.Require().NoError(reopened.Close(ctx))
	stateAfter, err := os.ReadFile(statePath)
	s.Require().NoError(err)
	s.Equal(stateBefore, stateAfter, "DATA migration leaves STATE bytes unchanged")
}

func (s *storeSuite) TestSchemaNineMigrationRemovesRetryReasonAndPreservesMalformedAssignments() {
	ctx := context.Background()
	store := s.open()
	s.Require().NoError(store.Close(ctx))
	db := s.raw(s.target())
	for key, value := range map[string]string{
		"hotkey_assignments": `[{"id":"one","action":"toggle","enabled":true,` +
			`"retry_reason":"cancelled","preferred":{"key":"A"}},` +
			`{"id":"two","action":"open","enabled":false,"retry_reason":"revoked"}]`,
		"unrelated": `{"keep":true}`,
	} {
		_, err := db.ExecContext(ctx, "INSERT OR REPLACE INTO settings(key,value) VALUES(?,?)", key, value)
		s.Require().NoError(err)
	}
	s.makeLegacyShortcuts(db)
	_, err := db.ExecContext(ctx, "PRAGMA user_version=9")
	s.Require().NoError(err)
	s.Require().NoError(db.Close())

	migrated := s.open()
	s.Require().NoError(migrated.Read(ctx, func(tx *sql.Tx) error {
		var assignments, unrelated string
		if err := tx.QueryRowContext(ctx,
			"SELECT value FROM settings WHERE key='hotkey_assignments'").Scan(&assignments); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx,
			"SELECT value FROM settings WHERE key='unrelated'").Scan(&unrelated); err != nil {
			return err
		}
		s.JSONEq(`[{"id":"one","action":"toggle","enabled":true,"preferred":{"key":"A"}},`+
			`{"id":"two","action":"open","enabled":false}]`, assignments)
		s.JSONEq(`{"keep":true}`, unrelated)
		return nil
	}))
	s.Require().NoError(migrated.Close(ctx))
	reopened := s.open()
	s.Require().NoError(reopened.Close(ctx))
}

func (s *storeSuite) TestSchemaNineMigrationLeavesMalformedAssignmentsIntact() {
	ctx := context.Background()
	store := s.open()
	s.Require().NoError(store.Close(ctx))
	db := s.raw(s.target())
	malformed := `[{"id":"one","retry_reason":"cancelled"},null]`
	_, err := db.ExecContext(ctx, "INSERT INTO settings(key,value) VALUES('hotkey_assignments',?)", malformed)
	s.Require().NoError(err)
	s.makeLegacyShortcuts(db)
	_, err = db.ExecContext(ctx, "PRAGMA user_version=9")
	s.Require().NoError(err)
	s.Require().NoError(db.Close())
	migrated := s.open()
	s.Require().NoError(migrated.Read(ctx, func(tx *sql.Tx) error {
		var got string
		if err := tx.QueryRowContext(ctx,
			"SELECT value FROM settings WHERE key='hotkey_assignments'").Scan(&got); err != nil {
			return err
		}
		s.Equal(malformed, got)
		return nil
	}))
	s.Require().NoError(migrated.Close(ctx))
}

func (s *storeSuite) TestCallbackRollbackSharedWritesCancellationAndCloseAdmission() {
	store := s.open()
	ctx := context.Background()
	boom := errors.New("rollback")
	err := store.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx,
			`INSERT INTO shortcuts VALUES('rolled',1,'R','r','https://r','','',0,?)`, GeneralGroupID)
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
				_, writeErr := tx.ExecContext(ctx, `INSERT INTO shortcuts VALUES(?,1,?,?,?,'','',0,?)`,
					fmt.Sprintf("id-%d", i), fmt.Sprintf("Name %d", i), fmt.Sprintf("name-%d", i),
					"https://example.test", GeneralGroupID)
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

func (s *storeSuite) TestSnapshotAndMaintenanceAdmission() {
	store := s.open()
	defer store.Close(context.Background())
	snapshot, err := store.Snapshot(context.Background())
	s.Require().NoError(err)
	s.NotZero(snapshot.At)
	s.Positive(snapshot.PageSize)
	s.Positive(snapshot.PageCount)
	s.Equal(snapshot.MainBytes+snapshot.WALBytes, snapshot.PhysicalBytes())
	release, err := store.BeginMaintenance()
	s.Require().NoError(err)
	_, err = store.BeginMaintenance()
	s.ErrorIs(err, ErrMaintenanceBusy)
	called, err := store.BackgroundWrite(context.Background(), func(*sql.Tx) error { return nil })
	s.NoError(err)
	s.True(called, "maintenance token alone must not block coordinator background batches")
	suspendedRelease := store.SuspendBackground()
	called, err = store.BackgroundWrite(context.Background(), func(*sql.Tx) error { return nil })
	s.NoError(err)
	s.False(called)
	suspendedRelease()
	release()
}

func (s *storeSuite) TestFullCompactionModesPreserveContentAndIntegrity() {
	for _, initialMode := range []struct {
		name  string
		value int
	}{{"none", 0}, {"full", 1}} {
		s.Run(initialMode.name, func() {
			store, openErr := Open(context.Background(), Environment{DataHome: s.T().TempDir()})
			s.Require().NoError(openErr)
			defer func() { s.NoError(store.Close(context.Background())) }()
			_, modeErr := store.db.ExecContext(s.T().Context(),
				fmt.Sprintf("PRAGMA auto_vacuum=%d", initialMode.value))
			s.Require().NoError(modeErr)
			_, modeErr = store.db.ExecContext(s.T().Context(), "VACUUM")
			s.Require().NoError(modeErr)
			const body = "content identity preserved by full compaction; "
			for i := range 80 {
				id := fmt.Sprintf("note-%03d", i)
				err := store.Write(context.Background(), func(tx *sql.Tx) error {
					_, insertErr := tx.ExecContext(s.T().Context(),
						`INSERT INTO notes(id,content,title,created_ms,updated_ms,revision) VALUES(?,?,?,?,?,1)`,
						id, strings.Repeat(body, 100), id, i, i)
					return insertErr
				})
				s.Require().NoError(err)
			}
			err := store.Write(context.Background(), func(tx *sql.Tx) error {
				_, deleteErr := tx.ExecContext(s.T().Context(), `DELETE FROM notes WHERE id >= 'note-040'`)
				return deleteErr
			})
			s.Require().NoError(err)
			_, err = store.db.ExecContext(s.T().Context(),
				`INSERT INTO media_objects(id,sha256,format,width,height,size_bytes,created_ms) VALUES(?,?,?,?,?,?,?)`,
				"media-1", make([]byte, 32), "png", 1, 1, 4, 1)
			s.Require().NoError(err)
			_, err = store.db.ExecContext(s.T().Context(),
				`INSERT INTO media_blobs(media_id,payload) VALUES('media-1',x'01020304')`)
			s.Require().NoError(err)
			_, err = store.db.ExecContext(s.T().Context(),
				`INSERT INTO note_attachments(id,note_id,media_id,created_ms) VALUES(?,?,?,?)`,
				"attachment-1", "note-000", "media-1", 1)
			s.Require().NoError(err)
			before, err := store.Snapshot(context.Background())
			s.Require().NoError(err)
			var sqliteVersion string
			s.Require().NoError(store.db.QueryRowContext(
				s.T().Context(), `SELECT sqlite_version()`).Scan(&sqliteVersion))
			s.T().Logf("SQLite %s; auto_vacuum before=%d", sqliteVersion, before.AutoVacuum)
			s.Equal(initialMode.value, before.AutoVacuum)
			result, err := store.Compact(context.Background())
			s.Require().NoError(err)
			s.T().Logf("auto_vacuum after=%d; physical bytes before=%d after=%d saved=%d no_gain=%t",
				result.After.AutoVacuum, result.Before.PhysicalBytes(), result.After.PhysicalBytes(),
				result.SavedBytes, result.NoGain)
			s.Equal(before.ActiveNotes, result.After.ActiveNotes)
			s.Equal(int64(40), result.After.ActiveNotes)
			incremental, err := store.Incremental(context.Background(), 256)
			s.Require().NoError(err)
			s.Equal(2, incremental.AutoVacuum)
			s.True(result.SavedBytes > 0, "populated database should report physical bytes reclaimed")
			var noteCount int64
			err = store.Read(context.Background(), func(tx *sql.Tx) error {
				return tx.QueryRowContext(s.T().Context(),
					`SELECT count(*) FROM notes WHERE content=?`, strings.Repeat(body, 100)).Scan(&noteCount)
			})
			s.NoError(err)
			s.Equal(int64(40), noteCount)
			var attachmentCount int64
			err = store.Read(context.Background(), func(tx *sql.Tx) error {
				return tx.QueryRowContext(s.T().Context(),
					`SELECT count(*) FROM note_attachments WHERE id='attachment-1' `+
						`AND note_id='note-000' AND media_id='media-1'`).Scan(&attachmentCount)
			})
			s.NoError(err)
			s.Equal(int64(1), attachmentCount)
			var payload []byte
			err = store.Read(s.T().Context(), func(tx *sql.Tx) error {
				return tx.QueryRowContext(s.T().Context(),
					`SELECT payload FROM media_blobs WHERE media_id='media-1'`).Scan(&payload)
			})
			s.Require().NoError(err)
			s.Equal([]byte{1, 2, 3, 4}, payload)
			var integrity string
			err = store.Read(context.Background(), func(tx *sql.Tx) error {
				if integrityErr := tx.QueryRowContext(
					s.T().Context(), `PRAGMA integrity_check`).Scan(&integrity); integrityErr != nil {
					return integrityErr
				}
				rows, queryErr := tx.QueryContext(s.T().Context(), `PRAGMA foreign_key_check`)
				if queryErr != nil {
					return queryErr
				}
				defer rows.Close()
				if rows.Next() {
					return errors.New("foreign key violation after compaction")
				}
				return rows.Err()
			})
			s.NoError(err)
			s.Equal("ok", integrity)
		})
	}
}

func (s *storeSuite) TestSecondCompactionReportsNoGain() {
	store := s.open()
	defer func() { s.NoError(store.Close(context.Background())) }()
	store.freeSpace = func(string) (int64, error) { return 1 << 60, nil }
	_, err := store.Compact(context.Background())
	s.Require().NoError(err)
	result, err := store.Compact(context.Background())
	s.Require().NoError(err)
	s.Equal(result.SavedBytes <= 0, result.NoGain)
	s.True(result.NoGain, "stable second VACUUM should not claim a physical gain")
}

func (s *storeSuite) TestReadOnlyCompactionFailureReleasesGate() {
	store := s.open()
	path := store.FilePath()
	s.NoError(store.Close(context.Background()))
	u := url.URL{Scheme: "file", Path: path}
	u.RawQuery = url.Values{"mode": {"ro"}}.Encode()
	db, err := sql.Open("sqlite", u.String())
	s.Require().NoError(err)
	defer db.Close()
	db.SetMaxOpenConns(1)
	readonly := &Store{db: db, gate: make(chan struct{}, 1), path: path}
	_, err = readonly.Compact(context.Background())
	s.Error(err)
	s.NoError(readonly.tryAcquire())
	<-readonly.gate
}

func (s *storeSuite) TestCompactionFailuresReleaseGate() {
	store := s.open()
	defer func() { s.NoError(store.Close(context.Background())) }()
	store.freeSpace = func(string) (int64, error) { return 0, nil }
	_, err := store.Compact(context.Background())
	s.ErrorContains(err, "insufficient free space")
	err = store.Write(context.Background(), func(*sql.Tx) error { return nil })
	s.NoError(err)
	store.freeSpace = func(string) (int64, error) { return 0, errors.New("statfs denied") }
	_, err = store.Preflight(context.Background())
	s.ErrorContains(err, "statfs denied")
	err = store.Write(context.Background(), func(*sql.Tx) error { return nil })
	s.NoError(err)
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = store.Compact(canceled)
	s.ErrorIs(err, context.Canceled)
	err = store.Write(context.Background(), func(*sql.Tx) error { return nil })
	s.NoError(err)
	_, err = store.Incremental(context.Background(), 257)
	s.Error(err)
	_, err = store.Incremental(context.Background(), 0)
	s.Error(err)
}

func (s *storeSuite) TestCompactCheckpointBusyForExternalReader() {
	store := s.open()
	defer func() { s.NoError(store.Close(context.Background())) }()
	store.freeSpace = func(string) (int64, error) { return 1 << 60, nil }
	raw := s.raw(store.FilePath())
	_, err := raw.ExecContext(s.T().Context(), `PRAGMA journal_mode=WAL`)
	s.Require().NoError(err)
	err = store.Write(context.Background(), func(tx *sql.Tx) error {
		_, insertErr := tx.ExecContext(s.T().Context(), `INSERT INTO notes VALUES('busy','x','x',1,1,NULL,1)`)
		return insertErr
	})
	s.Require().NoError(err)
	reader, err := raw.BeginTx(s.T().Context(), nil)
	s.Require().NoError(err)
	var count int
	s.Require().NoError(reader.QueryRowContext(s.T().Context(), `SELECT count(*) FROM notes`).Scan(&count))
	_, err = store.Compact(context.Background())
	s.ErrorContains(err, "WAL checkpoint is busy")
	s.NoError(reader.Rollback())
	err = store.Write(context.Background(), func(*sql.Tx) error { return nil })
	s.NoError(err)
}

func (s *storeSuite) TestCompactCheckpointBusyForExternalWriter() {
	store := s.open()
	defer func() { s.NoError(store.Close(context.Background())) }()
	store.freeSpace = func(string) (int64, error) { return 1 << 60, nil }
	raw := s.raw(store.FilePath())
	_, err := raw.ExecContext(s.T().Context(), `PRAGMA journal_mode=WAL`)
	s.Require().NoError(err)
	writer, err := raw.BeginTx(s.T().Context(), nil)
	s.Require().NoError(err)
	_, err = writer.ExecContext(s.T().Context(), `INSERT INTO notes VALUES('writer','x','x',1,1,NULL,1)`)
	s.Require().NoError(err)
	_, err = store.Compact(context.Background())
	s.Error(err)
	s.NoError(writer.Rollback())
	err = store.Write(context.Background(), func(*sql.Tx) error { return nil })
	s.NoError(err)
}

func (s *storeSuite) TestClosedMaintenanceMethods() {
	store := s.open()
	s.NoError(store.Close(context.Background()))
	_, err := store.Snapshot(context.Background())
	s.ErrorIs(err, ErrClosed)
	_, err = store.Preflight(context.Background())
	s.ErrorIs(err, ErrClosed)
	_, err = store.Compact(context.Background())
	s.ErrorIs(err, ErrClosed)
	_, err = store.Incremental(context.Background(), 1)
	s.ErrorIs(err, ErrClosed)
	s.ErrorIs(store.Optimize(context.Background(), false), ErrClosed)
	_, err = store.BeginMaintenance()
	s.ErrorIs(err, ErrClosed)
}

func BenchmarkCompactionThenSave(b *testing.B) {
	var saveTime, compactTime time.Duration
	for b.Loop() {
		root := b.TempDir()
		store, err := Open(context.Background(), Environment{DataHome: filepath.Join(root, "data"), Home: root})
		if err != nil {
			b.Fatal(err)
		}
		store.freeSpace = func(string) (int64, error) { return 1 << 60, nil }
		if err := store.Write(context.Background(), func(tx *sql.Tx) error {
			for i := range 32 {
				if _, insertErr := tx.ExecContext(b.Context(), `INSERT INTO notes VALUES(?,?,?,?,?,NULL,1)`,
					fmt.Sprintf("bench-%02d", i), strings.Repeat("payload", 512), "bench", i, i); insertErr != nil {
					return insertErr
				}
			}
			return nil
		}); err != nil {
			b.Fatal(err)
		}
		started := make(chan struct{})
		saveDone := make(chan error, 1)
		saveElapsed := make(chan time.Duration, 1)
		go func() {
			start := time.Now()
			close(started)
			saveErr := store.Write(context.Background(), func(tx *sql.Tx) error {
				_, err := tx.ExecContext(context.Background(),
					`UPDATE notes SET revision=revision+1 WHERE id='bench-00'`)
				return err
			})
			saveElapsed <- time.Since(start)
			saveDone <- saveErr
		}()
		<-started
		compactStart := time.Now()
		if _, err := store.Compact(context.Background()); err != nil {
			b.Fatal(err)
		}
		compactTime += time.Since(compactStart)
		if err := <-saveDone; err != nil {
			b.Fatal(err)
		}
		saveTime += <-saveElapsed
		if err := store.Close(context.Background()); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportMetric(float64(saveTime.Nanoseconds())/float64(b.N), "save-ns/op")
	b.ReportMetric(float64(compactTime.Nanoseconds())/float64(b.N), "compact-ns/op")
}
