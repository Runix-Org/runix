package datadb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// ShortcutsTable is the supported original domain schema, unchanged by the DATA cutover.
const ShortcutsTable = `CREATE TABLE shortcuts (
 id TEXT PRIMARY KEY NOT NULL,
 revision INTEGER NOT NULL CHECK(revision > 0),
 name TEXT NOT NULL,
 name_key TEXT NOT NULL UNIQUE,
 url TEXT NOT NULL,
 description TEXT NOT NULL,
 browser_id TEXT NOT NULL,
 private INTEGER NOT NULL CHECK(private IN (0,1))
) STRICT`

const NotesTable = `CREATE TABLE notes (
 id TEXT PRIMARY KEY NOT NULL,
 content TEXT NOT NULL,
 title TEXT NOT NULL,
 created_ms INTEGER NOT NULL,
 updated_ms INTEGER NOT NULL,
 deleted_ms INTEGER,
 revision INTEGER NOT NULL CHECK(revision>0)
) STRICT`

const (
	notesActiveUpdatedIndex = `CREATE INDEX notes_active_updated ON notes(updated_ms DESC, id) ` +
		`WHERE deleted_ms IS NULL`
	notesDeletedUpdatedIndex = `CREATE INDEX notes_deleted_updated ON notes(deleted_ms DESC, id) ` +
		`WHERE deleted_ms IS NOT NULL`
)

const importsTable = `CREATE TABLE data_imports(source TEXT PRIMARY KEY NOT NULL, token TEXT NOT NULL) STRICT`

const FavoritePreferencesTable = `CREATE TABLE favorite_preferences (
	provider_id TEXT NOT NULL CHECK(length(provider_id) > 0),
	item_id TEXT NOT NULL CHECK(length(item_id) > 0),
	position INTEGER NOT NULL UNIQUE CHECK(position >= 0),
	PRIMARY KEY(provider_id, item_id)
) STRICT`

const AliasPreferencesTable = `CREATE TABLE alias_preferences (
	provider_id TEXT NOT NULL CHECK(length(provider_id) > 0),
	item_id TEXT NOT NULL CHECK(length(item_id) > 0),
	alias_text TEXT NOT NULL,
	alias_key TEXT NOT NULL UNIQUE,
	PRIMARY KEY(provider_id, item_id)
) STRICT`

const BrowserPreferenceTable = `CREATE TABLE browser_preference (
	id INTEGER PRIMARY KEY CHECK(id = 1),
	desktop_id TEXT NOT NULL CHECK(length(desktop_id) > 0)
) STRICT`

const AppearancePreferenceTable = `CREATE TABLE appearance_preference (
	id INTEGER PRIMARY KEY CHECK(id = 1),
	value TEXT NOT NULL
) STRICT`

const TrayColorPreferenceTable = `CREATE TABLE tray_color_preference (
	id INTEGER PRIMARY KEY CHECK(id = 1),
	mode TEXT NOT NULL CHECK(length(mode) > 0)
) STRICT`

