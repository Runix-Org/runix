package usage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

const createBrowserPreference = `CREATE TABLE browser_preference (
	id INTEGER PRIMARY KEY CHECK(id = 1),
	desktop_id TEXT NOT NULL CHECK(length(desktop_id) > 0)
) STRICT`

func validBrowserID(id string) bool {
	return id != "" && strings.TrimSpace(id) == id && utf8.ValidString(id) &&
		!strings.ContainsFunc(id, func(r rune) bool {
			return unicode.IsControl(r) || r == '\u2028' || r == '\u2029'
		})
}

func validateBrowserSchema(ctx context.Context, tx *sql.Tx) error {
	var definition string
	if err := tx.QueryRowContext(ctx,
		"SELECT sql FROM sqlite_schema WHERE name='browser_preference' AND type='table'",
	).Scan(&definition); err != nil {
		return err
	}
	if definition != createBrowserPreference {
		return errors.New("state database has an incompatible browser_preference table")
	}
	rows, err := tx.QueryContext(ctx, "SELECT id,desktop_id FROM browser_preference")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var key int
		var id string
		if err = rows.Scan(&key, &id); err != nil {
			return err
		}
		if key != 1 || !validBrowserID(id) {
			return errors.New("state database contains an invalid browser preference")
		}
	}
	return rows.Err()
}

// LoadDefaultBrowser returns an empty ID when runix should use the system browser.
func (s *Store) LoadDefaultBrowser(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	if err := s.acquire(ctx); err != nil {
		return "", err
	}
	defer func() { <-s.gate }()
	if s.closed {
		return "", ErrClosed
	}
	var id string
	err := s.db.QueryRowContext(ctx, "SELECT desktop_id FROM browser_preference WHERE id=1").Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("load default browser: %w", err)
	}
	if !validBrowserID(id) {
		return "", errors.New("saved default browser ID is invalid")
	}
	return id, nil
}

// SaveDefaultBrowser commits the desktop ID; an empty ID removes only this preference.
// Availability is a browser-catalog concern, so missing installed browsers remain saved.
func (s *Store) SaveDefaultBrowser(ctx context.Context, id string) error {
	if id != "" && !validBrowserID(id) {
		return errors.New("default browser needs a valid desktop ID")
	}
	ctx, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	if err := s.acquire(ctx); err != nil {
		return err
	}
	defer func() { <-s.gate }()
	if s.closed {
		return ErrClosed
	}
	var err error
	if id == "" {
		_, err = s.db.ExecContext(ctx, "DELETE FROM browser_preference WHERE id=1")
	} else {
		_, err = s.db.ExecContext(ctx, `INSERT INTO browser_preference(id,desktop_id) VALUES(1,?)
			ON CONFLICT(id) DO UPDATE SET desktop_id=excluded.desktop_id`, id)
	}
	if err != nil {
		return fmt.Errorf("save default browser: %w", err)
	}
	return nil
}
