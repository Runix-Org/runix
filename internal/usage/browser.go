package usage

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

func validBrowserID(id string) bool {
	return id != "" && strings.TrimSpace(id) == id && utf8.ValidString(id) &&
		!strings.ContainsFunc(id, func(r rune) bool {
			return unicode.IsControl(r) || r == '\u2028' || r == '\u2029'
		})
}

func validateBrowserValues(ctx context.Context, tx *sql.Tx) error {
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
			return errors.New("DATA database contains an invalid browser preference")
		}
	}
	return rows.Err()
}
