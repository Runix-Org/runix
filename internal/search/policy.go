package search

import (
	"strings"

	"golang.org/x/text/unicode/norm"
)

// MatchKind identifies textual quality independently of provider metadata.
type MatchKind uint8

const (
	MatchExact MatchKind = iota
	MatchPrefix
	MatchWord
	MatchWordPrefix
	MatchAcronym
	MatchSubstring
	MatchSubsequence
	MatchTypo
)

// MatchOperations is the set of operations allowed on one semantic field kind.
type MatchOperations uint16

func operations(kinds ...MatchKind) MatchOperations {
	var value MatchOperations
	for _, kind := range kinds {
		value |= 1 << kind
	}
	return value
}

func (m MatchOperations) allows(kind MatchKind) bool { return m&(1<<kind) != 0 }

// FieldPolicy declares both a semantic field's priority and its permitted operations.
type FieldPolicy struct {
	Kind                   FieldKind
	Operations             MatchOperations
	MinRunes, WordMinRunes int
}

// TypoThreshold assigns an edit budget starting at MinRunes normalized code points.
type TypoThreshold struct{ MinRunes, MaxEdits int }

// TypoPolicy controls whole-word OSA edit matching independently of subsequences.
type TypoPolicy struct {
	Enabled    bool
	Thresholds [2]TypoThreshold
}

// Policy is copied into an immutable index. Normalize must be a pure function,
// applying the same case/Unicode rules to both indexed values and queries.
// Fields lists semantic priorities; MatchRanks assigns lower values to stronger kinds.
// Replace the index to change policy; never mutate a search in progress.
type Policy struct {
	ResultLimit                                       int
	Normalize                                         func(string) string
	Fields                                            [4]FieldPolicy
	MatchRanks                                        [8]int
	ExactNameFirst                                    bool
	AcronymMinRunes, SubstringMinRunes, FuzzyMinRunes int
	FuzzyMinDensity                                   float64
	Typo                                              TypoPolicy
}

// DefaultPolicy returns independently owned product tuning, without global knobs.
func DefaultPolicy() Policy {
	semantic := operations(MatchExact, MatchWord, MatchWordPrefix)
	return Policy{
		ResultLimit: 200, Normalize: normalize,
		Fields: [4]FieldPolicy{
			{Kind: FieldName, Operations: operations(MatchExact, MatchPrefix, MatchWord, MatchWordPrefix,
				MatchAcronym, MatchSubstring, MatchSubsequence, MatchTypo), MinRunes: 1, WordMinRunes: 1},
			{Kind: FieldGenericName, Operations: semantic, MinRunes: 2, WordMinRunes: 3},
			{Kind: FieldKeyword, Operations: semantic, MinRunes: 2, WordMinRunes: 3},
			{Kind: FieldComment, Operations: operations(MatchWord, MatchWordPrefix), MinRunes: 3, WordMinRunes: 3},
		},
		// Keep exact words tied with exact values and word prefixes with title prefixes.
		MatchRanks:     [8]int{0, 1, 0, 1, 1, 2, 3, 4},
		ExactNameFirst: true, AcronymMinRunes: 2, SubstringMinRunes: 2, FuzzyMinRunes: 3, FuzzyMinDensity: 0.4,
		Typo: TypoPolicy{Enabled: true, Thresholds: [2]TypoThreshold{
			{MinRunes: 4, MaxEdits: 1}, {MinRunes: 8, MaxEdits: 2},
		}},
	}
}

func normalize(value string) string { return norm.NFC.String(strings.ToLower(originalValue(value))) }

func originalValue(value string) string {
	return norm.NFC.String(strings.Join(strings.Fields(value), " "))
}

func (p Policy) fieldPolicy(kind FieldKind) (int, FieldPolicy) {
	for rank, entry := range p.Fields {
		if entry.Kind == kind {
			return rank, entry
		}
	}
	return len(p.Fields), FieldPolicy{}
}

func (p Policy) matchRank(kind MatchKind) int { return p.MatchRanks[kind] }

func (p TypoPolicy) budget(runes int) int {
	if !p.Enabled {
		return 0
	}
	budget, threshold := 0, -1
	for _, entry := range p.Thresholds {
		if runes >= entry.MinRunes && entry.MinRunes >= threshold {
			budget, threshold = entry.MaxEdits, entry.MinRunes
		}
	}
	return budget
}
