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
	class                     uint8
	textScore                 float64
	frecencyBonus, queryBonus float64
	matcherScore              int
	distance                  int
	reason                    string
}

func (q quality) finalScore() float64 { return q.textScore + q.frecencyBonus + q.queryBonus }

func compareQuality(a, b quality) int {
	if order := cmp.Compare(a.class, b.class); order != 0 {
		return order
	}
	if a.class == 8 {
		if order := cmp.Compare(a.distance, b.distance); order != 0 {
			return order
		}
		if order := cmp.Compare(b.textScore, a.textScore); order != 0 {
			return order
		}
		if order := cmp.Compare(b.matcherScore, a.matcherScore); order != 0 {
			return order
		}
		return cmp.Compare(b.frecencyBonus, a.frecencyBonus)
	}
	if order := cmp.Compare(b.finalScore(), a.finalScore()); order != 0 {
		return order
	}
	if order := cmp.Compare(b.textScore, a.textScore); order != 0 {
		return order
	}
	if order := cmp.Compare(a.distance, b.distance); order != 0 {
		return order
	}
	return cmp.Compare(b.matcherScore, a.matcherScore)
}

func (i *Index) lexicalKind(field *indexedField, token *queryToken) (MatchKind, int, bool) {
	allowed := field.policy.Operations
	if token.runes < field.policy.MinRunes {
		return 0, 0, false
	}
	if allowed.allows(MatchExact) && field.normalized == token.text {
		return MatchExact, 0, true
	}
	wordPrefix := -1
	if token.runes >= field.policy.WordMinRunes {
		for n, word := range field.words {
			if token.runes > 1 && allowed.allows(MatchWord) && word.text == token.text {
				return MatchWord, n, true
			}
			if wordPrefix < 0 && strings.HasPrefix(word.text, token.text) {
				wordPrefix = n
			}
		}
	}
	if allowed.allows(MatchPrefix) && strings.HasPrefix(field.normalized, token.text) {
		return MatchPrefix, 0, true
	}
	if allowed.allows(MatchWordPrefix) && wordPrefix >= 0 {
		return MatchWordPrefix, wordPrefix, true
	}
	if allowed.allows(MatchAcronym) && token.runes >= i.policy.AcronymMinRunes &&
		strings.HasPrefix(field.acronym, token.text) {
		return MatchAcronym, 0, true
	}
	if allowed.allows(MatchSubstring) && token.runes >= i.policy.SubstringMinRunes &&
		strings.Contains(field.normalized, token.text) {
		return MatchSubstring, strings.Index(field.normalized, token.text), true
	}
	return 0, 0, false
}

type tokenQuality struct {
	kind                          MatchKind
	class                         uint8
	fieldIndex                    int
	score                         float64
	matcher, comparable, distance int
	matched                       bool
	position                      int
	indexes                       []int
	matchedValue                  string
}

// scoreScratch is query-local and reused for every record, including failed matches.
// The matrix retains alternatives until the complete AND class is known.
type scoreScratch struct {
	matrix      []tokenQuality
	chosen      []tokenQuality
	ranges      []TextRange
	strongOnly  bool
	allowTypos  bool
	fuzzyFields []int
}

func betterToken(a, b tokenQuality, fields []indexedField) bool {
	if !b.matched {
		return a.matched
	}
	if a.distance != b.distance {
		return a.distance < b.distance
	}
	if a.score != b.score {
		return a.score > b.score
	}
	if a.comparable != b.comparable {
		return a.comparable > b.comparable
	}
	af, bf := &fields[a.fieldIndex], &fields[b.fieldIndex]
	if af.priority != bf.priority {
		return af.priority < bf.priority
	}
	if af.kind != bf.kind {
		return af.kind < bf.kind
	}
	return af.normalized < bf.normalized
}

func (i *Index) lexicalQuality(field *indexedField, fieldIndex int, token *queryToken) tokenQuality {
	kind, position, matched := i.lexicalKind(field, token)
	if !matched {
		return tokenQuality{}
	}
	value := tokenQuality{kind: kind, fieldIndex: fieldIndex, position: position, matched: true}
	scores := i.policy.Scores
	switch field.kind {
	case FieldName:
		value.class = 4
		switch kind {
		case MatchExact, MatchWord:
			value.score = scores.Word
			if kind == MatchExact ||
				len(field.words) > 0 && field.words[0].start == 0 && field.words[0].text == token.text {
				value.score = scores.LeadingWord
			}
		case MatchPrefix:
			value.score = scores.Prefix
		case MatchWordPrefix:
			value.score = scores.WordPrefix
		case MatchAcronym:
			value.score = scores.Acronym
		default:
			value.class, value.score = 6, scores.Substring
		}
	case FieldComment:
		value.class, value.score = 7, scores.CommentPrefix
		if kind == MatchWord {
			value.score = scores.CommentWord
		}
	default:
		value.class, value.score = 5, scores.SemanticPrefix
		if kind == MatchExact {
			value.score = scores.SemanticExact
		}
		if kind == MatchWord {
			value.score = scores.SemanticWord
		}
		if field.kind == FieldSubtitle {
			value.score -= scores.SubtitlePenalty
		}
	}
	return value
}

