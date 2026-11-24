package product

import (
	"context"

	"runix/internal/launchable"
	"runix/internal/search"
	"runix/internal/usage"
)

// catalogResults forms presentation data on the search worker, never in delegates.
func catalogResults(ctx context.Context, catalog *launchable.Catalog, query string,
	history *usage.Snapshot, preferences *usage.PreferenceSnapshot,
) []search.Record {
	if search.DefaultPolicy().Normalize(query) == "" {
		favorites := make([]launchable.Identity, preferences.Len())
		for index := range favorites {
			favorites[index] = preferences.At(index)
		}
		return catalog.Home(ctx, favorites, history.Counts, history.LastSuccess)
	}
	rows := catalog.Search(ctx, query, history.Counts)
	for index := range rows {
		record := &rows[index]
		record.Pinned = preferences.Contains(launchable.Identity{
			ProviderID: record.ProviderID, ItemID: record.DisplayID,
		})
	}
	return rows
}
