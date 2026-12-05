package usage

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"syscall"

	"runix/internal/datadb"
)

const (
	preferenceOwnerReceipt   = "preferences-owner"
	preferenceImportReceipt  = "state-preferences-v11"
	preferenceRetiredReceipt = "state-preferences-retired"
	preferenceCutoverTable   = `CREATE TABLE preference_cutover(id INTEGER PRIMARY KEY CHECK(id=1), ` +
		`token TEXT NOT NULL, target TEXT NOT NULL) STRICT`
)

var preferenceTables = [...]string{"favorite_preferences", "alias_preferences", "browser_preference"}

func preferenceRetiredTrigger(table, operation string) string {
	return "CREATE TRIGGER runix_preferences_retired_" + table + "_" + operation + " BEFORE " + operation +
		" ON " + table + " BEGIN SELECT RAISE(ABORT, 'Preferences moved to DATA; restart runix'); END"
}

func freezePreferences(ctx context.Context, tx *sql.Tx) error {
	for _, table := range preferenceTables {
		for _, operation := range []string{"insert", "update", "delete"} {
			if _, err := tx.ExecContext(ctx, preferenceRetiredTrigger(table, operation)); err != nil {
				return err
			}
		}
	}
	return nil
}

func validatePreferenceCutover(ctx context.Context, tx *sql.Tx, version int) error {
	var definition string
	if err := tx.QueryRowContext(ctx,
		"SELECT sql FROM sqlite_schema WHERE type='table' AND name='preference_cutover'",
	).Scan(&definition); err != nil {
		return err
	}
	if definition != preferenceCutoverTable {
		return errors.New("STATE preference migration marker has an incompatible schema")
	}
	var count int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM preference_cutover").Scan(&count); err != nil {
		return err
	}
	if count > 1 || version == 12 && count != 1 {
		return errors.New("STATE preference migration marker is invalid")
	}
	if count == 1 {
		token, target, err := sourcePreferenceMarker(ctx, tx)
		if err != nil {
			return err
		}
		if token == "" || !filepath.IsAbs(target) {
			return errors.New("STATE preference migration marker is invalid")
		}
	}
	if version != 12 {
		return nil
	}
	if err := tx.QueryRowContext(ctx,
		"SELECT count(*) FROM sqlite_schema WHERE type='trigger'",
	).Scan(&count); err != nil {
		return err
	}
	if count != 9 {
		return errors.New("STATE preference write protection has unsupported triggers")
	}
	for _, table := range preferenceTables {
		for _, operation := range []string{"insert", "update", "delete"} {
			if err := tx.QueryRowContext(ctx, "SELECT sql FROM sqlite_schema WHERE type='trigger' AND name=?",
				"runix_preferences_retired_"+table+"_"+operation).Scan(&definition); err != nil {
				return err
			}
			if definition != preferenceRetiredTrigger(table, operation) {
				return errors.New("STATE preference write protection is invalid")
			}
		}
	}
	return nil
}

func sourcePreferenceMarker(ctx context.Context, tx *sql.Tx) (string, string, error) {
	var token, target string
	err := tx.QueryRowContext(ctx, "SELECT token,target FROM preference_cutover WHERE id=1").Scan(&token, &target)
	return token, target, err
}

func preferenceReceipt(ctx context.Context, tx *sql.Tx, source string) (string, error) {
	var token string
	err := tx.QueryRowContext(ctx, "SELECT token FROM data_imports WHERE source=?", source).Scan(&token)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err == nil && token == "" {
		return "", errors.New("DATA preference migration receipt is invalid")
	}
	return token, err
}

func recordPreferenceReceipt(ctx context.Context, tx *sql.Tx, source, token string) error {
	_, err := tx.ExecContext(ctx, "INSERT INTO data_imports(source,token) VALUES(?,?)", source, token)
	return err
}

