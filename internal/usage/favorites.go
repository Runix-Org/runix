package usage

import (
	"context"
	"errors"

	"runix/internal/launchable"
)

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
