package datadb

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

const cutoverTable = `CREATE TABLE runix_cutover(token TEXT NOT NULL, target TEXT NOT NULL) STRICT`

func retiredTrigger(operation string) string {
	return "CREATE TRIGGER runix_retired_" + operation + " BEFORE " + operation +
		" ON shortcuts BEGIN SELECT RAISE(ABORT, 'Shortcuts moved to db.sqlite; restart runix'); END"
}

// Freeze the legacy database under SQLite's write lock before copying logical rows.
// A crash can leave a frozen source and an empty target: its durable token resumes
// that state. A target receipt prevents replay over newer target edits. Old open
// clients cannot write after the freeze; no live main file is copied or renamed.
// The frozen source remains on disk; WAL/SHM are exclusively managed by SQLite.
func importShortcuts(ctx context.Context, db *sql.DB, target string) error {
	source := filepath.Join(filepath.Dir(target), "shortcuts.sqlite")
	info, err := os.Lstat(source)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("old shortcuts database must be a regular file, not a link")
	}
	targetInfo, err := os.Stat(target)
	if err != nil {
		return err
	}
	if os.SameFile(info, targetInfo) {
		return errors.New("old and new database paths refer to the same file")
	}
	legacy, err := openFile(source, false)
	if err != nil {
		return err
	}
	defer func() { _ = legacy.Close() }()

	// Hold target admission while deciding conflicts and freezing the source.
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var receipt string
	err = tx.QueryRowContext(ctx, "SELECT token FROM data_imports WHERE source='shortcuts'").Scan(&receipt)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if receipt == "" {
		var count int
		if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM shortcuts").Scan(&count); err != nil {
			return err
		}
		if count != 0 {
			return errors.New("both shortcut databases contain data; keep both files and resolve the conflict")
		}
	}
	token, err := freezeLegacy(ctx, legacy, target, receipt)
	if err != nil {
		return err
	}
	if receipt != "" {
		return tx.Commit()
	}

	rows, err := legacy.QueryContext(ctx,
		"SELECT id,revision,name,name_key,url,description,browser_id,private FROM shortcuts")
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id, name, key, address, description, browser string
		var revision int64
		var private int
		if err = rows.Scan(&id, &revision, &name, &key, &address, &description, &browser, &private); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO shortcuts VALUES(?,?,?,?,?,?,?,?)",
			id, revision, name, key, address, description, browser, private); err != nil {
			return err
		}
	}
	if err = errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO data_imports VALUES('shortcuts',?)", token); err != nil {
		return err
	}
	return tx.Commit()
}

func freezeLegacy(ctx context.Context, db *sql.DB, target, receipt string) (string, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }()
	var version int
	if err = tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return "", err
	}
	var token string
	switch version {
	case 1:
		if receipt != "" {
			return "", errors.New("old shortcuts source does not match the completed import")
		}
		if err = validateLegacy(ctx, tx); err != nil {
			return "", err
		}
		if err = checkIntegrity(ctx, tx); err != nil {
			return "", err
		}
		token = rand.Text()
		if _, err = tx.ExecContext(ctx, cutoverTable); err != nil {
			return "", err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO runix_cutover VALUES(?,?)", token, target); err != nil {
			return "", err
		}
		for _, operation := range []string{"insert", "update", "delete"} {
			if _, err = tx.ExecContext(ctx, retiredTrigger(operation)); err != nil {
				return "", err
			}
		}
		if _, err = tx.ExecContext(ctx, "PRAGMA user_version=2"); err != nil {
			return "", err
		}
	case 2:
		if err = validateTable(ctx, tx, "shortcuts", ShortcutsTable); err != nil {
			return "", err
		}
		if err = validateTable(ctx, tx, "runix_cutover", cutoverTable); err != nil {
			return "", err
		}
		var count int
		if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM runix_cutover").Scan(&count); err != nil {
			return "", err
		}
		if count != 1 {
			return "", errors.New("old shortcuts import marker is invalid")
		}
		var recordedTarget string
		if err = tx.QueryRowContext(ctx, "SELECT token,target FROM runix_cutover").
			Scan(&token, &recordedTarget); err != nil {
			return "", err
		}
		if token == "" || receipt == "" && recordedTarget != target || receipt != "" && token != receipt {
			return "", errors.New("old shortcuts source belongs to a different import; keep both files")
		}
		for _, operation := range []string{"insert", "update", "delete"} {
			var definition string
			if err = tx.QueryRowContext(ctx, "SELECT sql FROM sqlite_schema WHERE type='trigger' AND name=?",
				"runix_retired_"+operation).Scan(&definition); err != nil {
				return "", err
			}
			if definition != retiredTrigger(operation) {
				return "", errors.New("old shortcuts write protection is invalid")
			}
		}
	default:
		return "", fmt.Errorf("unsupported old shortcuts schema version %d", version)
	}
	if err = tx.Commit(); err != nil {
		return "", err
	}
	return token, nil
}

func checkIntegrity(ctx context.Context, tx *sql.Tx) error {
	var result string
	if err := tx.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&result); err != nil {
		return err
	}
	if result != "ok" {
		return errors.New("database integrity check failed; keep the original file")
	}
	rows, err := tx.QueryContext(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	if rows.Next() {
		return errors.New("database has invalid foreign keys; keep the original file")
	}
	return rows.Err()
}
