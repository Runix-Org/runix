package usage

import (
	"context"
	"database/sql"
	"errors"

	"runix/internal/datadb"
	"runix/internal/launchable"
)

const createFavoritePreferences = datadb.FavoritePreferencesTable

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
