package preferences

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

// Values keeps persistence separate from domain validation and publication.
type Values interface {
	Read() (map[string]json.RawMessage, error)
	Update(func(map[string]json.RawMessage) error) error
}

// SettingsTable is shared by the independent DATA and STATE schema owners.
const SettingsTable = `CREATE TABLE settings (
 key TEXT PRIMARY KEY NOT NULL CHECK(length(key)>0),
 value TEXT NOT NULL CHECK(json_valid(value))
) STRICT`

// Transactions borrows the owner's bounded admission and physical connection.
type Transactions interface {
	Read(context.Context, func(*sql.Tx) error) error
	Write(context.Context, func(*sql.Tx) error) error
}

// Database stores JSON values without interpreting domain settings.
type Database struct{ owner Transactions }

func NewDatabase(owner Transactions) *Database { return &Database{owner: owner} }

func readValues(ctx context.Context, tx *sql.Tx) (map[string]json.RawMessage, error) {
	rows, err := tx.QueryContext(ctx, "SELECT key,value FROM settings")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := make(map[string]json.RawMessage)
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			return nil, err
		}
		values[key] = json.RawMessage(value)
	}
	return values, rows.Err()
}

func (s *Database) Read() (map[string]json.RawMessage, error) {
	var values map[string]json.RawMessage
	ctx := context.Background()
	err := s.owner.Read(ctx, func(tx *sql.Tx) error {
		var err error
		values, err = readValues(ctx, tx)
		return err
	})
	return values, err
}

func putValue(ctx context.Context, tx *sql.Tx, key string, value json.RawMessage) error {
	if key == "" || !json.Valid(value) {
		return errors.New("invalid setting key or JSON value")
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO settings(key,value) VALUES(?,?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, string(value))
	return err
}

func (s *Database) Update(change func(map[string]json.RawMessage) error) error {
	ctx := context.Background()
	return s.owner.Write(ctx, func(tx *sql.Tx) error {
		before, err := readValues(ctx, tx)
		if err != nil {
			return err
		}
		after := make(map[string]json.RawMessage, len(before))
		for key, value := range before {
			after[key] = bytes.Clone(value)
		}
		if err := change(after); err != nil {
			return err
		}
		for key := range before {
			if _, present := after[key]; !present {
				if _, err := tx.ExecContext(ctx, "DELETE FROM settings WHERE key=?", key); err != nil {
					return err
				}
			}
		}
		for key, value := range after {
			if bytes.Equal(value, before[key]) {
				continue
			}
			if err := putValue(ctx, tx, key, value); err != nil {
				return err
			}
		}
		return nil
	})
}
