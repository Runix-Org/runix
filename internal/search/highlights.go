package search

import (
	"cmp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// textMap keeps one original UTF-16 span per normalized rune. A normalization
// segment is indivisible: changing a starter's weight also changes its marks.
type textMap struct {
	text  string
	spans []TextRange
}

type titleMap struct {
	original, normalized textMap
}

func mapTitle(text string, normalize func(string) string) *titleMap {
	if !utf8.ValidString(text) {
		return nil
	}
	original := mapText(text, false)
	normalized := mapText(text, true)
	if original.text != originalValue(text) || normalized.text != normalize(text) {
		return nil
	}
	return &titleMap{original: original, normalized: normalized}
}

func mapText(text string, lower bool) textMap {
	var result textMap
	var output strings.Builder
	var iterator norm.Iter
	iterator.InitString(norm.NFC, text)
	units := 0
	var space TextRange
	pendingSpace := false
	for !iterator.Done() {
		start := iterator.Pos()
		segment := string(iterator.Next())
		end := iterator.Pos()
		if end <= start {
			return textMap{}
		}
		span := TextRange{Start: units}
		for _, r := range text[start:end] {
			units += utf16Width(r)
		}
		span.End = units
		if lower {
			segment = norm.NFC.String(strings.ToLower(segment))
		}
		for _, r := range segment {
			if unicode.IsSpace(r) {
				if !pendingSpace {
					space = span
				} else {
					space.End = span.End
				}
				pendingSpace = true
				continue
			}
			if pendingSpace && output.Len() > 0 {
				output.WriteByte(' ')
				result.spans = append(result.spans, space)
			}
			pendingSpace = false
			output.WriteRune(r)
			result.spans = append(result.spans, span)
		}
	}
	result.text = output.String()
	return result
}

func utf16Width(r rune) int {
	if r > 0xffff {
		return 2
	}
	return 1
}

func appendMapped(out []TextRange, mapping textMap, start, count int) []TextRange {
	if start < 0 || count <= 0 || start+count > len(mapping.spans) {
		return out
	}
	return append(out, TextRange{Start: mapping.spans[start].Start, End: mapping.spans[start+count-1].End})
}

func appendTokenRanges(out []TextRange, field *indexedField, value tokenQuality, token queryToken) []TextRange {
	mapping := field.titleMap
	if mapping == nil || value.kind == MatchTypo {
		return out
	}
	switch value.kind {
	case MatchExact, MatchPrefix:
		return appendMapped(out, mapping.normalized, 0, token.runes)
	case MatchSubstring:
		return appendMapped(out, mapping.normalized,
			utf8.RuneCountInString(field.normalized[:value.position]), token.runes)
	case MatchWord, MatchWordPrefix:
		start := field.words[value.position].start
		if start >= len(mapping.original.spans) {
			return out
		}
		originalStart := mapping.original.spans[start].Start
		for n, span := range mapping.normalized.spans {
			if span.Start == originalStart {
				return appendMapped(out, mapping.normalized, n, token.runes)
			}
		}
	case MatchAcronym:
		for _, word := range field.words[:min(token.runes, len(field.words))] {
			out = appendMapped(out, mapping.original, word.start, 1)
		}
	case MatchSubsequence:
		// Upstream v0.1.3 returns UTF-8 byte positions, not rune or QString indexes.
		next := 0
		position := 0
		for offset := range field.original {
			if next == len(value.indexes) {
				break
			}
			if offset == value.indexes[next] {
				out = appendMapped(out, mapping.original, position, 1)
				next++
			}
			position++
		}
	}
	return out
}

func mergeRanges(ranges []TextRange) []TextRange {
	slices.SortFunc(ranges, func(a, b TextRange) int {
		if order := cmp.Compare(a.Start, b.Start); order != 0 {
			return order
		}
		return cmp.Compare(a.End, b.End)
	})
	count := 0
	for _, span := range ranges {
		if count > 0 && span.Start <= ranges[count-1].End {
			ranges[count-1].End = max(ranges[count-1].End, span.End)
		} else {
			ranges[count] = span
			count++
		}
	}
	return ranges[:count]
}