func initialize(ctx context.Context, db *sql.DB, path string) error {
	var version, objects int
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version == 0 {
		if err := db.QueryRowContext(ctx,
			"SELECT count(*) FROM sqlite_schema WHERE name NOT LIKE 'sqlite_%'").Scan(&objects); err != nil {
			return err
		}
		if objects != 0 {
			return errors.New("unversioned data storage is not supported")
		}
		mode, modeErr := initialVacuum(ctx, path)
		if modeErr != nil {
			return modeErr
		}
		if _, err := db.ExecContext(ctx, fmt.Sprintf("PRAGMA auto_vacuum=%d", mode)); err != nil {
			return err
		}
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err = tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	switch version {
	case 0:
		if err = tx.QueryRowContext(ctx,
			"SELECT count(*) FROM sqlite_schema WHERE name NOT LIKE 'sqlite_%'").Scan(&objects); err != nil {
			return err
		}
		if objects != 0 {
			return errors.New("unversioned data storage is not supported")
		}
		if _, err = tx.ExecContext(ctx, ShortcutsTable+"; PRAGMA user_version=1"); err != nil {
			return err
		}
		fallthrough
	case 1:
		if err = validateLegacy(ctx, tx); err != nil {
			return err
		}
		for _, definition := range []string{
			importsTable, FavoritePreferencesTable, AliasPreferencesTable,
			BrowserPreferenceTable, TrayColorPreferenceTable,
		} {
			if _, err = tx.ExecContext(ctx, definition); err != nil {
				return err
			}
		}
		if _, err = tx.ExecContext(ctx, "PRAGMA user_version=4"); err != nil {
			return err
		}
	case 2:
		for _, definition := range []string{
			FavoritePreferencesTable, AliasPreferencesTable, BrowserPreferenceTable, TrayColorPreferenceTable,
		} {
			if _, err = tx.ExecContext(ctx, definition); err != nil {
				return err
			}
		}
		if _, err = tx.ExecContext(ctx, "PRAGMA user_version=4"); err != nil {
			return err
		}
	case 3:
		if _, err = tx.ExecContext(ctx, TrayColorPreferenceTable+"; PRAGMA user_version=4"); err != nil {
			return err
		}
	case 4:
		break
	case 5:
		if _, err = tx.ExecContext(ctx, AppearancePreferenceTable+"; PRAGMA user_version=6"); err != nil {
			return err
		}
	case 6:
	default:
		return fmt.Errorf("unsupported data schema version %d", version)
	}
	if err = tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version == 4 {
		if _, err = tx.ExecContext(ctx,
			NotesTable+"; "+notesActiveUpdatedIndex+"; "+notesDeletedUpdatedIndex); err != nil {
			return err
		}
		if err = createNotesSearch(ctx, tx); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "PRAGMA user_version=5"); err != nil {
			return err
		}
		version = 5
	}
	if version == 5 {
		if _, err = tx.ExecContext(ctx, AppearancePreferenceTable+"; PRAGMA user_version=6"); err != nil {
			return err
		}
		version = 6
	}
	// Validate owned objects, not a shortcuts-only object allowlist. Future migrations
	// can add their tables, indexes and FTS shadow objects without rejecting them here.
	if err = validateTable(ctx, tx, "shortcuts", ShortcutsTable); err != nil {
		return err
	}
	if err = validateTable(ctx, tx, "data_imports", importsTable); err != nil {
		return err
	}
	if err = validateTable(ctx, tx, "favorite_preferences", FavoritePreferencesTable); err != nil {
		return err
	}
	if err = validateTable(ctx, tx, "alias_preferences", AliasPreferencesTable); err != nil {
		return err
	}
	if err = validateTable(ctx, tx, "browser_preference", BrowserPreferenceTable); err != nil {
		return err
	}
	if err = validateTable(ctx, tx, "tray_color_preference", TrayColorPreferenceTable); err != nil {
		return err
	}
	if err = validateTable(ctx, tx, "appearance_preference", AppearancePreferenceTable); err != nil {
		return err
	}
	if err = validateTable(ctx, tx, "notes", NotesTable); err != nil {
		return err
	}
	if err = validateNotesSearch(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}

func validateTable(ctx context.Context, tx *sql.Tx, name, expected string) error {
	var definition string
	if err := tx.QueryRowContext(ctx,
		"SELECT sql FROM sqlite_schema WHERE type='table' AND name=?", name).Scan(&definition); err != nil {
		return err
	}
	if definition != expected {
		return fmt.Errorf("data storage has an incompatible %s table", name)
	}
	return nil
}

func validateLegacy(ctx context.Context, tx *sql.Tx) error {
	var objects int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_schema WHERE name NOT LIKE 'sqlite_%'
		AND (name != 'shortcuts' OR type != 'table')`).Scan(&objects); err != nil {
		return err
	}
	if objects != 0 {
		return errors.New("old shortcuts database contains unsupported schema objects")
	}
	return validateTable(ctx, tx, "shortcuts", ShortcutsTable)
}

func initialVacuum(ctx context.Context, target string) (int, error) {
	source := filepath.Join(filepath.Dir(target), "shortcuts.sqlite")
	if _, err := os.Lstat(source); errors.Is(err, os.ErrNotExist) {
		return 2, nil
	} else if err != nil {
		return 0, err
	}
	db, err := openFile(source, false)
	if err != nil {
		return 0, err
	}
	defer func() { _ = db.Close() }()
	var mode int
	err = db.QueryRowContext(ctx, "PRAGMA auto_vacuum").Scan(&mode)
	return mode, err
}
