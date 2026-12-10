package launchable

import (
	"context"
	"slices"
	"strings"

	"runix/internal/search"
)

// SuggestionsLimit is the maximum number of usage-based home suggestions.
const SuggestionsLimit = 5

type homeItem struct {
	index    int
	title    string
	favorite int
	count    int64
	time     int64
	known    bool
}

// Home composes the complete catalog into Favorites, Suggestions, and All Items.
// IDs in favorites and usage maps are stable launchable identities.
func (c *Catalog) Home(
	ctx context.Context, favorites []Identity, counts, lastSuccess map[string]int64,
) []search.Record {
	return c.HomeScoped(ctx, ScopeAll, favorites, counts, lastSuccess)
}

// HomeScoped composes all eligible records into Favorites, Suggestions, and All Items.
func (c *Catalog) HomeScoped(
	ctx context.Context, scope Scope, favorites []Identity, counts, lastSuccess map[string]int64,
) []search.Record {
	if c == nil || ctx.Err() != nil {
		return nil
	}
	favoritePosition := make(map[string]int, len(favorites))
	for position, identity := range favorites {
		id := identity.String()
		if _, exists := favoritePosition[id]; !exists {
			favoritePosition[id] = position
		}
	}
	policy := search.DefaultPolicy()
	items := make([]homeItem, 0, len(c.records))
	for i := range c.records {
		if ctx.Err() != nil {
			return nil
		}
		record := &c.records[i]
		if !c.Eligible(scope, Identity{record.ProviderID, record.DisplayID}) {
			continue
		}
		position, favorite := favoritePosition[record.ID]
		if !favorite {
			position = -1
		}
		// Unopened notes belong in Search Notes, not a dump of every note in Root.
		if record.ProviderID == "note" && !favorite && counts[record.ID] <= 0 {
			continue
		}
		time, known := lastSuccess[record.ID]
		items = append(items, homeItem{
			index: i, title: policy.Normalize(record.Title), favorite: position,
			count: counts[record.ID], time: time, known: known,
		})
	}
	slices.SortFunc(items, func(a, b homeItem) int {
		aFavorite, bFavorite := a.favorite >= 0, b.favorite >= 0
		if aFavorite != bFavorite {
			if aFavorite {
				return -1
			}
			return 1
		}
		if aFavorite && a.favorite != b.favorite {
			if a.favorite < b.favorite {
				return -1
			}
			return 1
		}
		aUsed, bUsed := a.count > 0, b.count > 0
		if aUsed != bUsed {
			if aUsed {
				return -1
			}
			return 1
		}
		if aUsed {
			if a.count != b.count {
				if a.count > b.count {
					return -1
				}
				return 1
			}
			if a.known != b.known {
				if a.known {
					return -1
				}
				return 1
			}
			if a.time != b.time {
				if a.time > b.time {
					return -1
				}
				return 1
			}
		}
		return compareHomeTitle(a, b, c.records)
	})
	favoriteCount := 0
	for favoriteCount < len(items) && items[favoriteCount].favorite >= 0 {
		favoriteCount++
	}
	suggestionCount := 0
	for favoriteCount+suggestionCount < len(items) && suggestionCount < SuggestionsLimit &&
		items[favoriteCount+suggestionCount].count > 0 {
		suggestionCount++
	}
	tail := items[favoriteCount+suggestionCount:]
	slices.SortFunc(tail, func(a, b homeItem) int { return compareHomeTitle(a, b, c.records) })
	if ctx.Err() != nil {
		return nil
	}
	out := make([]search.Record, 0, len(c.records))
	appendSection := func(section string, start, end int, pinned bool) {
		for _, item := range items[start:end] {
			record := c.records[item.index]
			record.Section, record.Pinned = section, pinned
			out = append(out, record)
		}
	}
	appendSection("Favorites", 0, favoriteCount, true)
	appendSection("Suggestions", favoriteCount, favoriteCount+suggestionCount, false)
	appendSection("All Items", favoriteCount+suggestionCount, len(items), false)
	return out
}

func compareHomeTitle(a, b homeItem, records []search.Record) int {
	if cmp := strings.Compare(a.title, b.title); cmp != 0 {
		return cmp
	}
	return compareIdentity(records[a.index], records[b.index])
}

func compareIdentity(a, b search.Record) int {
	if cmp := strings.Compare(a.ProviderID, b.ProviderID); cmp != 0 {
		return cmp
	}
	return strings.Compare(a.DisplayID, b.DisplayID)
}