func (i *Index) scoreRecord(
	ctx context.Context, record *indexedRecord, query, distinctQuery string, tokens []queryToken,
	scratch *scoreScratch, trace bool,
) (quality, []TokenEvidence, bool) {
	scratch.ranges = scratch.ranges[:0]
	for _, field := range record.fields {
		if ctx.Err() != nil {
			return quality{}, nil, false
		}
		if field.kind == FieldName && field.policy.Operations.allows(MatchExact) &&
			(field.normalized == query || field.normalized == distinctQuery) {
			var evidence []TokenEvidence
			if trace {
				evidence = []TokenEvidence{{
					Token: query, Field: field.kind, Value: field.original, Match: "full-name-exact",
				}}
			}
			if field.titleMap != nil {
				scratch.ranges = appendMapped(scratch.ranges, field.titleMap.normalized, 0,
					len(field.titleMap.normalized.spans))
			}
			return quality{class: 3, textScore: i.policy.Scores.ExactName, reason: "full-name-exact"}, evidence, true
		}
	}
	width := len(record.fields)
	matrix := scratch.matrix[:len(tokens)*width]
	clear(matrix)
	class := uint8(4)
	for n := range tokens {
		token := &tokens[n]
		row := matrix[n*width : (n+1)*width]
		minimum := uint8(9)
		for f := range record.fields {
			if ctx.Err() != nil {
				return quality{}, nil, false
			}
			row[f] = i.lexicalQuality(&record.fields[f], f, token)
			if scratch.strongOnly && row[f].class > 5 {
				row[f] = tokenQuality{}
			}
			if row[f].matched {
				minimum = min(minimum, row[f].class)
			}
		}
		// R4/R5 and literal substrings are stronger than any subsequence.
		if !scratch.strongOnly && minimum > 6 && len(record.names) != 0 && token.runes >= i.policy.FuzzyMinRunes {
			fields := scratch.fuzzyFields[:0]
			for _, f := range record.names {
				field := &record.fields[f]
				if field.sharedFuzzy {
					if value, known := token.fuzzy[field.original]; known {
						if value.matched {
							value.fieldIndex = f
							row[f] = value
							minimum = min(minimum, value.class)
						}
						continue
					}
					if token.fuzzy == nil {
						token.fuzzy = make(map[string]tokenQuality)
					}
				}
				fields = append(fields, f)
			}
			scratch.fuzzyFields = fields
			if len(fields) != 0 {
				matches := fuzzy.FindFromIterNoSort(token.text, func(yield func(string) bool) {
					for _, f := range fields {
						if ctx.Err() != nil || !yield(record.fields[f].original) {
							return
						}
					}
				})
				for _, f := range fields {
					if field := &record.fields[f]; field.sharedFuzzy {
						// Cache negatives only after collecting every independent field in this record.
						token.fuzzy[field.original] = tokenQuality{}
					}
				}
				for _, match := range matches {
					f := fields[match.Index]
					field := &record.fields[f]
					first, last := match.MatchedIndexes[0], match.MatchedIndexes[len(match.MatchedIndexes)-1]
					span := utf8.RuneCountInString(field.original[first:last]) + 1
					density := float64(token.runes) / float64(span)
					if density < i.policy.FuzzyMinDensity {
						continue
					}
					continuous := 0
					for m := 1; m < len(match.MatchedIndexes); m++ {
						_, size := utf8.DecodeRuneInString(field.original[match.MatchedIndexes[m-1]:])
						if match.MatchedIndexes[m] == match.MatchedIndexes[m-1]+size {
							continuous++
						}
					}
					position := utf8.RuneCountInString(field.original[:first])
					boundary := 0.0
					for _, word := range field.words {
						if word.start == position {
							boundary = 1
							break
						}
					}
					continuity := float64(continuous) / float64(max(1, token.runes-1))
					scores := i.policy.Scores
					evidenceScore := scores.DensityWeight*density + scores.ContinuityWeight*continuity +
						scores.BoundaryWeight*boundary
					row[f] = tokenQuality{
						kind: MatchSubsequence, class: 6, fieldIndex: f,
						score:   i.policy.Scores.SubsequenceBase + evidenceScore,
						matcher: match.Score, comparable: int(evidenceScore * 1000), matched: true,
						indexes: match.MatchedIndexes,
					}
					if field.sharedFuzzy {
						token.fuzzy[field.original] = row[f]
					}
					minimum = min(minimum, 6)
				}
			}
		}
		// Only the globally admitted repair pass may compare title edits.
		if scratch.allowTypos && minimum >= 7 && token.edits > 0 {
			found := false
			for f := range record.fields {
				if value := i.typoMatch(ctx, &record.fields[f], f, token); value.matched {
					row[f] = value
					found = true
				}
			}
			if found {
				minimum = 8
				for f := range record.fields {
					if row[f].class == 7 {
						row[f] = tokenQuality{}
					}
				}
			}
		}
		if minimum == 9 {
			return quality{}, nil, false
		}
		class = max(class, minimum)
	}
	// Minimax class first; only then maximize complete text quality inside that class.
	var result quality
	result.reason = "complete-token-evidence"
	result.class = class
	for n := range tokens {
		var best tokenQuality
		for _, value := range matrix[n*width : (n+1)*width] {
			if value.matched && value.class <= class && betterToken(value, best, record.fields) {
				best = value
			}
		}
		scratch.chosen[n] = best
		result.textScore += best.score
		result.matcherScore += best.comparable
		result.distance += best.distance
	}
	result.textScore /= float64(len(tokens))
	result.matcherScore /= len(tokens)
	chosenField := -1
	// A complete explanation in one value can earn a bounded order/phrase preference.
	for f := range record.fields {
		if class == 8 {
			break
		}
		field := &record.fields[f]
		var sum float64
		complete, fieldClass := true, uint8(4)
		for n := range tokens {
			value := matrix[n*width+f]
			if !value.matched || value.class > class {
				complete = false
				break
			}
			fieldClass = max(fieldClass, value.class)
			sum += value.score
		}
		if !complete || fieldClass != class {
			continue
		}
		score := sum / float64(len(tokens))
		if class == 4 && leadingPhrase(field, tokens) {
			score = i.policy.Scores.LeadingWord
		} else if class == 5 && field.normalized == distinctQuery {
			score = i.policy.Scores.SemanticExact
			if field.kind == FieldSubtitle {
				score -= i.policy.Scores.SubtitlePenalty
			}
		} else if (class == 4 || class == 5) && len(tokens) > 1 && orderedWords(field, tokens) {
			score += i.policy.Scores.OrderBonus
		}
		if score > result.textScore {
			result.textScore, chosenField = score, f
			result.reason = "complete-single-value"
		}
	}
	var evidence []TokenEvidence
	for n, token := range tokens {
		value := scratch.chosen[n]
		if chosenField >= 0 {
			value = matrix[n*width+chosenField]
		}
		scratch.ranges = appendTokenRanges(scratch.ranges, &record.fields[value.fieldIndex], value, token)
	}
	scratch.ranges = mergeRanges(scratch.ranges)
	if trace {
		evidence = make([]TokenEvidence, len(tokens))
		for n, token := range tokens {
			value := scratch.chosen[n]
			if chosenField >= 0 {
				value = matrix[n*width+chosenField]
			}
			field := &record.fields[value.fieldIndex]
			evidence[n] = TokenEvidence{
				Token: token.text, Field: field.kind, Value: field.original,
				Match: matchName(value.kind), MatcherScore: value.matcher, TextScore: value.score,
				EditDistance: value.distance, MatchedValue: value.matchedValue,
			}
		}
	}
	return result, evidence, true
}

