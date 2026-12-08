package product

import (
	"context"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"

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
	aliasRanges map[launchable.Identity][]search.TextRange
	learning    *usage.LearningSnapshot
	// calculatorIntent is called only if the search engine reaches the layout fallback gate.
	calculatorIntent func(context.Context, string) bool
}

func newCatalogSearch(catalog *launchable.Catalog, history *usage.Snapshot,
	preferences *usage.PreferenceSnapshot, previous *catalogSearch,
) *catalogSearch {
	next := &catalogSearch{catalog: catalog, history: history, preferences: preferences}
	current := preferences.Aliases()
	if previous != nil {
		next.aliases = previous.aliases
		next.aliasSource = previous.aliasSource
		next.aliasRanges = previous.aliasRanges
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
	next.aliasRanges = make(map[launchable.Identity][]search.TextRange, current.Len())
	for index := range current.Len() {
		entry := current.At(index)
		next.aliasRanges[entry.Identity] = aliasKeyRanges(entry.Alias.Text, entry.Alias.Key)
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
	input.LayoutAllowed = func(ctx context.Context, query string) bool {
		return s.calculatorIntent == nil || !s.calculatorIntent(ctx, query)
	}
	return input
}

func (s *catalogSearch) find(ctx context.Context, query string) []search.Record {
	return s.findScoped(ctx, query, launchable.ScopeAll)
}

func (s *catalogSearch) findScoped(ctx context.Context, query string, scope launchable.Scope) []search.Record {
	personalization := s.personalization(query, time.Now().UnixMilli())
	if scope != launchable.ScopeAll {
		personalization.QueryStrength = nil
		personalization.LayoutAllowed = nil
	}
	rows := catalogResultsScoped(ctx, s.catalog, query, scope, s.history, s.preferences, s.alias, personalization)
	if s.aliasSource != nil {
		aliasQuery, validAliasQuery := usage.NormalizeAliasQuery(query)
		for index := range rows {
			record := &rows[index]
			identity := launchable.Identity{ProviderID: record.ProviderID, ItemID: record.DisplayID}
			alias, _ := s.aliasSource.Get(identity)
			record.Alias = alias.Text
			if validAliasQuery && record.AliasMatch != search.NoAliasMatch && aliasQuery.Key != "" {
				spans := s.aliasRanges[identity]
				count := utf8.RuneCountInString(aliasQuery.Key)
				if count > 0 && count <= len(spans) {
					record.AliasRanges = []search.TextRange{{Start: spans[0].Start, End: spans[count-1].End}}
				}
			}
		}
	}
	return rows
}

// aliasKeyRanges maps canonical-fold expansions once per committed preference snapshot.
func aliasKeyRanges(text, key string) []search.TextRange {
	var iterator norm.Iter
	iterator.InitString(norm.NFC, text)
	var canonical strings.Builder
	var spans []search.TextRange
	units := 0
	folder := cases.Fold()
	for !iterator.Done() {
		start := iterator.Pos()
		segment := string(iterator.Next())
		end := iterator.Pos()
		if end <= start {
			return nil
		}
		span := search.TextRange{Start: units}
		for _, r := range text[start:end] {
			units += utf16.RuneLen(r)
		}
		span.End = units
		folded := norm.NFC.String(folder.String(segment))
		canonical.WriteString(folded)
		for range folded {
			spans = append(spans, span)
		}
	}
	if canonical.String() != key {
		return nil
	}
	return spans
}

// catalogResults forms presentation data on the search worker, never in delegates.
func catalogResults(ctx context.Context, catalog *launchable.Catalog, query string,
	history *usage.Snapshot, preferences *usage.PreferenceSnapshot, aliases search.AliasLookup,
	personalization search.Personalization,
) []search.Record {
	return catalogResultsScoped(
		ctx, catalog, query, launchable.ScopeAll, history, preferences, aliases, personalization,
	)
}

func catalogResultsScoped(ctx context.Context, catalog *launchable.Catalog, query string, scope launchable.Scope,
	history *usage.Snapshot, preferences *usage.PreferenceSnapshot, aliases search.AliasLookup,
	personalization search.Personalization,
) []search.Record {
	if search.DefaultPolicy().Normalize(query) == "" {
		favorites := make([]launchable.Identity, preferences.Len())
		for index := range favorites {
			favorites[index] = preferences.At(index)
		}
		return catalog.HomeScoped(ctx, scope, favorites, history.Counts, history.LastSuccess)
	}
	aliasQuery, _ := usage.NormalizeAliasQuery(query)
	rows := catalog.SearchScoped(ctx, scope, query, aliasQuery.Key, personalization, aliases)
	for index := range rows {
		record := &rows[index]
		record.Pinned = preferences.Contains(launchable.Identity{
			ProviderID: record.ProviderID, ItemID: record.DisplayID,
		})
	}
	return rows
}
