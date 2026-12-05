package notes

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"runix/internal/frecency"
	"runix/internal/launchable"
	"runix/internal/usage"
)

const maxSearchPage = 100

// SearchRequest selects a home section or searches all active notes.
// Empty Section selects All Notes for an empty query. Offset is applied after ranking.
type SearchRequest struct {
	Query         string
	Section       string
	Limit, Offset int
}

// SearchResult contains metadata only; Content is fetched separately with Get.
type SearchResult struct {
	ID, Title, Snippet   string
	CreatedMS, UpdatedMS int64
	Revision             int64
	Favorite             bool
	Rank                 int
}

type scoredNote struct {
	result           SearchResult
	favoritePosition int64
	lastOpened       sql.NullInt64
	frecency         float64
}

// Search reads committed DATA preferences and a caller-owned immutable usage snapshot.
// Literal body scans stay inside SQLite; no source or full body enters the result path.
func (s *Store) Search(
	ctx context.Context, req SearchRequest, statistics map[launchable.Identity]usage.Statistics,
) ([]SearchResult, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if !utf8.ValidString(req.Query) || utf8.RuneCountInString(req.Query) > 256 {
		return nil, errors.New("notes search needs valid UTF-8 and at most 256 characters")
	}
	if req.Offset < 0 {
		return nil, errors.New("notes search offset must not be negative")
	}
	section := req.Section
	if section == "" {
		section = "All Notes"
	}
	if section != "Favorites" && section != "Recent" && section != "All Notes" {
		return nil, errors.New("unknown Notes search section")
	}
	limit := req.Limit
	if limit <= 0 || limit > maxSearchPage {
		limit = maxSearchPage
	}
	query := searchNormalize(req.Query)
	aliasQuery := ""
	if alias, ok := usage.NormalizeAliasQuery(req.Query); ok {
		aliasQuery = alias.Key
	}
	technical := hasTechnicalPunctuation(query)
	queryRunes := []rune(query)
	match := ftsQuery(query)
	if technical {
		match = `""`
	}
	queryTokens := strings.Fields(query)
	now := time.Now().UTC().UnixMilli()
	var all []scoredNote
	err := s.data.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT n.id,n.title,n.created_ms,n.updated_ms,n.revision,
			COALESCE(f.position,-1),COALESCE(a.alias_key,''),COALESCE(t.title_norm,''),
			COALESCE(t.snippet,''),
			CASE WHEN ?='' THEN 0 ELSE instr(t.body_norm,?)>0 END,
			n.id IN (SELECT id FROM notes_search WHERE notes_search MATCH ?)
			FROM notes n
			LEFT JOIN notes_search_text t ON t.id=n.id
			LEFT JOIN favorite_preferences f ON f.provider_id='note' AND f.item_id=n.id
			LEFT JOIN alias_preferences a ON a.provider_id='note' AND a.item_id=n.id
			WHERE n.deleted_ms IS NULL`, query, query, "body : ("+match+")")
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			if err := ctx.Err(); err != nil {
				return err
			}
			var value scoredNote
			var alias, title string
			var bodyLiteral, bodyTokens bool
			if err := rows.Scan(&value.result.ID, &value.result.Title, &value.result.CreatedMS,
				&value.result.UpdatedMS, &value.result.Revision, &value.favoritePosition,
				&alias, &title, &value.result.Snippet, &bodyLiteral, &bodyTokens); err != nil {
				return err
			}
			value.result.Favorite = value.favoritePosition >= 0
			if query != "" {
				value.result.Rank = noteRank(
					query, queryTokens, queryRunes, technical, aliasQuery, alias, title, bodyLiteral || bodyTokens,
				)
				if value.result.Rank == 0 {
					continue
				}
			}
			stats := statistics[launchable.Identity{ProviderID: "note", ItemID: value.result.ID}]
			value.lastOpened = stats.LastSuccess
			value.frecency = frecency.Effective(stats.Frecency, now)
			all = append(all, value)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if query == "" {
		all = homeSection(all, section)
	} else {
		sort.Slice(all, func(i, j int) bool {
			a, b := all[i], all[j]
			if a.result.Rank != b.result.Rank {
				return a.result.Rank < b.result.Rank
			}
			if a.result.Favorite != b.result.Favorite {
				return a.result.Favorite
			}
			if a.frecency != b.frecency {
				return a.frecency > b.frecency
			}
			if a.lastOpened.Valid != b.lastOpened.Valid {
				return a.lastOpened.Valid
			}
			if a.lastOpened.Int64 != b.lastOpened.Int64 {
				return a.lastOpened.Int64 > b.lastOpened.Int64
			}
			if a.result.UpdatedMS != b.result.UpdatedMS {
				return a.result.UpdatedMS > b.result.UpdatedMS
			}
			return a.result.ID < b.result.ID
		})
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	start := min(req.Offset, len(all))
	end := start + min(limit, len(all)-start)
	results := make([]SearchResult, end-start)
	for i := range results {
		results[i] = all[start+i].result
	}
	return results, nil
}

func homeSection(all []scoredNote, section string) []scoredNote {
	// Select the same five recent IDs for every section before applying pagination.
	sort.Slice(all, func(i, j int) bool {
		a, b := all[i], all[j]
		if a.lastOpened.Valid != b.lastOpened.Valid {
			return a.lastOpened.Valid
		}
		if a.lastOpened.Int64 != b.lastOpened.Int64 {
			return a.lastOpened.Int64 > b.lastOpened.Int64
		}
		return a.result.ID < b.result.ID
	})
	recent := make(map[string]bool, 5)
	for _, value := range all {
		if !value.result.Favorite && value.lastOpened.Valid && len(recent) < 5 {
			recent[value.result.ID] = true
		}
	}
	filtered := all[:0]
	for _, value := range all {
		keep := false
		switch section {
		case "Favorites":
			keep = value.result.Favorite
		case "Recent":
			keep = recent[value.result.ID]
		case "All Notes":
			keep = !value.result.Favorite && !recent[value.result.ID]
		}
		if keep {
			filtered = append(filtered, value)
		}
	}
	if section == "Recent" {
		return filtered
	}
	sort.Slice(filtered, func(i, j int) bool {
		a, b := filtered[i], filtered[j]
		if section == "Favorites" && a.favoritePosition != b.favoritePosition {
			return a.favoritePosition < b.favoritePosition
		}
		if a.result.UpdatedMS != b.result.UpdatedMS {
			return a.result.UpdatedMS > b.result.UpdatedMS
		}
		return a.result.ID < b.result.ID
	})
	return filtered
}

func noteRank(
	query string, tokens []string, queryRunes []rune, technical bool, aliasQuery, alias, title string, body bool,
) int {
	if aliasQuery != "" && alias == aliasQuery {
		return 1
	}
	if aliasQuery != "" && strings.HasPrefix(alias, aliasQuery) {
		return 2
	}
	if title == query {
		return 3
	}
	if strings.HasPrefix(title, query) {
		return 4
	}
	if !technical && titleTokenMatch(tokens, title) {
		return 4
	}
	if strings.Contains(title, query) {
		return 5
	}
	if !technical && len(queryRunes) >= 3 && titleSubsequence(queryRunes, title) {
		return 5
	}
	if body {
		return 6
	}
	return 0
}

func titleSubsequence(needle []rune, title string) bool {
	matched, first, last, position := 0, -1, 0, 0
	for _, r := range title {
		if r == needle[matched] {
			if first < 0 {
				first = position
			}
			last = position
			matched++
			if matched == len(needle) {
				return float64(len(needle))/float64(last-first+1) >= 0.4
			}
		}
		position++
	}
	return false
}

func titleTokenMatch(tokens []string, title string) bool {
	words := strings.FieldsFunc(title, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r) && !unicode.IsMark(r)
	})
	for _, token := range tokens {
		found := false
		for _, word := range words {
			if strings.HasPrefix(word, token) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return len(tokens) > 0
}

func hasTechnicalPunctuation(value string) bool {
	for _, r := range value {
		if !unicode.IsLetter(r) && !unicode.IsNumber(r) && !unicode.IsMark(r) && !unicode.IsSpace(r) {
			return true
		}
	}
	return false
}

func ftsQuery(query string) string {
	words := strings.FieldsFunc(query, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r) && !unicode.IsMark(r)
	})
	if len(words) == 0 {
		return `""`
	}
	for i, word := range words {
		words[i] = `"` + word + `"*`
	}
	return strings.Join(words, " AND ")
}

func safeSnippet(body string) string {
	// Bound work before collapsing whitespace; source may be a full 1 MiB note.
	end, count := len(body), 0
	for offset := range body {
		if count == 512 {
			end = offset
			break
		}
		count++
	}
	text := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && !unicode.IsSpace(r) {
			return -1
		}
		return r
	}, strings.Join(strings.Fields(body[:end]), " "))
	count = 0
	for offset := range text {
		if count == 180 {
			return text[:offset]
		}
		count++
	}
	return text
}
