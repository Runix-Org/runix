package search

import (
	"context"
	"strings"
	"testing"

	"runix/internal/frecency"

	"github.com/stretchr/testify/suite"
)

type TypoSuite struct {
	suite.Suite
}

func TestTypoSuite(t *testing.T) {
	suite.Run(t, new(TypoSuite))
}

func (s *TypoSuite) TestEditsUnicodeAndBoundaries() {
	cases := []struct {
		name, word, query string
		matches           bool
	}{
		{"transposition", "Firefox", "firefxo", true},
		{"Firefox transposition", "Firefox", "friefox", true},
		{"Firefox substitution", "Firefox", "firwfox", true},
		{"Obsidian transposition", "Obsidian", "obsid" + "ain", true},
		{"full punctuated title", "ABCD-EFGH", "abxd-efgh", true},
		{"insertion", "Firefox", "firefoxx", true},
		{"deletion", "Firefox", "firefx", true},
		{"substitution", "Firefox", "firefax", true},
		{"three runes", "abc", "axc", false},
		{"four runes", "abcd", "abxd", true},
		{"seven one edit", "abcdefg", "abcdexg", true},
		{"seven two edits", "abcdefg", "abxdexg", false},
		{"eight two edits", "abcdefgh", "abxdexgh", true},
		{"eight three edits", "abcdefgh", "abxdexxh", false},
		{"Cyrillic transposition", "Браузер", "браузре", true},
		{"Cyrillic three runes", "кот", "кит", false},
		{"Cyrillic four runes", "крот", "крат", true},
		{"canonical Unicode", "Caféteria", "cafe\u0301terxa", true},
		{"unrelated", "Firefox", "zxqwvbn", false},
		{"whole word only", "Firefox", "firz", false},
		{"word length pruning", "abcd", "abxcd", true},
	}
	for _, tc := range cases {
		s.Run(tc.name, func() {
			index := NewIndex([]Record{
				{ID: "target", Fields: []Field{{Kind: FieldName, Value: tc.word}}},
			}, DefaultPolicy())
			got := recordIDs(index.Search(context.Background(), tc.query))
			if tc.matches {
				s.Equal([]string{"target"}, got)
			} else {
				s.Empty(got)
			}
		})
	}
}

func (s *TypoSuite) TestMixedTokensWordBoundariesAndLongMetadata() {
	index := NewIndex([]Record{
		{ID: "mixed", Fields: []Field{
			{Kind: FieldName, Value: "Firefox"}, {Kind: FieldKeyword, Value: "private browser"},
		}},
		{ID: "missing", Fields: []Field{{Kind: FieldName, Value: "Firefox"}}},
		{ID: "split", Fields: []Field{{Kind: FieldName, Value: "fire"}, {Kind: FieldName, Value: "fox"}}},
		{ID: "long", Fields: []Field{{Kind: FieldComment, Value: strings.Repeat("unrelated ", 2048) + "Firefox"}}},
	}, DefaultPolicy())
	s.Equal([]string{"mixed"}, recordIDs(index.Search(context.Background(), "private firefxo")))
	s.ElementsMatch([]string{"mixed", "missing"}, recordIDs(index.Search(context.Background(), "firefxo")))
	s.Empty(index.Search(context.Background(), "private firefxo absent"))
}

func (s *TypoSuite) TestMixedLiteralAndTypoTokensRemainIndependentAndReordered() {
	index := NewIndex([]Record{{ID: "mixed", Title: "ignored", Fields: []Field{
		{Kind: FieldName, Value: "Firefox"}, {Kind: FieldComment, Value: "private"},
	}}}, DefaultPolicy())
	rows, explanations := index.Explain(context.Background(), "private firefxo", "", Personalization{}, nil)
	s.Equal([]string{"mixed"}, recordIDs(rows))
	s.Require().Len(explanations, 1)
	s.True(explanations[0].Repair)
	s.Equal(1, explanations[0].EditDistance)
	rows = index.Search(context.Background(), "firefxo private firefxo")
	s.Equal([]string{"mixed"}, recordIDs(rows))
}

