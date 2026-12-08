package search

import (
	"context"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	layoutLatin    = "`qwertyuiop[]asdfghjkl;'zxcvbnm,./~QWERTYUIOP{}ASDFGHJKL:\"ZXCVBNM<>?!@#$%^&*()"
	layoutCyrillic = "ёйцукенгшщзхъфывапролджэячсмитьбю.ЁЙЦУКЕНГШЩЗХЪФЫВАПРОЛДЖЭЯЧСМИТЬБЮ,!\"№;%:?*()"
)

var layoutRussianRunes = []rune(layoutCyrillic)

// convertLayout maps one coherent standard EN/RU physical-key spelling, not transliteration.
func convertLayout(value string) (string, bool) {
	direction := 0
	for _, r := range value {
		if !unicode.IsLetter(r) {
			continue
		}
		current := 0
		if strings.ContainsRune(layoutLatin, r) {
			current = 1
		} else if strings.ContainsRune(layoutCyrillic, r) {
			current = 2
		}
		if current == 0 || direction != 0 && direction != current {
			return "", false
		}
		direction = current
	}
	if direction == 0 {
		return "", false
	}
	source, target := layoutLatin, layoutCyrillic
	if direction == 2 {
		source, target = target, source
	}
	var out strings.Builder
	out.Grow(len(value))
	for _, r := range value {
		position := strings.IndexRune(source, r)
		if position >= 0 {
			if direction == 1 {
				r = layoutRussianRunes[position]
			} else {
				position = utf8.RuneCountInString(source[:position])
				r = rune(target[position])
			}
		}
		out.WriteRune(r)
	}
	return out.String(), true
}

func layoutURL(query string) bool {
	parsed, err := url.Parse(query)
	if err == nil && parsed.Scheme != "" && (parsed.Host != "" || parsed.Opaque != "") {
		return true
	}
	parsed, err = url.Parse("https://" + query)
	return err == nil && parsed.Host != "" && !strings.ContainsAny(query, " \t\r\n") &&
		(strings.Contains(parsed.Hostname(), ".") || parsed.Hostname() == "localhost")
}

func (i *Index) layoutMatches(
	ctx context.Context, query string, useUsage, trace bool, eligible func(Record) bool,
) worstHeap {
	if layoutURL(query) {
		return nil
	}
	converted, ok := convertLayout(query)
	if !ok {
		return nil
	}
	full, distinct, tokens := i.prepareQuery(converted)
	if len(tokens) == 0 {
		return nil
	}
	scratch := scoreScratch{
		matrix: make([]tokenQuality, len(tokens)*i.maxFields), chosen: make([]tokenQuality, len(tokens)),
		strongOnly: true,
	}
	matches := make(worstHeap, 0, min(len(i.records), i.policy.ResultLimit))
	for n := range i.records {
		if ctx.Err() != nil {
			return nil
		}
		item := &i.records[n]
		if eligible != nil && !eligible(item.record) {
			continue
		}
		q, evidence, found := i.scoreRecord(ctx, item, full, distinct, tokens, &scratch, trace)
		if found {
			matches.offer(candidate{
				item: item, quality: q, usage: useUsage, textMatch: true, evidence: evidence,
				ranges: scratch.ranges, layout: true, fallback: true,
			}, i.policy.ResultLimit)
		}
	}
	return matches
}

func fallbackTier(match candidate) int {
	if match.layout {
		return 0
	}
	switch match.quality.class {
	case 6:
		return 1
	case 8:
		return 2
	default:
		return 3
	}
}

func repairKind(match candidate) string {
	if match.alias != NoAliasMatch {
		return ""
	}
	if match.layout {
		return "layout"
	}
	if match.quality.class == 8 {
		return "typo"
	}
	return ""
}

// Both inputs are independently capped; their union contains the final distinct top-K.
func mergeLayout(literal, corrected worstHeap, limit int) worstHeap {
	if len(corrected) == 0 {
		return literal
	}
	matches := append(literal, corrected...)
	sortCandidates(matches)
	type identity struct{ provider, local, ui string }
	seen := make(map[identity]struct{}, min(len(matches), limit))
	out := matches[:0]
	for _, match := range matches {
		key := identity{match.item.record.ProviderID, match.item.record.DisplayID, match.item.record.ID}
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, match)
		if len(out) == limit {
			break
		}
	}
	return out
}
