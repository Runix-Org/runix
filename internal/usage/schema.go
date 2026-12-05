package usage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

import "runix/internal/preferences"

const createUsageTable = `CREATE TABLE launch_usage (
	provider_id TEXT NOT NULL CHECK(length(provider_id) > 0),
	item_id TEXT NOT NULL CHECK(length(item_id) > 0),
	launch_count INTEGER NOT NULL CHECK(launch_count >= 0),
	last_success_ms INTEGER,
	frecency_score REAL NOT NULL CHECK(frecency_score >= 0 AND frecency_score <= 1.7976931348623157e308),
	frecency_reference_ms INTEGER NOT NULL,
	PRIMARY KEY(provider_id, item_id)
) STRICT`

const createWindowGeometry = `CREATE TABLE window_geometry (
 	id INTEGER PRIMARY KEY CHECK(id = 1),
 	x INTEGER NOT NULL,
 	y INTEGER NOT NULL,
 	width INTEGER NOT NULL CHECK(width > 0),
 	height INTEGER NOT NULL CHECK(height > 0),
 	positioned INTEGER NOT NULL CHECK(positioned IN (0, 1))
 ) STRICT`

const createSettingsWindowGeometry = `CREATE TABLE settings_window_geometry (
 	id INTEGER PRIMARY KEY CHECK(id = 1),
 	x INTEGER NOT NULL,
 	y INTEGER NOT NULL,
 	width INTEGER NOT NULL CHECK(width > 0),
 	height INTEGER NOT NULL CHECK(height > 0),
 	positioned INTEGER NOT NULL CHECK(positioned IN (0, 1))
 ) STRICT`

const createAppearanceSnapshots = `CREATE TABLE appearance_snapshots (
	appearance TEXT PRIMARY KEY CHECK(appearance IN ('light','dark')),
	theme_id TEXT NOT NULL CHECK(length(theme_id) > 0),
	original_json TEXT NOT NULL
) STRICT`

// initialize creates or validates the current STATE15 schema.
func initialize(ctx context.Context, db *sql.DB) (err error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			rollbackErr := tx.Rollback()
			if !errors.Is(rollbackErr, sql.ErrTxDone) {
				err = errors.Join(err, rollbackErr)
			}
		}
	}()
	var version int
	if err = tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version != 0 && version != 15 {
		return fmt.Errorf("unsupported history schema version %d; expected 15", version)
	}
	if version == 0 {
		var objects int
		if err = tx.QueryRowContext(ctx,
			"SELECT count(*) FROM sqlite_schema WHERE name NOT LIKE 'sqlite_%'",
		).Scan(&objects); err != nil {
			return err
		}
		if objects != 0 {
			return errors.New("unversioned history schema is not supported")
		}
		for _, definition := range []string{
			createUsageTable, createWindowGeometry, createSettingsWindowGeometry,
			createNotificationOwners, createNotificationMeta, createNotificationHistory,
			createNotificationTombstones, createQueryPreferences, createAppearanceSnapshots,
			preferences.SettingsTable,
		} {
			if _, err = tx.ExecContext(ctx, definition); err != nil {
				return err
			}
		}
		if _, err = tx.ExecContext(ctx, "PRAGMA user_version=15"); err != nil {
			return err
		}
	}
	if err = validateState(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}

// validateState validates an existing STATE15 transaction without changing its schema.
func validateState(ctx context.Context, tx *sql.Tx) error {
	var unexpected int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_schema WHERE name NOT LIKE 'sqlite_%'
		AND type IN ('view','trigger')`).Scan(&unexpected); err != nil {
		return err
	}
	if unexpected != 0 {
		return errors.New("history database contains unsupported schema objects")
	}
	for _, table := range []struct{ name, definition string }{
		{"settings", preferences.SettingsTable}, {"appearance_snapshots", createAppearanceSnapshots},
	} {
		var definition string
		if err := tx.QueryRowContext(ctx,
			"SELECT sql FROM sqlite_schema WHERE type='table' AND name=?", table.name).Scan(&definition); err != nil {
			return err
		}
		if definition != table.definition {
			return fmt.Errorf("history database has an incompatible %s table", table.name)
		}
	}
	if err := validateQuerySchema(ctx, tx); err != nil {
		return err
	}
	if err := validateSchema(ctx, tx); err != nil {
		return err
	}
	if _, err := loadStatistics(ctx, tx); err != nil {
		return err
	}
	if err := validateGeometrySchema(ctx, tx); err != nil {
		return err
	}
	if err := validateGeometryTable(ctx, tx, "settings_window_geometry"); err != nil {
		return err
	}
	return validateNotificationSchema(ctx, tx)
}

const createNotificationOwners = `CREATE TABLE notification_owners (
	owner TEXT PRIMARY KEY,
	active INTEGER NOT NULL CHECK(active IN (0, 1))
) STRICT`

const createNotificationTombstones = `CREATE TABLE notification_tombstones (
	id INTEGER PRIMARY KEY CHECK(id > 0),
	owner TEXT NOT NULL
) STRICT`

const createNotificationMeta = `CREATE TABLE notification_meta (
	name TEXT PRIMARY KEY CHECK(name = 'next_id'),
	value INTEGER NOT NULL CHECK(value >= 0)
) STRICT`

const createNotificationHistory = `CREATE TABLE notification_history (
	id INTEGER PRIMARY KEY CHECK(id > 0),
	owner TEXT NOT NULL,
	completed INTEGER NOT NULL CHECK(completed IN (0, 1)),
	completed_at INTEGER NOT NULL,
	entry TEXT NOT NULL
) STRICT`

func validateNotificationSchema(ctx context.Context, tx *sql.Tx) error {
	for _, table := range []struct{ name, definition string }{
		{"notification_meta", createNotificationMeta},
		{"notification_history", createNotificationHistory},
		{"notification_owners", createNotificationOwners},
		{"notification_tombstones", createNotificationTombstones},
	} {
		var definition string
		if err := tx.QueryRowContext(ctx,
			"SELECT sql FROM sqlite_schema WHERE type='table' AND name=?", table.name,
		).Scan(&definition); err != nil {
			return err
		}
		if definition != table.definition {
			return fmt.Errorf("history database has an incompatible %s table", table.name)
		}
	}
	var invalid int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM notification_meta
		WHERE value % 4294967296 != 0`).Scan(&invalid); err != nil {
		return err
	}
	if invalid != 0 {
		return errors.New("history database has an invalid notification namespace")
	}
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM (
		SELECT id FROM notification_history UNION ALL SELECT id FROM notification_tombstones)
		WHERE id >= coalesce((SELECT value FROM notification_meta WHERE name='next_id'),0)`,
	).Scan(&invalid); err != nil {
		return err
	}
	if invalid != 0 {
		return errors.New("history database has unreserved notification IDs")
	}
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM notification_history h
		LEFT JOIN notification_owners o ON h.owner=o.owner WHERE o.owner IS NULL`).Scan(&invalid); err != nil {
		return err
	}
	if invalid != 0 {
		return errors.New("history database has unknown notification owners")
	}
	_, err := loadNotifications(ctx, tx)
	return err
}