func (s *TypoSuite) TestPolicyOverridesAndSnapshot() {
	records := []Record{{ID: "target", Fields: []Field{{Kind: FieldName, Value: "abcd"}}}}
	policy := DefaultPolicy()
	policy.Typo.Thresholds = [2]TypoThreshold{{MinRunes: 3, MaxEdits: 2}, {MinRunes: 4, MaxEdits: 2}}
	index := NewIndex(records, policy)
	policy.Typo.Enabled = false
	s.Equal([]string{"target"}, recordIDs(index.Search(context.Background(), "abx")))
	s.Equal([]string{"target"}, recordIDs(index.Search(context.Background(), "axyd")))
	s.Empty(NewIndex(records, policy).Search(context.Background(), "axyd"))
	policy.Typo.Enabled = true
	policy.Typo.Thresholds = [2]TypoThreshold{{MinRunes: 5, MaxEdits: 1}, {MinRunes: 8, MaxEdits: 2}}
	s.Empty(NewIndex(records, policy).Search(context.Background(), "abxd"))
}

func (s *TypoSuite) TestTypoBeforeCommentAndStableProductTiesBeforeLimit() {
	records := []Record{
		{ID: "popular-typo", Title: "Firefox"},
		{ID: "ordinary", Title: "Other", Fields: []Field{{Kind: FieldComment, Value: "firefxo"}}},
		{ID: "subsequence", Title: "Other", Fields: []Field{{Kind: FieldComment, Value: "f-i-r-e-f-x-o"}}},
		{ID: "a", Title: "Firefox"},
		{ID: "z", Title: "Firefox"},
	}
	personalization := Personalization{}
	policy := DefaultPolicy()
	index := NewIndex(records, policy)
	for range 3 {
		s.Equal([]string{"a", "popular-typo", "z", "ordinary"},
			recordIDs(index.SearchWithUsage(context.Background(), "firefxo", personalization)))
	}
	policy.ResultLimit = 1
	s.Equal([]string{"a"}, recordIDs(NewIndex(records, policy).SearchWithUsage(
		context.Background(), "firefxo", personalization)))
}

func (s *TypoSuite) TestTypoFieldThenDistanceQuality() {
	index := NewIndex([]Record{
		{ID: "two", Fields: []Field{{Kind: FieldName, Value: "abcdefgh"}}},
		{ID: "one", Fields: []Field{{Kind: FieldName, Value: "abxdxfzh"}}},
		{ID: "keyword", Fields: []Field{{Kind: FieldKeyword, Value: "abxdxfzh"}}},
	}, DefaultPolicy())
	s.Equal([]string{"one", "two"}, recordIDs(index.SearchWithUsage(
		context.Background(), "abxdxfgh", Personalization{})))
}

func (s *TypoSuite) TestTitleOnlyTypoFallbackRequiresNoStrongLiteralAnywhere() {
	index := NewIndex([]Record{
		{ID: "firefox", Title: "ignored", Fields: []Field{{Kind: FieldName, Value: "Firefox"}}},
		{ID: "obsidian", Title: "ignored", Fields: []Field{
			{Kind: FieldName, Value: "Obsidian"}, {Kind: FieldName, Value: "Markdown vault"},
		}},
	}, DefaultPolicy())
	s.Equal([]string{"firefox"}, recordIDs(index.Search(context.Background(), "friefox")))
	s.Equal([]string{"obsidian"}, recordIDs(index.Search(context.Background(), "obsid"+"ain")))

	metadataOnly := NewIndex([]Record{{
		ID: "metadata", Title: "ignored",
		Fields: []Field{{Kind: FieldComment, Value: "Firefox"}},
	}}, DefaultPolicy())
	s.Empty(metadataOnly.Search(context.Background(), "friefox"))

	strongLiteral := NewIndex([]Record{
		{ID: "literal", Title: "ignored", Fields: []Field{{Kind: FieldName, Value: "friefox"}}},
		{ID: "typo", Title: "Firefox"},
	}, DefaultPolicy())
	s.Equal([]string{"literal"}, recordIDs(strongLiteral.Search(context.Background(), "friefox")))
}

