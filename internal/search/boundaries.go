package search

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// prepareWords keeps original rune positions for future ordered evidence/highlights.
// A mark belongs to its preceding word; separators and emoji never create initials.
func prepareWords(value string, normalize func(string) string, allowAcronym bool) ([]indexedWord, string) {
	var words []indexedWord
	var acronym strings.Builder
	start, startRune, position := -1, 0, 0
	var previous rune
	appendWord := func(end int) {
		text := normalize(value[start:end])
		words = append(words, indexedWord{text: text, runes: utf8.RuneCountInString(text), start: startRune})
	}
	for offset, current := range value {
		letter := unicode.IsLetter(current) || unicode.IsNumber(current)
		mark := unicode.IsMark(current)
		_, size := utf8.DecodeRuneInString(value[offset:])
		next, _ := utf8.DecodeRuneInString(value[offset+size:])
		boundary := start >= 0 && letter && ((unicode.IsLower(previous) && unicode.IsUpper(current)) ||
			(unicode.IsUpper(previous) && unicode.IsUpper(current) && unicode.IsLower(next)))
		if start >= 0 && ((!letter && !mark) || boundary) {
			appendWord(offset)
			start = -1
		}
		if start < 0 && letter {
			start, startRune = offset, position
			if allowAcronym {
				acronym.WriteRune(unicode.ToLower(current))
			}
		}
		if !mark {
			previous = current
		}
		position++
	}
	if start >= 0 {
		appendWord(len(value))
	}
	return words, acronym.String()
}
