package search

import (
	"context"
	"testing"

	"github.com/stretchr/testify/suite"
)

type layoutSuite struct{ suite.Suite }

func TestLayoutSuite(t *testing.T) { suite.Run(t, new(layoutSuite)) }

func (s *layoutSuite) TestPhysicalKeysAndConservativeScripts() {
	for _, pair := range [][2]string{
		{"ашкуащч", "firefox"},
		{"сфдс", "calc"},
		{"rfkmrekznjh", "калькулятор"},
		{"Firefox", "Ашкуащч"},
		{"[Ghbdtn]", "хПриветъ"},
		{"ЖЮЁ", ":>~"},
		{"/fire.fox", ".ашкуюащч"},
		{"  ghbdtn  ", "  привет  "},
		{"@Fire#", "\"Ашку№"},
		{"\"Ашку№", "@Fire#"},
	} {
		s.Run(pair[0], func() {
			got, ok := convertLayout(pair[0])
			s.True(ok)
			s.Equal(pair[1], got)
		})
	}
	for _, query := range []string{"", "123", "fireфокс", "café", "日本語"} {
		_, ok := convertLayout(query)
		s.False(ok, query)
	}
}

func (s *layoutSuite) TestStrongRepairsAndChosenHighlights() {
	index := NewIndex([]Record{
		{ID: "firefox", Title: "Firefox"},
		{ID: "calc", Title: "Calc"},
		{ID: "ru", Title: "Калькулятор"},
	}, DefaultPolicy())
	for _, pair := range [][2]string{{"ашкуащч", "firefox"}, {"сфдс", "calc"}, {"rfkmrekznjh", "ru"}} {
		s.Run(pair[0], func() {
			rows, explanations := index.Explain(context.Background(), pair[0], "", Personalization{
				QueryStrength: func(Record) float64 { return 100 },
			}, nil)
			s.Require().NotEmpty(rows)
			s.Equal(pair[1], rows[0].ID)
			s.True(rows[0].Repair)
			s.Equal("layout", rows[0].RepairKind)
			s.Equal("layout", explanations[0].RepairKind)
			s.True(explanations[0].Repair)
			s.Zero(explanations[0].QueryBonus)
			s.Zero(explanations[0].EffectiveQ)
			s.Equal([]TextRange{{Start: 0, End: len([]rune(rows[0].Title))}}, rows[0].TitleRanges)
			s.Equal("R3", explanations[0].Class)
		})
	}
}

func (s *layoutSuite) TestLiteralGatePrecedesLimitAndAliasCorrection() {
	policy := DefaultPolicy()
	policy.ResultLimit = 1
	for _, field := range []Field{
		{Kind: FieldName, Value: "ашкуащч"},
		{Kind: FieldName, Value: "ашкуащч tools"},
		{Kind: FieldKeyword, Value: "ашкуащч"},
	} {
		index := NewIndex([]Record{
			{ID: "repair", Title: "Firefox"},
			{ID: "literal", Title: "Other", Fields: []Field{field}},
		}, policy)
		s.Equal([]string{"literal"}, recordIDs(index.Search(context.Background(), "ашкуащч")))
	}
	index := NewIndex([]Record{{ID: "repair", Title: "Firefox"}, {ID: "alias", Title: "Other"}}, policy)
	aliases := func(record Record) (Alias, bool) {
		return Alias{Key: "ашкуащч more", Length: 12}, record.ID == "alias"
	}
	rows := index.SearchWithAliases(context.Background(), "ашкуащч", "ашкуащч", Personalization{}, aliases)
	s.Require().Len(rows, 1)
	s.Equal("alias", rows[0].ID)
	s.False(rows[0].Repair)
	aliasOnly := NewIndex([]Record{{ID: "alias", Title: "Other"}}, policy)
	s.Empty(aliasOnly.SearchWithAliases(context.Background(), "ашкуащч", "ашкуащч", Personalization{},
		func(Record) (Alias, bool) { return Alias{Key: "firefox", Length: 7}, true }))
}

