package datadb

import (
	"context"
	"database/sql"
	"errors"
)

// LoadAppearancePreference returns the saved appearance preference JSON, if present.
func (s *Store) LoadAppearancePreference(ctx context.Context) (string, bool, error) {
	var value string
	found := false
	err := s.Read(ctx, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, "SELECT value FROM appearance_preference WHERE id=1").Scan(&value)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		found = true
		return nil
	})
	return value, found, err
}

// SaveAppearancePreference commits one complete preferences document in DATA.
func (s *Store) SaveAppearancePreference(ctx context.Context, value string) error {
	return s.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO appearance_preference(id,value) VALUES(1,?)
			ON CONFLICT(id) DO UPDATE SET value=excluded.value`, value)
		return err
	})
}