func leadingPhrase(field *indexedField, tokens []queryToken) bool {
	if len(field.words) < len(tokens) || field.words[0].start != 0 {
		return false
	}
	for n, token := range tokens {
		if field.words[n].text != token.text {
			return false
		}
	}
	return true
}

func orderedWords(field *indexedField, tokens []queryToken) bool {
	next := 0
	for _, token := range tokens {
		found := false
		for next < len(field.words) {
			word := field.words[next]
			next++
			if strings.HasPrefix(word.text, token.text) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func (i *Index) typoMatch(ctx context.Context, field *indexedField, fieldIndex int, token *queryToken) tokenQuality {
	var best tokenQuality
	if field.kind != FieldName || !field.policy.Operations.allows(MatchTypo) {
		return best
	}
	// Compare the independent whole title as well as prepared words, without a temporary slice.
	for n := -1; n < len(field.words); n++ {
		word := indexedWord{text: field.normalized, runes: field.runes}
		if n >= 0 {
			word = field.words[n]
			if word.text == field.normalized {
				continue
			}
		}
		if ctx.Err() != nil {
			return tokenQuality{}
		}
		if word.runes-token.runes > token.edits || token.runes-word.runes > token.edits {
			continue
		}
		distance, known := token.distances[word.text]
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
		if !best.matched || distance < best.distance {
			best = tokenQuality{
				kind: MatchTypo, class: 8, fieldIndex: fieldIndex,
				score: i.policy.Scores.RepairBase - float64(distance), distance: distance, matched: true,
				matchedValue: word.text,
			}
		}
	}
	return best
}

func matchName(kind MatchKind) string {
	return [...]string{"exact", "prefix", "word", "word-prefix", "acronym", "substring", "subsequence", "typo"}[kind]
}