func claimPreferenceOwnership(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO data_imports(source,token) VALUES(?,?)
  ON CONFLICT(source) DO NOTHING`, preferenceOwnerReceipt, "initialized")
	return err
}

// Every migrator acquires DATA before STATE. Source protection commits before
// DATA's authoritative import receipt; retirement is a separate idempotent commit.
func migratePreferences(ctx context.Context, data *datadb.Store, env Environment) (err error) {
	ctx, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	var source *sql.DB
	defer func() {
		if source != nil {
			err = errors.Join(err, source.Close())
		}
	}()
	var imported string
	err = data.Write(ctx, func(target *sql.Tx) error {
		receipt, receiptErr := preferenceReceipt(ctx, target, preferenceImportReceipt)
		if receiptErr != nil {
			return receiptErr
		}
		complete, completeErr := preferenceReceipt(ctx, target, preferenceRetiredReceipt)
		if completeErr != nil {
			return completeErr
		}
		if complete != "" {
			if receipt != complete {
				return errors.New("DATA preference migration receipts do not match")
			}
			return nil // Completed DATA is independent of every STATE failure and path.
		}
		path, pathErr := env.Path()
		if pathErr != nil {
			return pathErr
		}
		info, statErr := os.Lstat(path)
		if errors.Is(statErr, os.ErrNotExist) {
			if receipt != "" {
				return recordPreferenceReceipt(ctx, target, preferenceRetiredReceipt, receipt)
			}
			return claimPreferenceOwnership(ctx, target)
		}
		if statErr != nil {
			return fmt.Errorf("inspect STATE preferences; restore access and restart runix: %w", statErr)
		}
		targetInfo, targetErr := os.Stat(data.FilePath())
		if targetErr != nil {
			return targetErr
		}
		if os.SameFile(info, targetInfo) {
			return errors.New("STATE and DATA refer to the same file; use separate XDG directories")
		}
		source, pathErr = openPreferenceSource(path)
		if pathErr != nil {
			return fmt.Errorf("open STATE preferences; restore access and restart runix: %w", pathErr)
		}
		tx, beginErr := source.BeginTx(ctx, nil)
		if beginErr != nil {
			return beginErr
		}
		defer func() { _ = tx.Rollback() }()
		var version int
		if queryErr := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); queryErr != nil {
			return queryErr
		}
		if validateErr := validateState(ctx, tx, version); validateErr != nil {
			return validateErr
		}
		var integrity string
		if checkErr := tx.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&integrity); checkErr != nil {
			return checkErr
		}
		if integrity != "ok" {
			return fmt.Errorf("STATE integrity check failed: %s", integrity)
		}
		if version == 13 || version == 14 {
			token, _, markerErr := sourcePreferenceMarker(ctx, tx)
			if errors.Is(markerErr, sql.ErrNoRows) && receipt == "" {
				return claimPreferenceOwnership(ctx, target)
			}
			if markerErr != nil {
				return markerErr
			}
			if token != receipt {
				return errors.New("retired STATE does not match DATA; keep both databases and resolve the conflict")
			}
			return recordPreferenceReceipt(ctx, target, preferenceRetiredReceipt, token)
		}
		if version != 11 && version != 12 {
			return fmt.Errorf("unsupported STATE preference source version %d", version)
		}
		var token, recordedTarget string
		if version == 12 {
			var markerErr error
			token, recordedTarget, markerErr = sourcePreferenceMarker(ctx, tx)
			if markerErr != nil {
				return markerErr
			}
			if receipt != "" && token != receipt || receipt == "" && recordedTarget != data.FilePath() {
				return errors.New("STATE preferences belong to a different DATA import; keep both databases")
			}
		} else if receipt != "" {
			return errors.New("STATE does not match the completed DATA import; keep both databases")
		}
		if receipt == "" {
			if conflictErr := checkPreferenceTarget(ctx, target); conflictErr != nil {
				return conflictErr
			}
		}
		if version == 11 {
			token = rand.Text()
			if _, createErr := tx.ExecContext(ctx, preferenceCutoverTable); createErr != nil {
				return createErr
			}
			if _, insertErr := tx.ExecContext(ctx,
				"INSERT INTO preference_cutover VALUES(1,?,?)", token, data.FilePath()); insertErr != nil {
				return insertErr
			}
			if freezeErr := freezePreferences(ctx, tx); freezeErr != nil {
				return freezeErr
			}
			if _, versionErr := tx.ExecContext(ctx, "PRAGMA user_version=12"); versionErr != nil {
				return versionErr
			}
		}
		// Rows become immutable before copying, including for already-open older clients.
		// Unrelated STATE writers may proceed as soon as the protection commits.
		if commitErr := tx.Commit(); commitErr != nil {
			return commitErr
		}
		imported = token
		if receipt != "" {
			return nil
		}
		if copyErr := copyPreferenceRows(ctx, source, target); copyErr != nil {
			return copyErr
		}
		if recordErr := recordPreferenceReceipt(ctx, target, preferenceImportReceipt, token); recordErr != nil {
			return recordErr
		}
		return claimPreferenceOwnership(ctx, target)
	})
	if err != nil {
		return fmt.Errorf("move preferences to DATA; keep both databases and restart runix to retry: %w", err)
	}
	if imported == "" {
		return nil
	}
	if err = retirePreferenceSource(ctx, source, imported); err != nil {
		return fmt.Errorf("preferences were saved in DATA but STATE retirement failed; restart runix to retry: %w", err)
	}
	return data.Write(ctx, func(tx *sql.Tx) error {
		token, readErr := preferenceReceipt(ctx, tx, preferenceRetiredReceipt)
		if readErr != nil {
			return readErr
		}
		if token == imported {
			return nil
		}
		if token != "" {
			return errors.New("DATA preference retirement receipt changed")
		}
		return recordPreferenceReceipt(ctx, tx, preferenceRetiredReceipt, imported)
	})
}

func checkPreferenceTarget(ctx context.Context, tx *sql.Tx) error {
	owner, err := preferenceReceipt(ctx, tx, preferenceOwnerReceipt)
	if err != nil {
		return err
	}
	if owner != "" {
		return errors.New("DATA preferences were initialized independently; " +
			"keep both databases and resolve the conflict")
	}
	for _, table := range preferenceTables {
		var count int
		if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&count); err != nil {
			return err
		}
		if count != 0 {
			return errors.New("DATA preferences already exist; keep both databases and resolve the conflict")
		}
	}
	return nil
}

func openPreferenceSource(path string) (*sql.DB, error) {
	// #nosec G304 G703 -- Explicit XDG source; no creation or final symlink following.
	file, err := os.OpenFile(path, os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0o600)
	if err != nil {
		return nil, err
	}
	info, statErr := file.Stat()
	closeErr := file.Close()
	if statErr != nil || closeErr != nil {
		return nil, errors.Join(statErr, closeErr)
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o222 == 0 {
		return nil, errors.New("STATE source must be a writable regular file")
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		entry, entryErr := os.Lstat(path + suffix)
		if entryErr != nil && !errors.Is(entryErr, os.ErrNotExist) {
			return nil, entryErr
		}
		if entryErr == nil && !entry.Mode().IsRegular() {
			return nil, errors.New("STATE sidecar must be a regular file, not a link")
		}
	}
	u := url.URL{Scheme: "file", Path: path}
	q := url.Values{
		"mode": {"rw"}, "_txlock": {"immediate"},
		"_pragma": {"busy_timeout(1000)", "synchronous(FULL)", "foreign_keys(1)"},
	}
	u.RawQuery = q.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	return db, nil
}

func copyPreferenceRows(ctx context.Context, source *sql.DB, target *sql.Tx) error {
	var values [4]any
	var pointers [4]any
	for i := range values {
		pointers[i] = &values[i]
	}
	for _, domain := range []struct {
		selectRows, insertRow string
		count                 int
	}{
		{
			"SELECT provider_id,item_id,position FROM favorite_preferences",
			"INSERT INTO favorite_preferences(provider_id,item_id,position) VALUES(?,?,?)",
			3,
		},
		{
			"SELECT provider_id,item_id,alias_text,alias_key FROM alias_preferences",
			"INSERT INTO alias_preferences(provider_id,item_id,alias_text,alias_key) VALUES(?,?,?,?)",
			4,
		},
		{
			"SELECT id,desktop_id FROM browser_preference",
			"INSERT INTO browser_preference(id,desktop_id) VALUES(?,?)",
			2,
		},
	} {
		rows, err := source.QueryContext(ctx, domain.selectRows)
		if err != nil {
			return err
		}
		for rows.Next() {
			if err = rows.Scan(pointers[:domain.count]...); err != nil {
				return errors.Join(err, rows.Close())
			}
			if _, err = target.ExecContext(ctx, domain.insertRow, values[:domain.count]...); err != nil {
				return errors.Join(err, rows.Close())
			}
		}
		if err = errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
	}
	return nil
}

func retirePreferenceSource(ctx context.Context, source *sql.DB, token string) error {
	tx, err := source.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var version int
	if err = tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if err = validateState(ctx, tx, version); err != nil {
		return err
	}
	saved, _, err := sourcePreferenceMarker(ctx, tx)
	if err != nil {
		return err
	}
	if saved != token {
		return errors.New("STATE preference migration marker changed")
	}
	if version == 13 || version == 14 {
		return tx.Commit()
	}
	if version != 12 {
		return errors.New("STATE preferences are not frozen")
	}
	for _, table := range preferenceTables {
		if _, err = tx.ExecContext(ctx, "DROP TABLE "+table); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, "PRAGMA user_version=13"); err != nil {
		return err
	}
	return tx.Commit()
}
