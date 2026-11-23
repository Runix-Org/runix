package usage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"runix/internal/launchable"
)

const createFavoritePreferences = `CREATE TABLE favorite_preferences (
	provider_id TEXT NOT NULL CHECK(length(provider_id) > 0),
	item_id TEXT NOT NULL CHECK(length(item_id) > 0),
	position INTEGER NOT NULL UNIQUE CHECK(position >= 0),
	PRIMARY KEY(provider_id, item_id)
) STRICT`

func validateFavoriteSchema(ctx context.Context, tx *sql.Tx) error {
	var definition string
	if err := tx.QueryRowContext(ctx,
		"SELECT sql FROM sqlite_schema WHERE name='favorite_preferences' AND type='table'",
	).Scan(&definition); err != nil {
		return err
	}
	if definition != createFavoritePreferences {
		return errors.New("state database has an incompatible favorite_preferences table")
	}
	_, err := loadFavorites(ctx, tx)
	return err
}

func loadFavorites(ctx context.Context, q queryer) (order []launchable.Identity, err error) {
	rows, err := q.QueryContext(ctx,
		"SELECT provider_id,item_id,position FROM favorite_preferences ORDER BY position")
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	var previous int64 = -1
	for rows.Next() {
		var id launchable.Identity
		var position int64
		if err = rows.Scan(&id.ProviderID, &id.ItemID, &position); err != nil {
			return nil, err
		}
		if !validIdentity(id) || position < 0 || position <= previous {
			return nil, errors.New("favorites contain an invalid identity or order")
		}
		previous = position
		order = append(order, id)
	}
	return order, rows.Err()
}

// LoadFavorites returns a caller-owned ordered sequence, including unavailable identities.
func (s *Store) LoadFavorites(ctx context.Context) ([]launchable.Identity, error) {
	ctx, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	if err := s.acquire(ctx); err != nil {
		return nil, err
	}
	defer func() { <-s.gate }()
	if s.closed {
		return nil, ErrClosed
	}
	return loadFavorites(ctx, s.db)
}

// SetFavorite changes only one identity and returns the sequence from that transaction.
// Immediate transactions serialize append positions across independent instances.
// Existing pins keep their position; removed and re-pinned identities append.
func (s *Store) SetFavorite(
	ctx context.Context, id launchable.Identity, pinned bool,
) (order []launchable.Identity, err error) {
	if !validIdentity(id) {
		return nil, errors.New("favorites need a provider and a nonempty item ID")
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
			rollbackErr := tx.Rollback()
			if !errors.Is(rollbackErr, sql.ErrTxDone) {
				err = errors.Join(err, rollbackErr)
			}
			order = nil
		}
	}()
	if pinned {
		_, err = tx.ExecContext(ctx, `INSERT INTO favorite_preferences(provider_id,item_id,position)
			SELECT ?,?,COALESCE(MAX(position),-1)+1 FROM favorite_preferences
			HAVING NOT EXISTS(SELECT 1 FROM favorite_preferences WHERE provider_id=? AND item_id=?)`,
			id.ProviderID, id.ItemID, id.ProviderID, id.ItemID)
	} else {
		_, err = tx.ExecContext(ctx,
			"DELETE FROM favorite_preferences WHERE provider_id=? AND item_id=?", id.ProviderID, id.ItemID)
	}
	if err != nil {
		return nil, fmt.Errorf("save favorite: %w", err)
	}
	if order, err = loadFavorites(ctx, tx); err != nil {
		return nil, err
	}
	err = tx.Commit()
	return order, err
}