func (s *TypoSuite) TestTypoMatchingUsesOnlyTitleNamesAndKeepsEvidence() {
	index := NewIndex([]Record{
		{ID: "comment", Title: "ignored", Fields: []Field{{Kind: FieldComment, Value: "Firefox"}}},
		{ID: "keyword", Title: "ignored", Fields: []Field{{Kind: FieldKeyword, Value: "Firefox"}}},
		{ID: "generic", Title: "ignored", Fields: []Field{{Kind: FieldGenericName, Value: "Firefox"}}},
		{ID: "subtitle", Title: "ignored", Fields: []Field{{Kind: FieldSubtitle, Value: "Firefox"}}},
		{ID: "id", Title: "ignored", ProviderID: "firefox", DisplayID: "Firefox"},
		{ID: "punctuation", Title: "ignored", Fields: []Field{{Kind: FieldName, Value: "Firefox — Web Browser"}}},
	}, DefaultPolicy())
	s.Equal([]string{"punctuation"}, recordIDs(index.Search(context.Background(), "friefox")))
	rows, explanations := index.Explain(context.Background(), "friefox web", "", Personalization{}, nil)
	s.Equal([]string{"punctuation"}, recordIDs(rows))
	s.Require().Len(explanations, 1)
	s.True(explanations[0].Repair)
	s.Equal(1, explanations[0].EditDistance)
	s.Equal("used", explanations[0].Fallback)
	s.Require().Len(explanations[0].Tokens, 2)
	s.Equal("firefox", explanations[0].Tokens[0].MatchedValue)
	s.Equal(FieldName, explanations[0].Tokens[0].Field)
}

func (s *TypoSuite) TestLiteralKeywordSuppressesTypoAndStrictAliasWinsWithoutRepair() {
	policy := DefaultPolicy()
	policy.ResultLimit = 1
	index := NewIndex([]Record{
		{ID: "typo", Title: "Firefox"},
		{ID: "keyword", Title: "ignored", Fields: []Field{{Kind: FieldKeyword, Value: "friefox"}}},
	}, policy)
	rows := index.Search(context.Background(), "friefox")
	s.Equal([]string{"keyword"}, recordIDs(rows))
	aliases := func(r Record) (Alias, bool) { return Alias{Key: "friefox", Length: 7}, r.ID == "typo" }
	rows = index.SearchWithAliases(context.Background(), "friefox", "friefox", Personalization{}, aliases)
	s.Require().Len(rows, 1)
	s.Equal("typo", rows[0].ID)
	s.Equal(uint8(1), rows[0].RelevanceClass)
	s.False(rows[0].Repair)
	aliasOnly := NewIndex([]Record{{ID: "alias", Title: "Other"}}, policy)
	s.Empty(aliasOnly.SearchWithAliases(context.Background(), "friefox", "friefox", Personalization{},
		func(Record) (Alias, bool) { return Alias{Key: "firefox", Length: 7}, true }))
}

func (s *TypoSuite) TestScopedSearchFiltersAliasesAndCorrectionAdmission() {
	index := NewIndex([]Record{
		{ID: "desktop-typo", ProviderID: "desktop", Title: "Firefox"},
		{ID: "desktop-alias", ProviderID: "desktop", Title: "Other"},
		{
			ID: "runix-literal", ProviderID: "runix", Title: "ignored",
			Fields: []Field{{Kind: FieldName, Value: "friefox"}},
		},
	}, DefaultPolicy())
	aliases := func(r Record) (Alias, bool) {
		return Alias{Key: "browser", Length: 7}, r.ID == "runix-literal" || r.ID == "desktop-alias"
	}
	eligible := func(r Record) bool { return r.ProviderID == "desktop" }
	rows := index.SearchWithAliasesWhere(context.Background(), "friefox", "", Personalization{}, nil, eligible)
	s.Require().Len(rows, 1)
	s.Equal("desktop-typo", rows[0].ID)
	s.True(rows[0].Repair)
	rows = index.SearchWithAliasesWhere(
		context.Background(), "browser", "browser", Personalization{}, aliases, eligible,
	)
	s.Require().Len(rows, 1)
	s.Equal("desktop-alias", rows[0].ID)
	s.Equal(ExactAliasMatch, rows[0].AliasMatch)
}

func (s *TypoSuite) TestFullIdentityIsPreservedAcrossRepairedMatches() {
	index := NewIndex([]Record{
		{ID: "same", ProviderID: "a", DisplayID: "x", Title: "abxdxfzh"},
		{ID: "same", ProviderID: "b", DisplayID: "x", Title: "abcdefgh"},
	}, DefaultPolicy())
	got := index.SearchWithUsage(context.Background(), "abxdxfgh", Personalization{})
	s.Require().Len(got, 2)
	s.Equal([]string{"same", "same"}, recordIDs(got))
	s.Equal([]string{"a", "b"}, []string{got[0].ProviderID, got[1].ProviderID})
}