func (s *layoutSuite) TestOnlyCompleteStrongCorrectedEvidence() {
	index := NewIndex([]Record{
		{ID: "mixed", Title: "Firefox", Fields: []Field{
			{Kind: FieldName, Value: "Firefox"}, {Kind: FieldKeyword, Value: "browser"},
		}},
		{ID: "partial", Title: "Firefox"},
		{ID: "comment", Title: "Other", Fields: []Field{{Kind: FieldComment, Value: "firefox browser"}}},
		{ID: "substring", Title: "xfirefoxz browser"},
		{ID: "fuzzy", Title: "Fiireefoox browser"},
		{ID: "typo", Title: "Firefoz browser"},
	}, DefaultPolicy())
	s.Equal([]string{"mixed"}, recordIDs(index.Search(context.Background(), "ашкуащч икщцыук")))
	s.Equal([]string{"mixed"}, recordIDs(index.Search(context.Background(), "икщцыук ашкуащч ашкуащч")))
	s.Empty(index.Search(context.Background(), "ашкуащч икщцыук ьшыыштп"))
}

func (s *layoutSuite) TestFallbackOrderAndIdentityDeduplication() {
	index := NewIndex([]Record{
		{ID: "description", Title: "Other", Fields: []Field{{Kind: FieldComment, Value: "ашкуащч"}}},
		{ID: "typo", Title: "ашкуащц"},
		{ID: "weak", Title: "xашкуащчz"},
		{ID: "both", Title: "Firefox", Fields: []Field{
			{Kind: FieldName, Value: "Firefox"}, {Kind: FieldName, Value: "xашкуащчz"},
		}},
	}, DefaultPolicy())
	rows := index.Search(context.Background(), "ашкуащч")
	s.Equal([]string{"both", "weak", "typo", "description"}, recordIDs(rows))
	s.Equal("layout", rows[0].RepairKind)
	s.Equal("typo", rows[2].RepairKind)
	s.True(rows[2].Repair)
	s.False(rows[3].Repair)
	policy := DefaultPolicy()
	policy.ResultLimit = 2
	s.Equal([]string{"both", "weak"}, recordIDs(NewIndex([]Record{
		{ID: "description", Title: "Other", Fields: []Field{{Kind: FieldComment, Value: "ашкуащч"}}},
		{ID: "typo", Title: "ашкуащц"},
		{ID: "weak", Title: "xашкуащчz"},
		{ID: "both", Title: "Firefox"},
	}, policy).Search(context.Background(), "ашкуащч")))
}

func (s *layoutSuite) TestURLAndExplicitIntentExclusions() {
	for _, query := range []string{"https://firefox.test", "mailto:firefox@example.test", "firefox.test/path"} {
		converted, ok := convertLayout(query)
		s.Require().True(ok)
		index := NewIndex([]Record{{ID: "url", Title: converted}}, DefaultPolicy())
		s.Empty(index.Search(context.Background(), query), query)
	}
	index := NewIndex([]Record{{ID: "firefox", Title: "Firefox"}}, DefaultPolicy())
	s.Empty(index.SearchWithUsage(context.Background(), "ашкуащч", Personalization{DisableLayout: true}))
	calls := 0
	gate := Personalization{LayoutAllowed: func(_ context.Context, query string) bool {
		calls++
		s.Equal("АШКУАЩЧ", query)
		return false
	}}
	s.Empty(index.SearchWithUsage(context.Background(), "АШКУАЩЧ", gate))
	s.Equal(1, calls)
	index.SearchWithUsage(context.Background(), "firefox", gate)
	index.SearchWithUsage(context.Background(), "zzzzqqqq", gate)
	s.Equal(1, calls, "native intent is checked only when corrected candidates exist")
	policy := DefaultPolicy()
	policy.LayoutEnabled = false
	s.Empty(NewIndex([]Record{{ID: "firefox", Title: "Firefox"}}, policy).Search(context.Background(), "ашкуащч"))
}

func (s *layoutSuite) TestCancellationDuringCorrectionNeverPublishes() {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	policy := DefaultPolicy()
	base := policy.Normalize
	policy.Normalize = func(value string) string {
		if value == "firefox" {
			cancel()
		}
		return base(value)
	}
	index := NewIndex([]Record{{ID: "firefox", Title: "Firefox"}}, policy)
	s.Empty(index.Search(ctx, "ашкуащч"))
	s.ErrorIs(ctx.Err(), context.Canceled)
}
