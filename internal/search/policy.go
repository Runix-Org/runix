package search

import (
	"strings"

	"golang.org/x/text/unicode/norm"

	"runix/internal/querykey"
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

// TextScores keeps every bounded relevance scale in the immutable policy.
type TextScores struct {
	ExactName, LeadingWord, Word, Prefix, WordPrefix, Acronym                   float64
	SemanticExact, SemanticWord, SemanticPrefix, SubtitlePenalty                float64
	Substring, SubsequenceBase, DensityWeight, ContinuityWeight, BoundaryWeight float64
	CommentWord, CommentPrefix, RepairBase, OrderBonus                          float64
}

// Policy is copied into an immutable index. Normalize must be a pure function,
// applying the same case/Unicode rules to both indexed values and queries.
// Fields lists semantic priorities; Scores owns within-class text quality.
// Replace the index to change policy; never mutate a search in progress.
type Policy struct {
	ResultLimit                                       int
	Normalize                                         func(string) string
	Fields                                            [5]FieldPolicy
	Scores                                            TextScores
	AcronymMinRunes, SubstringMinRunes, FuzzyMinRunes int
	FuzzyMinDensity                                   float64
	Typo                                              TypoPolicy
	LayoutEnabled                                     bool
}

// DefaultPolicy returns independently owned product tuning, without global knobs.
func DefaultPolicy() Policy {
	semantic := operations(MatchExact, MatchWord, MatchWordPrefix)
	return Policy{
		ResultLimit: 200, Normalize: normalize, LayoutEnabled: true,
		Fields: [5]FieldPolicy{
			{Kind: FieldName, Operations: operations(MatchExact, MatchPrefix, MatchWord, MatchWordPrefix,
				MatchAcronym, MatchSubstring, MatchSubsequence, MatchTypo), MinRunes: 1, WordMinRunes: 1},
			{Kind: FieldGenericName, Operations: semantic, MinRunes: 2, WordMinRunes: 3},
			{Kind: FieldKeyword, Operations: semantic, MinRunes: 2, WordMinRunes: 3},
			{Kind: FieldSubtitle, Operations: semantic, MinRunes: 2, WordMinRunes: 3},
			{Kind: FieldComment, Operations: operations(MatchWord, MatchWordPrefix), MinRunes: 3, WordMinRunes: 3},
		},
		Scores: TextScores{
			ExactName: 100, LeadingWord: 100, Word: 97, Prefix: 94, WordPrefix: 91, Acronym: 88,
			SemanticExact: 100, SemanticWord: 97, SemanticPrefix: 91, SubtitlePenalty: 0.01,
			Substring: 90, SubsequenceBase: 60, DensityWeight: 20, ContinuityWeight: 5, BoundaryWeight: 4,
			CommentWord: 90, CommentPrefix: 84, RepairBase: 80, OrderBonus: 1,
		},
		AcronymMinRunes: 2, SubstringMinRunes: 2, FuzzyMinRunes: 3, FuzzyMinDensity: 0.4,
		Typo: TypoPolicy{Enabled: true, Thresholds: [2]TypoThreshold{
			{MinRunes: 4, MaxEdits: 1}, {MinRunes: 8, MaxEdits: 2},
		}},
	}
}

func normalize(value string) string { return querykey.Normalize(value) }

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