func validateSchema(ctx context.Context, tx *sql.Tx) error {
	var columns, matching, strict int
	err := tx.QueryRowContext(ctx, `SELECT count(*), coalesce(sum(
		(name = 'provider_id' AND type = 'TEXT' AND "notnull" = 1 AND pk = 1) OR
		(name = 'item_id' AND type = 'TEXT' AND "notnull" = 1 AND pk = 2) OR
		(name = 'launch_count' AND type = 'INTEGER' AND "notnull" = 1 AND pk = 0) OR
		(name = 'last_success_ms' AND type = 'INTEGER' AND "notnull" = 0 AND pk = 0) OR
		(name = 'frecency_score' AND type = 'REAL' AND "notnull" = 1 AND pk = 0) OR
		(name = 'frecency_reference_ms' AND type = 'INTEGER' AND "notnull" = 1 AND pk = 0)), 0)
		FROM pragma_table_info('launch_usage')`).Scan(&columns, &matching)
	if err != nil {
		return err
	}
	err = tx.QueryRowContext(ctx, `SELECT coalesce(sum(strict), 0) FROM pragma_table_list
		WHERE schema = 'main' AND name = 'launch_usage'`).Scan(&strict)
	if err != nil {
		return err
	}
	if columns != 6 || matching != 6 || strict != 1 {
		return errors.New("history database has an incompatible launch_usage table")
	}
	return nil
}

func validateGeometrySchema(ctx context.Context, tx *sql.Tx) error {
	return validateGeometryTable(ctx, tx, "window_geometry")
}

func validateGeometryTable(ctx context.Context, tx *sql.Tx, table string) error {
	if table != "window_geometry" && table != "settings_window_geometry" {
		return errors.New("history database has an unsupported geometry table")
	}
	var columns, matching, strict int
	query := `SELECT count(*), coalesce(sum(
 		(name = 'id' AND type = 'INTEGER' AND pk = 1) OR
 		(name = 'x' AND type = 'INTEGER' AND "notnull" = 1 AND pk = 0) OR
 		(name = 'y' AND type = 'INTEGER' AND "notnull" = 1 AND pk = 0) OR
 		(name = 'width' AND type = 'INTEGER' AND "notnull" = 1 AND pk = 0) OR
 		(name = 'height' AND type = 'INTEGER' AND "notnull" = 1 AND pk = 0) OR
 		(name = 'positioned' AND type = 'INTEGER' AND "notnull" = 1 AND pk = 0)), 0)
 		FROM pragma_table_info(?)`
	if err := tx.QueryRowContext(ctx, query, table).Scan(&columns, &matching); err != nil {
		return err
	}
	if err := tx.QueryRowContext(ctx, `SELECT coalesce(sum(strict), 0) FROM pragma_table_list
 		WHERE schema = 'main' AND name = ?`, table).Scan(&strict); err != nil {
		return err
	}
	if columns != 6 || matching != 6 || strict != 1 {
		return fmt.Errorf("history database has an incompatible %s table", table)
	}
	if err := tx.QueryRowContext(ctx,
		`SELECT count(*) FROM `+table+` WHERE id<>1 OR width<=0 OR height<=0 OR positioned NOT IN (0,1)`,
	).Scan(&columns); err != nil {
		return err
	}
	if columns != 0 {
		return fmt.Errorf("history database contains invalid %s data", table)
	}
	return nil
}
