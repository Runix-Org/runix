package usage

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/cases"
	"golang.org/x/text/language"
	"golang.org/x/text/unicode/norm"
)

// MaxAliasCodePoints is the maximum number of code points in a normalized alias.
const MaxAliasCodePoints = 64

// Alias contains normalized display text and its canonical comparison key.
type Alias struct {
	Text string
	Key  string
}

// NormalizeAlias validates and normalizes a saved alias.
func NormalizeAlias(input string) (Alias, error) {
	if !utf8.ValidString(input) {
		return Alias{}, errors.New("alias is not valid UTF-8")
	}
	if err := rejectIgnorables(input); err != nil {
		return Alias{}, err
	}
	text := norm.NFC.String(collapseAliasSpaces(input))
	if text == "" {
		return Alias{}, errors.New("alias is empty")
	}
	if err := validateAliasRunes(text); err != nil {
		return Alias{}, err
	}
	lower := norm.NFC.String(cases.Lower(language.Und).String(text))
	if utf8.RuneCountInString(lower) > MaxAliasCodePoints {
		return Alias{}, errors.New("alias is too long")
	}
	if err := validateAliasRunes(lower); err != nil {
		return Alias{}, err
	}
	key := norm.NFC.String(cases.Fold().String(lower))
	return Alias{Text: lower, Key: key}, nil
}

// NormalizeAliasQuery applies saved-alias normalization without changing input.
// Invalid and empty queries have no alias match.
func NormalizeAliasQuery(input string) (Alias, bool) {
	alias, err := NormalizeAlias(input)
	return alias, err == nil
}

func collapseAliasSpaces(input string) string {
	start, end := 0, len(input)
	for start < end && input[start] == ' ' {
		start++
	}
	for end > start && input[end-1] == ' ' {
		end--
	}
	collapsed := start != 0 || end != len(input)
	for i := start + 1; i < end && !collapsed; i++ {
		collapsed = input[i] == ' ' && input[i-1] == ' '
	}
	if !collapsed {
		return input
	}
	var builder strings.Builder
	builder.Grow(end - start)
	space := false
	for _, r := range input[start:end] {
		if r == ' ' {
			if !space {
				builder.WriteByte(' ')
			}
			space = true
			continue
		}
		space = false
		builder.WriteRune(r)
	}
	return builder.String()
}

func rejectIgnorables(text string) error {
	for _, r := range text {
		if isDefaultIgnorable(r) {
			return errors.New("alias contains a disallowed invisible character")
		}
	}
	return nil
}

func validateAliasRunes(text string) error {
	eligibleMarks := false
	for _, r := range text {
		if isDefaultIgnorable(r) {
			return errors.New("alias contains a disallowed invisible character")
		}
		switch {
		case r == ' ':
			eligibleMarks = false
		case unicode.IsLetter(r):
			eligibleMarks = true
		case unicode.IsDigit(r):
			eligibleMarks = false
		case unicode.IsMark(r):
			if !eligibleMarks {
				return errors.New("alias contains a disallowed combining mark")
			}
		default:
			return errors.New("alias contains a disallowed character")
		}
	}
	return nil
}

func isDefaultIgnorable(r rune) bool {
	return unicode.Is(unicode.Cf, r) ||
		unicode.Is(unicode.Properties["Other_Default_Ignorable_Code_Point"], r) ||
		unicode.Is(unicode.Properties["Variation_Selector"], r)
}
