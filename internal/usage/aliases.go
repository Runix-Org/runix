package usage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"runix/internal/launchable"
)

const createAliasPreferences = `CREATE TABLE alias_preferences (
	provider_id TEXT NOT NULL CHECK(length(provider_id) > 0),
	item_id TEXT NOT NULL CHECK(length(item_id) > 0),
	alias_text TEXT NOT NULL,
	alias_key TEXT NOT NULL UNIQUE,
	PRIMARY KEY(provider_id, item_id)
) STRICT`

// AliasConflictError reports the saved alias that owns a requested canonical key.
type AliasConflictError struct {
	Identity launchable.Identity
	Alias    Alias
}

func (e *AliasConflictError) Error() string {
	return fmt.Sprintf("alias is already assigned to %s/%s", e.Identity.ProviderID, e.Identity.ItemID)
}

func validateAliasSchema(ctx context.Context, tx *sql.Tx) error {
	var definition string
	if err := tx.QueryRowContext(ctx,
		"SELECT sql FROM sqlite_schema WHERE name='alias_preferences' AND type='table'").Scan(&definition); err != nil {
		return err
	}
	if definition != createAliasPreferences {
		return errors.New("state database has an incompatible alias_preferences table")
	}
	_, err := loadAliases(ctx, tx)
	return err
}

func loadAliases(ctx context.Context, q queryer) (aliases map[launchable.Identity]Alias, err error) {
	rows, err := q.QueryContext(ctx, `SELECT provider_id,item_id,alias_text,alias_key,
		typeof(provider_id),typeof(item_id),typeof(alias_text),typeof(alias_key) FROM alias_preferences`)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	aliases = make(map[launchable.Identity]Alias)
	for rows.Next() {
		var id launchable.Identity
		var alias Alias
		var types [4]string
		if err = rows.Scan(&id.ProviderID, &id.ItemID, &alias.Text, &alias.Key,
			&types[0], &types[1], &types[2], &types[3]); err != nil {
			return nil, err
		}
		normalized, normalizeErr := NormalizeAlias(alias.Text)
		if !validIdentity(id) || types != [4]string{"text", "text", "text", "text"} ||
			normalizeErr != nil || normalized != alias {
			return nil, errors.New("aliases contain invalid identity or normalized text/key")
		}
		if _, ok := aliases[id]; ok {
			return nil, errors.New("aliases contain duplicate identities")
		}
		aliases[id] = alias
	}
	return aliases, rows.Err()
}

// LoadAliases returns a caller-owned map of committed aliases, including unavailable identities.
func (s *Store) LoadAliases(ctx context.Context) (map[launchable.Identity]Alias, error) {
	ctx, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	if err := s.acquire(ctx); err != nil {
		return nil, err
	}
	defer func() { <-s.gate }()
	if s.closed {
		return nil, ErrClosed
	}
	return loadAliases(ctx, s.db)
}

// SetAlias atomically replaces one identity's alias and returns the committed global snapshot.
func (s *Store) SetAlias(
	ctx context.Context, id launchable.Identity, input string,
) (aliases map[launchable.Identity]Alias, err error) {
	if !validIdentity(id) {
		return nil, errors.New("aliases need a provider and a nonempty item ID")
	}
	alias, err := NormalizeAlias(input)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	if err = s.acquire(ctx); err != nil {
		return nil, err
	}
	defer func() { <-s.gate }()
	if s.closed {
		return nil, ErrClosed
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			if rollbackErr := tx.Rollback(); !errors.Is(rollbackErr, sql.ErrTxDone) {
				err = errors.Join(err, rollbackErr)
			}
			aliases = nil
		}
	}()
	var owner launchable.Identity
	var existing Alias
	queryErr := tx.QueryRowContext(ctx, `SELECT provider_id,item_id,alias_text,alias_key FROM alias_preferences
		WHERE alias_key=?`, alias.Key).Scan(&owner.ProviderID, &owner.ItemID, &existing.Text, &existing.Key)
	if queryErr == nil && owner != id {
		return nil, &AliasConflictError{Identity: owner, Alias: existing}
	}
	if queryErr != nil && !errors.Is(queryErr, sql.ErrNoRows) {
		return nil, queryErr
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO alias_preferences(provider_id,item_id,alias_text,alias_key)
		VALUES(?,?,?,?) ON CONFLICT(provider_id,item_id) DO UPDATE SET
		alias_text=excluded.alias_text,alias_key=excluded.alias_key`,
		id.ProviderID, id.ItemID, alias.Text, alias.Key); err != nil {
		return nil, fmt.Errorf("save alias: %w", err)
	}
	if aliases, err = loadAliases(ctx, tx); err != nil {
		return nil, err
	}
	err = tx.Commit()
	return aliases, err
}

// RemoveAlias removes only one identity's alias and returns the committed global snapshot.
func (s *Store) RemoveAlias(
	ctx context.Context, id launchable.Identity,
) (aliases map[launchable.Identity]Alias, err error) {
	if !validIdentity(id) {
		return nil, errors.New("aliases need a provider and a nonempty item ID")
	}
	ctx, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	if err = s.acquire(ctx); err != nil {
		return nil, err
	}
	defer func() { <-s.gate }()
	if s.closed {
		return nil, ErrClosed
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			if rollbackErr := tx.Rollback(); !errors.Is(rollbackErr, sql.ErrTxDone) {
				err = errors.Join(err, rollbackErr)
			}
			aliases = nil
		}
	}()
	if _, err = tx.ExecContext(ctx, "DELETE FROM alias_preferences WHERE provider_id=? AND item_id=?",
		id.ProviderID, id.ItemID); err != nil {
		return nil, err
	}
	if aliases, err = loadAliases(ctx, tx); err != nil {
		return nil, err
	}
	err = tx.Commit()
	return aliases, err
}
