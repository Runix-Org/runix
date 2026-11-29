package usage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"runix/internal/frecency"
)

const createUsage = `CREATE TABLE launch_usage (
	provider_id TEXT NOT NULL CHECK(length(provider_id) > 0),
	item_id TEXT NOT NULL CHECK(length(item_id) > 0),
	launch_count INTEGER NOT NULL CHECK(launch_count > 0),
	PRIMARY KEY(provider_id, item_id)
) STRICT`

const createUsageCurrent = `CREATE TABLE launch_usage (
	provider_id TEXT NOT NULL CHECK(length(provider_id) > 0),
	item_id TEXT NOT NULL CHECK(length(item_id) > 0),
	launch_count INTEGER NOT NULL CHECK(launch_count > 0),
	last_success_ms INTEGER,
	PRIMARY KEY(provider_id, item_id)
) STRICT`

const createUsageV9 = `CREATE TABLE launch_usage (
	provider_id TEXT NOT NULL CHECK(length(provider_id) > 0),
	item_id TEXT NOT NULL CHECK(length(item_id) > 0),
	launch_count INTEGER NOT NULL CHECK(launch_count > 0),
	last_success_ms INTEGER,
	frecency_score REAL NOT NULL CHECK(frecency_score >= 0 AND frecency_score <= 1.7976931348623157e308),
	frecency_reference_ms INTEGER NOT NULL,
	PRIMARY KEY(provider_id, item_id)
) STRICT`