func (s *TypoSuite) TestTypoDoesNotUseQueryPreferenceBonus() {
	index := NewIndex([]Record{{ID: "firefox", Title: "Firefox"}}, DefaultPolicy())
	rows, explanations := index.Explain(context.Background(), "friefox", "", Personalization{
		QueryStrength: func(Record) float64 { return 100 },
	}, nil)
	s.Equal([]string{"firefox"}, recordIDs(rows))
	s.Require().Len(explanations, 1)
	s.True(explanations[0].Repair)
	s.Zero(explanations[0].QueryBonus)
}

func (s *TypoSuite) TestTotalEditsBeforeRemainingTextAndFrecencyOnlyBreaksTextTies() {
	index := NewIndex([]Record{
		{ID: "one", Fields: []Field{
			{Kind: FieldName, Value: "abxdxfzh"}, {Kind: FieldComment, Value: "browser"},
		}},
		{ID: "two", Title: "abcdefgh browser"},
	}, DefaultPolicy())
	rows, explanations := index.Explain(context.Background(), "abxdxfgh browser", "", Personalization{
		Frecency:      map[string]frecency.Value{"two": {Score: 100}},
		QueryStrength: func(Record) float64 { return 100 },
	}, nil)
	s.Equal([]string{"one", "two"}, recordIDs(rows))
	s.Require().Len(explanations, 2)
	s.Equal(1, explanations[0].EditDistance)
	s.Equal(2, explanations[1].EditDistance)
	s.Less(explanations[0].TextScore, explanations[1].TextScore)
	s.Zero(explanations[1].QueryBonus)

	ties := NewIndex([]Record{{ID: "a", Title: "Firefox"}, {ID: "b", Title: "Firefox"}}, DefaultPolicy())
	s.Equal([]string{"b", "a"}, recordIDs(ties.SearchWithUsage(context.Background(), "friefox", Personalization{
		Counts:   map[string]int64{"a": 1000},
		Frecency: map[string]frecency.Value{"b": {Score: 1}},
	})))
}

func (s *TypoSuite) TestLazyIntentVetoRestoresLiteralDescription() {
	index := NewIndex([]Record{{ID: "firefox", Title: "Firefox", Fields: []Field{
		{Kind: FieldName, Value: "Firefox"}, {Kind: FieldComment, Value: "friefox"},
	}}}, DefaultPolicy())
	called := false
	rows, explanations := index.Explain(context.Background(), "friefox", "", Personalization{
		LayoutAllowed: func(_ context.Context, query string) bool {
			called = true
			s.Equal("friefox", query)
			return false
		},
	}, nil)
	s.True(called)
	s.Require().Len(rows, 1)
	s.False(rows[0].Repair)
	s.Equal(uint8(7), rows[0].RelevanceClass)
	s.Require().Len(explanations, 1)
	s.Equal("excluded", explanations[0].Fallback)
	s.Equal(FieldComment, explanations[0].Tokens[0].Field)
}

func (s *TypoSuite) TestRepeatedNamesKeepIndependentFieldsAndOriginalHighlights() {
	index := NewIndex([]Record{
		{ID: "first", Title: "Firefox", Fields: []Field{
			{Kind: FieldName, Value: "Firefox"}, {Kind: FieldComment, Value: "Unrelated"},
		}},
		{ID: "second", Title: "Firefox", Fields: []Field{
			{Kind: FieldComment, Value: "Unrelated"}, {Kind: FieldName, Value: "Firefox"},
		}},
		{ID: "alternative", Title: "Other", Fields: []Field{{Kind: FieldName, Value: "Firefox"}}},
	}, DefaultPolicy())
	rows, explanations := index.Explain(context.Background(), "ffx", "", Personalization{}, nil)
	s.Require().Len(rows, 3)
	for n, row := range rows {
		s.Equal(FieldName, explanations[n].Tokens[0].Field)
		s.Equal("subsequence", explanations[n].Tokens[0].Match)
		if row.ID == "alternative" {
			s.Empty(row.TitleRanges)
		} else {
			s.Equal([]TextRange{{Start: 0, End: 1}, {Start: 4, End: 5}, {Start: 6, End: 7}}, row.TitleRanges)
		}
	}
	s.Empty(index.Search(context.Background(), "zzzz"))
	s.Len(index.Search(context.Background(), "firwfox"), 3)
}
