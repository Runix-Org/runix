package product

import (
	"context"
	"time"
	"unicode/utf8"

	"runix/internal/launchable"
	"runix/internal/querykey"
	"runix/internal/search"
	"runix/internal/usage"
)

// catalogSearch captures the independently published sources as one immutable worker input.
// Alias keys and saved-text lengths are prepared only after a committed preference change.
type catalogSearch struct {
	catalog     *launchable.Catalog
	history     *usage.Snapshot
	preferences *usage.PreferenceSnapshot
	aliases     map[launchable.Identity]search.Alias
	aliasSource *usage.AliasSnapshot
	learning    *usage.LearningSnapshot
}

func newCatalogSearch(catalog *launchable.Catalog, history *usage.Snapshot,
	preferences *usage.PreferenceSnapshot, previous *catalogSearch,
) *catalogSearch {
	next := &catalogSearch{catalog: catalog, history: history, preferences: preferences}
	current := preferences.Aliases()
	if previous != nil {
		next.aliases = previous.aliases
		next.aliasSource = previous.aliasSource
		before := previous.aliasSource
		operation := current.Operation()
		if !current.Known() || operation.Pending || operation.Err != nil ||
			before != nil && before.Known() && before.Operation().ID == operation.ID {
			return next
		}
	}
	if !current.Known() {
		return next
	}
	next.aliasSource = current
	next.aliases = make(map[launchable.Identity]search.Alias, current.Len())
	for index := range current.Len() {
		entry := current.At(index)
		next.aliases[entry.Identity] = search.Alias{
			Key: entry.Alias.Key, Length: utf8.RuneCountInString(entry.Alias.Text),
		}
	}
	return next
}

func (s *catalogSearch) alias(record search.Record) (search.Alias, bool) {
	alias, ok := s.aliases[launchable.Identity{ProviderID: record.ProviderID, ItemID: record.DisplayID}]
	return alias, ok
}

// personalization captures one exact-query key and one time for all matching records.
func (s *catalogSearch) personalization(query string, nowMS int64) search.Personalization {
	input := search.Personalization{
		Counts: s.history.Counts, Frecency: s.history.Frecency, NowMS: nowMS,
	}
	key, eligible := querykey.Prepare(query)
	if eligible && s.learning != nil && s.learning.Known() {
		input.QueryStrength = func(record search.Record) float64 {
			value, _ := s.learning.Lookup(key, launchable.Identity{
				ProviderID: record.ProviderID, ItemID: record.DisplayID,
			})
			return value.Effective(nowMS)
		}
	}
	return input
}

func (s *catalogSearch) find(ctx context.Context, query string) []search.Record {
	personalization := s.personalization(query, time.Now().UnixMilli())
	rows := catalogResults(ctx, s.catalog, query, s.history, s.preferences, s.alias, personalization)
	if s.aliasSource != nil {
		for index := range rows {
			record := &rows[index]
			alias, _ := s.aliasSource.Get(launchable.Identity{ProviderID: record.ProviderID, ItemID: record.DisplayID})
			record.Alias = alias.Text
		}
	}
	return rows
}

// catalogResults forms presentation data on the search worker, never in delegates.
func catalogResults(ctx context.Context, catalog *launchable.Catalog, query string,
	history *usage.Snapshot, preferences *usage.PreferenceSnapshot, aliases search.AliasLookup,
	personalization search.Personalization,
) []search.Record {
	if search.DefaultPolicy().Normalize(query) == "" {
		favorites := make([]launchable.Identity, preferences.Len())
		for index := range favorites {
			favorites[index] = preferences.At(index)
		}
		return catalog.Home(ctx, favorites, history.Counts, history.LastSuccess)
	}
	aliasQuery, _ := usage.NormalizeAliasQuery(query)
	rows := catalog.SearchWithAliases(ctx, query, aliasQuery.Key, personalization, aliases)
	for index := range rows {
		record := &rows[index]
		record.Pinned = preferences.Contains(launchable.Identity{
			ProviderID: record.ProviderID, ItemID: record.DisplayID,
		})
	}
	return rows
}
