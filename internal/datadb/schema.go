package datadb

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

import "runix/internal/preferences"

// ShortcutsTable defines the shortcut domain schema in the shared DATA database.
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

const MediaObjectsTable = `CREATE TABLE media_objects (
 id TEXT PRIMARY KEY NOT NULL,
 sha256 BLOB NOT NULL UNIQUE CHECK(length(sha256)=32),
 format TEXT NOT NULL CHECK(length(format)>0),
 width INTEGER NOT NULL CHECK(width>0),
 height INTEGER NOT NULL CHECK(height>0),
 size_bytes INTEGER NOT NULL CHECK(size_bytes BETWEEN 0 AND 10485760),
 created_ms INTEGER NOT NULL
) STRICT`

const MediaBlobsTable = `CREATE TABLE media_blobs (
 media_id TEXT PRIMARY KEY NOT NULL REFERENCES media_objects(id) ON DELETE CASCADE,
 payload BLOB NOT NULL CHECK(length(payload)<=10485760)
) STRICT`

const NoteAttachmentsTable = `CREATE TABLE note_attachments (
 id TEXT PRIMARY KEY NOT NULL,
 note_id TEXT NOT NULL REFERENCES notes(id) ON DELETE CASCADE,
 media_id TEXT NOT NULL REFERENCES media_objects(id) ON DELETE RESTRICT,
 filename TEXT,
 created_ms INTEGER NOT NULL,
 detached_ms INTEGER,
 CHECK(filename IS NULL OR length(filename)>0)
) STRICT`

const mediaAttachmentIndexes = `CREATE INDEX note_attachments_owner_media ON note_attachments(note_id,media_id);
CREATE INDEX note_attachments_media_owner ON note_attachments(media_id,note_id);
CREATE INDEX note_attachments_detached ON note_attachments(detached_ms) WHERE detached_ms IS NOT NULL;`

func validateMediaSchema(ctx context.Context, tx *sql.Tx) error {
	for _, item := range []struct{ name, definition string }{
		{"media_objects", MediaObjectsTable},
		{"media_blobs", MediaBlobsTable},
		{"note_attachments", NoteAttachmentsTable},
	} {
		if err := validateTable(ctx, tx, item.name, item.definition); err != nil {
			return err
		}
	}
	return nil
}

const (
	notesActiveUpdatedIndex = `CREATE INDEX notes_active_updated ON notes(updated_ms DESC, id) ` +
		`WHERE deleted_ms IS NULL`
	notesDeletedUpdatedIndex = `CREATE INDEX notes_deleted_updated ON notes(deleted_ms DESC, id) ` +
		`WHERE deleted_ms IS NOT NULL`
)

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

func initialize(ctx context.Context, db *sql.DB) error {
	var version int
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version != 0 && version != 9 && version != 10 {
		return fmt.Errorf("unsupported data schema version %d", version)
	}
	if version == 0 {
		var objects int
		if err := db.QueryRowContext(ctx,
			"SELECT count(*) FROM sqlite_schema WHERE name NOT LIKE 'sqlite_%'").Scan(&objects); err != nil {
			return err
		}
		if objects != 0 {
			return errors.New("unversioned data storage is not supported")
		}
		if _, err := db.ExecContext(ctx, "PRAGMA auto_vacuum=INCREMENTAL"); err != nil {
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
	if version != 0 && version != 9 && version != 10 {
		return fmt.Errorf("unsupported data schema version %d", version)
	}
	switch version {
	case 0:
		var objects int
		if err = tx.QueryRowContext(ctx,
			"SELECT count(*) FROM sqlite_schema WHERE name NOT LIKE 'sqlite_%'").Scan(&objects); err != nil {
			return err
		}
		if objects != 0 {
			return errors.New("unversioned data storage is not supported")
		}
		for _, definition := range []string{
			ShortcutsTable, FavoritePreferencesTable, AliasPreferencesTable, BrowserPreferenceTable,
			TrayColorPreferenceTable, NotesTable, notesActiveUpdatedIndex, notesDeletedUpdatedIndex,
			AppearancePreferenceTable, MediaObjectsTable, MediaBlobsTable, NoteAttachmentsTable,
			preferences.SettingsTable,
		} {
			if _, err = tx.ExecContext(ctx, definition); err != nil {
				return err
			}
		}
		if _, err = tx.ExecContext(ctx, mediaAttachmentIndexes); err != nil {
			return err
		}
		if err = createNotesSearch(ctx, tx); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "PRAGMA user_version=10"); err != nil {
			return err
		}
	case 9:
		if err = migrateHotkeyAssignments(ctx, tx); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "PRAGMA user_version=10"); err != nil {
			return err
		}
	}
	if err = validateTable(ctx, tx, "settings", preferences.SettingsTable); err != nil {
		return err
	}
	if err = ValidatePreferenceTables(ctx, tx); err != nil {
		return err
	}
	for _, table := range []struct{ name, definition string }{
		{"shortcuts", ShortcutsTable},
		{"tray_color_preference", TrayColorPreferenceTable},
		{"appearance_preference", AppearancePreferenceTable},
		{"notes", NotesTable},
	} {
		if err = validateTable(ctx, tx, table.name, table.definition); err != nil {
			return err
		}
	}
	if err = validateNotesSearch(ctx, tx); err != nil {
		return err
	}
	if err = validateMediaSchema(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}

func migrateHotkeyAssignments(ctx context.Context, tx *sql.Tx) error {
	var value string
	err := tx.QueryRowContext(ctx,
		"SELECT value FROM settings WHERE key='hotkey_assignments'").Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var assignments []map[string]json.RawMessage
	if err = json.Unmarshal([]byte(value), &assignments); err != nil || len(assignments) == 0 {
		return nil
	}
	for _, assignment := range assignments {
		if assignment == nil {
			return nil
		}
	}
	changed := false
	for _, assignment := range assignments {
		if _, ok := assignment["retry_reason"]; ok {
			delete(assignment, "retry_reason")
			changed = true
		}
	}
	if !changed {
		return nil
	}
	updated, err := json.Marshal(assignments)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "UPDATE settings SET value=? WHERE key='hotkey_assignments'", string(updated))
	return err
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

// ValidatePreferenceTables checks the DATA-owned preference table definitions in tx.
// It is shared by database initialization and preference borrowers.
func ValidatePreferenceTables(ctx context.Context, tx *sql.Tx) error {
	for _, table := range []struct{ name, definition string }{
		{"favorite_preferences", FavoritePreferencesTable},
		{"alias_preferences", AliasPreferencesTable},
		{"browser_preference", BrowserPreferenceTable},
	} {
		if err := validateTable(ctx, tx, table.name, table.definition); err != nil {
			return err
		}
	}
	return nil
}