const createUsageV11 = `CREATE TABLE launch_usage (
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

// Version 0 may contain an unversioned counter table; later upgrades are transactional.
func initialize(ctx context.Context, db *sql.DB) error {
	return initializeAt(ctx, db, time.Now().UnixMilli())
}

func initializeAt(ctx context.Context, db *sql.DB, nowMS int64) (err error) {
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
	if version < 0 || version > 11 {
		return fmt.Errorf("unsupported history schema version %d; this build supports version 11", version)
	}
	var unexpected, tables int
	err = tx.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_schema
		WHERE name NOT LIKE 'sqlite_%'
		AND (name NOT IN ('launch_usage', 'window_geometry', 'settings_window_geometry', 'browser_preference',
		'notification_meta', 'notification_history', 'notification_owners', 'notification_tombstones',
		'favorite_preferences', 'alias_preferences', 'query_preferences')
		OR type != 'table')`).Scan(&unexpected)
	if err != nil {
		return err
	}
	if unexpected != 0 {
		return errors.New("history database contains unsupported schema objects")
	}
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_schema
 		WHERE name = 'launch_usage' AND type = 'table'`).Scan(&tables); err != nil {
		return err
	}
	if version > 0 && version < 6 {
		if err = validateUsageColumns(ctx, tx, 3, true); err != nil {
			return err
		}
		if _, err = loadLegacy(ctx, tx); err != nil {
			return err
		}
	}
	if version >= 6 && version <= 8 {
		if err = validateUsageColumns(ctx, tx, 4, true); err != nil {
			return err
		}
		if _, err = load(ctx, tx); err != nil {
			return err
		}
	}
	if version >= 9 && version < 11 {
		if err = validateSchema(ctx, tx, true); err != nil {
			return err
		}
		prior, loadErr := loadV9(ctx, tx)
		if loadErr != nil {
			return loadErr
		}
		for _, statistics := range prior {
			if statistics.Count == 0 {
				return errors.New("history contains an invalid launch count")
			}
		}
	}
	if version == 0 {
		if tables != 0 {
			if err = validateLegacySchema(ctx, tx); err != nil {
				return err
			}
			if _, err = loadLegacy(ctx, tx); err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, "ALTER TABLE launch_usage RENAME TO launch_usage_old"); err != nil {
				return err
			}
		}
		if _, err = tx.ExecContext(ctx, createUsage); err != nil {
			return err
		}
		if tables != 0 {
			if _, err = tx.ExecContext(ctx, `INSERT INTO launch_usage SELECT provider_id, item_id, launch_count
 			FROM launch_usage_old; DROP TABLE launch_usage_old`); err != nil {
				return err
			}
		}
		if _, err = tx.ExecContext(ctx, "PRAGMA user_version = 1"); err != nil {
			return err
		}
	}
	if version < 2 {
		if _, err = tx.ExecContext(ctx, createWindowGeometry); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "PRAGMA user_version = 2"); err != nil {
			return err
		}
	}
	if version < 3 {
		if _, err = tx.ExecContext(ctx, createBrowserPreference); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "PRAGMA user_version = 3"); err != nil {
			return err
		}
	}
	if version < 4 {
		if _, err = tx.ExecContext(ctx, createNotificationOwners); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, createNotificationMeta); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, createNotificationHistory); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, createNotificationTombstones); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "PRAGMA user_version = 4"); err != nil {
			return err
		}
	}
	if version < 5 {
		if _, err = tx.ExecContext(ctx, createSettingsWindowGeometry); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "PRAGMA user_version = 5"); err != nil {
			return err
		}
	}
	if version < 6 {
		if _, err = tx.ExecContext(ctx, "ALTER TABLE launch_usage RENAME TO launch_usage_old"); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, createUsageCurrent); err != nil {
			return err
		}
		if _, err = tx.ExecContext(
			ctx,
			`INSERT INTO launch_usage(provider_id,item_id,launch_count,last_success_ms)
			SELECT provider_id,item_id,launch_count,NULL FROM launch_usage_old; DROP TABLE launch_usage_old`,
		); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "PRAGMA user_version = 6"); err != nil {
			return err
		}
	}
	if version < 7 {
		if _, err = tx.ExecContext(ctx, createFavoritePreferences); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "PRAGMA user_version = 7"); err != nil {
			return err
		}
	}
	if version < 8 {
		if _, err = tx.ExecContext(ctx, createAliasPreferences); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "PRAGMA user_version = 8"); err != nil {
			return err
		}
	}
	if version < 9 {
		loaded, loadErr := load(ctx, tx)
		if loadErr != nil {
			return loadErr
		}
		if _, err = tx.ExecContext(ctx, "ALTER TABLE launch_usage RENAME TO launch_usage_old"); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, createUsageV9); err != nil {
			return err
		}
		for id, statistics := range loaded {
			value := frecency.Seed(statistics.Count, statistics.LastSuccess, nowMS)
			if _, err = tx.ExecContext(ctx, `INSERT INTO launch_usage
				(provider_id,item_id,launch_count,last_success_ms,frecency_score,frecency_reference_ms)
				VALUES(?,?,?,?,?,?)`, id.ProviderID, id.ItemID, statistics.Count, statistics.LastSuccess,
				value.Score, value.ReferenceMS); err != nil {
				return err
			}
		}
		if _, err = tx.ExecContext(ctx, "DROP TABLE launch_usage_old; PRAGMA user_version = 9"); err != nil {
			return err
		}
	}
	if version < 10 {
		if _, err = tx.ExecContext(ctx, createQueryPreferences); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "PRAGMA user_version = 10"); err != nil {
			return err
		}
	}
	if version < 11 {
		if _, err = tx.ExecContext(ctx, "ALTER TABLE launch_usage RENAME TO launch_usage_old"); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, createUsageV11); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO launch_usage
			(provider_id,item_id,launch_count,last_success_ms,frecency_score,frecency_reference_ms)
			SELECT provider_id,item_id,launch_count,last_success_ms,frecency_score,frecency_reference_ms
			FROM launch_usage_old; DROP TABLE launch_usage_old; PRAGMA user_version=11`); err != nil {
			return err
		}
	}

	if err = validateFavoriteSchema(ctx, tx); err != nil {
		return err
	}
	if err = validateAliasSchema(ctx, tx); err != nil {
		return err
	}
	if err = validateQuerySchema(ctx, tx); err != nil {
		return err
	}
	if err = validateSchema(ctx, tx, true); err != nil {
		return err
	}
	if _, err = loadV9(ctx, tx); err != nil {
		return err
	}
	if err = validateGeometrySchema(ctx, tx); err != nil {
		return err
	}
	if err = validateGeometryTable(ctx, tx, "settings_window_geometry"); err != nil {
		return err
	}
	if err = validateBrowserSchema(ctx, tx); err != nil {
		return err
	}
	if err = validateNotificationSchema(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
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

func validateLegacySchema(ctx context.Context, tx *sql.Tx) error {
	return validateUsageColumns(ctx, tx, 3, false)
}

func validateSchema(ctx context.Context, tx *sql.Tx, requireStrict bool) error {
	return validateUsageColumns(ctx, tx, 6, requireStrict)
}

func validateUsageColumns(ctx context.Context, tx *sql.Tx, expected int, requireStrict bool) error {
	var columns, matching, strict int
	err := tx.QueryRowContext(ctx, `SELECT count(*), coalesce(sum(
		(name = 'provider_id' AND type = 'TEXT' AND "notnull" = 1 AND pk = 1) OR
		(name = 'item_id' AND type = 'TEXT' AND "notnull" = 1 AND pk = 2) OR
		(name = 'launch_count' AND type = 'INTEGER' AND "notnull" = 1 AND pk = 0) OR
		(name = 'last_success_ms' AND type = 'INTEGER' AND "notnull" = 0 AND pk = 0 AND ? >= 4) OR
		(name = 'frecency_score' AND type = 'REAL' AND "notnull" = 1 AND pk = 0 AND ? = 6) OR
		(name = 'frecency_reference_ms' AND type = 'INTEGER' AND "notnull" = 1 AND pk = 0 AND ? = 6)), 0)
		FROM pragma_table_info('launch_usage')`, expected, expected, expected).Scan(&columns, &matching)
	if err != nil {
		return err
	}
	err = tx.QueryRowContext(ctx, `SELECT coalesce(sum(strict), 0) FROM pragma_table_list
		WHERE schema = 'main' AND name = 'launch_usage'`).Scan(&strict)
	if err != nil {
		return err
	}
	if columns != expected || matching != expected || (requireStrict && strict != 1) {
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
