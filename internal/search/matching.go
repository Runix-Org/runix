package search

import (
	"cmp"
	"context"
	"strings"
	"unicode/utf8"

	edlib "github.com/hbollon/go-edlib"
	"github.com/sahilm/fuzzy"
)

type quality struct {
	exactName                      bool
	typo                           bool
	worstKind, sumKinds, sumFields int
	distance, subsequence          int
}

func compareQuality(a, b quality) int {
	if a.typo != b.typo {
		if a.typo {
			return 1
		}
		return -1
	}
	if a.exactName != b.exactName {
		if a.exactName {
			return -1
		}
		return 1
	}
	if order := cmp.Compare(a.worstKind, b.worstKind); order != 0 {
		return order
	}
	if order := cmp.Compare(a.sumKinds, b.sumKinds); order != 0 {
		return order
	}
	if order := cmp.Compare(a.sumFields, b.sumFields); order != 0 {
		return order
	}
	if order := cmp.Compare(a.distance, b.distance); order != 0 {
		return order
	}
	return cmp.Compare(b.subsequence, a.subsequence)
}

func (i *Index) lexicalKind(field *indexedField, token *queryToken) (MatchKind, bool) {
	allowed := field.policy.Operations
	if token.runes < field.policy.MinRunes {
		return 0, false
	}
	if allowed.allows(MatchExact) && field.normalized == token.text {
		return MatchExact, true
	}
	wordPrefix := false
	if token.runes >= field.policy.WordMinRunes {
		for _, word := range field.words {
			if token.runes > 1 && allowed.allows(MatchWord) && word.text == token.text {
				return MatchWord, true
			}
			wordPrefix = wordPrefix || strings.HasPrefix(word.text, token.text)
		}
	}
	if allowed.allows(MatchPrefix) && strings.HasPrefix(field.normalized, token.text) {
		return MatchPrefix, true
	}
	if allowed.allows(MatchWordPrefix) && wordPrefix {
		return MatchWordPrefix, true
	}
	if allowed.allows(MatchAcronym) && token.runes >= i.policy.AcronymMinRunes &&
		strings.HasPrefix(field.acronym, token.text) {
		return MatchAcronym, true
	}
	if allowed.allows(MatchSubstring) && token.runes >= i.policy.SubstringMinRunes &&
		strings.Contains(field.normalized, token.text) {
		return MatchSubstring, true
	}
	return 0, false
}

type tokenQuality struct {
	kind, field, distance, subsequence int
	matched                            bool
}

func betterToken(a, b tokenQuality) bool {
	if !b.matched {
		return true
	}
	if a.kind != b.kind {
		return a.kind < b.kind
	}
	if a.field != b.field {
		return a.field < b.field
	}
	if a.distance != b.distance {
		return a.distance < b.distance
	}
	return a.subsequence > b.subsequence
}

func (i *Index) scoreRecord(
	ctx context.Context, record *indexedRecord, query, distinctQuery string, tokens []queryToken,
) (quality, bool) {
	if i.policy.ExactNameFirst {
		for _, field := range record.fields {
			if field.kind == FieldName && field.policy.Operations.allows(MatchExact) &&
				(field.normalized == query || field.normalized == distinctQuery) {
				return quality{exactName: true}, true
			}
		}
	}
	var total quality
	for n := range tokens {
		token := &tokens[n]
		var best tokenQuality
		for n := range record.fields {
			field := &record.fields[n]
			if ctx.Err() != nil {
				return quality{}, false
			}
			if kind, matched := i.lexicalKind(field, token); matched {
				value := tokenQuality{kind: i.policy.matchRank(kind), field: field.priority, matched: true}
				if betterToken(value, best) {
					best = value
				}
			}
		}
		fuzzyRank := i.policy.matchRank(MatchSubsequence)
		if len(record.names) != 0 && token.runes >= i.policy.FuzzyMinRunes && (!best.matched || fuzzyRank < best.kind) {
			// Match.Index addresses only eligible name values, prepared with the index.
			matches := fuzzy.FindFromIterNoSort(token.text, func(yield func(string) bool) {
				for _, fieldIndex := range record.names {
					if ctx.Err() != nil || !yield(record.fields[fieldIndex].original) {
						return
					}
				}
			})
			for _, match := range matches {
				field := &record.fields[record.names[match.Index]]
				// sahilm/fuzzy v0.1.3 stores UTF-8 byte offsets, not rune indexes.
				first, last := match.MatchedIndexes[0], match.MatchedIndexes[len(match.MatchedIndexes)-1]
				span := utf8.RuneCountInString(field.original[first:last]) + 1
				if float64(token.runes)/float64(span) < i.policy.FuzzyMinDensity {
					continue
				}
				value := tokenQuality{
					kind: fuzzyRank, field: field.priority,
					subsequence: match.Score, matched: true,
				}
				if betterToken(value, best) {
					best = value
				}
			}
		}
		// An ordinary match always wins for this token, even under custom kind ordering.
		if !best.matched && token.edits > 0 {
			best = i.typoMatch(ctx, record, token)
		}
		if !best.matched {
			return quality{}, false
		}
		total.worstKind = max(total.worstKind, best.kind)
		total.sumKinds += best.kind
		total.sumFields += best.field
		total.subsequence += best.subsequence
		total.distance += best.distance
		total.typo = total.typo || best.distance > 0
	}
	return total, true
}

func (i *Index) typoMatch(ctx context.Context, record *indexedRecord, token *queryToken) tokenQuality {
	var best tokenQuality
	for _, field := range record.fields {
		if !field.policy.Operations.allows(MatchTypo) {
			continue
		}
		for _, word := range field.words {
			if ctx.Err() != nil {
				return tokenQuality{}
			}
			if word.runes-token.runes > token.edits || token.runes-word.runes > token.edits {
				continue
			}
			distance, known := token.distances[word.text]
			// Query-local memoization reuses distances across repeated metadata words and records.
			if !known {
				distance = edlib.OSADamerauLevenshteinDistance(token.text, word.text)
				if token.distances == nil {
					token.distances = make(map[string]int)
				}
				token.distances[word.text] = distance
			}
			if distance > token.edits {
				continue
			}
			value := tokenQuality{
				kind: i.policy.matchRank(MatchTypo), field: field.priority, distance: distance, matched: true,
			}
			if betterToken(value, best) {
				best = value
			}
		}
	}
	return best
}
