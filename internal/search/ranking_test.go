package search

import (
	"context"
	"slices"
	"testing"

	"github.com/stretchr/testify/suite"
	"runix/internal/frecency"
)

type relevanceSuite struct{ suite.Suite }

func TestRelevanceSuite(t *testing.T) { suite.Run(t, new(relevanceSuite)) }

func (s *relevanceSuite) TestClassesAndExplanationsShareRealOrder() {
	records := []Record{
		{ID: "repair", Title: "Coda"},
		{ID: "comment", Title: "Other", Fields: []Field{{Kind: FieldComment, Value: "code"}}},
		{ID: "weak", Title: "xcodez"},
		{ID: "semantic", Title: "Other", Fields: []Field{{Kind: FieldKeyword, Value: "code"}}},
		{ID: "prefix", Title: "Codecs Settings"},
		{ID: "word", Title: "Visual Studio Code"},
		{ID: "leading", Title: "Code Tools"},
		{ID: "exact", Title: "Code"},
		{ID: "alias-prefix", Title: "Other"},
		{ID: "alias", Title: "Other"},
	}
	aliases := func(record Record) (Alias, bool) {
		switch record.ID {
		case "alias":
			return Alias{Key: "code", Length: 4}, true
		case "alias-prefix":
			return Alias{Key: "codes", Length: 5}, true
		default:
			return Alias{}, false
		}
	}
	index := NewIndex(records, DefaultPolicy())
	personalization := Personalization{
		Counts: map[string]int64{"alias": 12, "alias-prefix": 9, "exact": 9000},
		Frecency: map[string]frecency.Value{
			"alias": {Score: 1_000_000}, "alias-prefix": {Score: 1_000_000},
			"exact": {Score: 1_000_000}, "repair": {Score: 1_000_000},
			"semantic": {Score: 1_000_000}, "weak": {Score: 1_000_000},
		},
	}
	normal := index.SearchWithAliases(context.Background(), "code", "code", personalization, aliases)
	explained, evidence := index.Explain(context.Background(), "code", "code", personalization, aliases)
	s.Equal(normal, explained)
	s.Equal([]string{
		"alias", "alias-prefix", "exact", "leading", "word", "prefix", "semantic", "weak", "comment", "repair",
	}, recordIDs(normal))
	s.Require().Len(evidence, len(normal))
	classes := []string{"R1", "R2", "R3", "R4", "R4", "R4", "R5", "R6", "R7", "repair"}
	for n, explanation := range evidence {
		s.Equal(normal[n].ID, explanation.ID)
		s.Equal(classes[n], explanation.Class)
		switch explanation.ID {
		case "exact", "semantic", "weak":
			s.Equal(1_000_000.0, explanation.EffectiveD)
			s.GreaterOrEqual(explanation.FrecencyBonus, 0.0)
			s.Less(explanation.FrecencyBonus, 2.0)
		case "alias", "alias-prefix", "repair":
			s.Zero(explanation.EffectiveD)
			s.Zero(explanation.FrecencyBonus)
		}
		s.Equal(
			explanation.TextScore+explanation.FrecencyBonus+explanation.QueryBonus,
			explanation.FinalScore,
		)
		s.Zero(explanation.QueryBonus)
		switch explanation.ID {
		case "alias":
			s.Equal(int64(12), explanation.LegacyCount)
		case "alias-prefix":
			s.Equal(int64(9), explanation.LegacyCount)
		default:
			s.Zero(explanation.LegacyCount)
		}
	}
	s.Equal(100.0, evidence[3].TextScore)
	s.Equal(97.0, evidence[4].TextScore)
	s.Equal(94.0, evidence[5].TextScore)
	s.Equal(FieldKeyword, evidence[6].Tokens[0].Field)
	s.Equal("code", evidence[6].Tokens[0].Value)
}

func (s *relevanceSuite) TestQueryStrengthIsBoundedAndDoesNotPromoteClasses() {
	records := []Record{
		{ID: "exact", Title: "Code"},
		{ID: "keyword", Title: "Tools", Fields: []Field{{Kind: FieldKeyword, Value: "code"}}},
		{ID: "repair", Title: "Coda"},
		{ID: "unmatched", Title: "Other"},
	}
	strength := func(record Record) float64 {
		if record.ID == "exact" || record.ID == "keyword" || record.ID == "repair" {
			return 100
		}
		return 0
	}
	index := NewIndex(records, DefaultPolicy())
	rows, explanations := index.Explain(context.Background(), "code", "code", Personalization{
		QueryStrength: strength,
	}, func(record Record) (Alias, bool) {
		if record.ID == "keyword" {
			return Alias{Key: "code", Length: 4}, true
		}
		return Alias{}, false
	})
	s.Require().Len(rows, 3)
	byID := make(map[string]Explanation, len(explanations))
	for _, explanation := range explanations {
		byID[explanation.ID] = explanation
	}
	s.Equal("R3", byID["exact"].Class)
	s.Equal(uint8(3), rows[indexOf(rows, "exact")].RelevanceClass)
	s.Equal(uint8(1), rows[indexOf(rows, "keyword")].RelevanceClass)
	s.Equal(uint8(8), rows[indexOf(rows, "repair")].RelevanceClass)
	s.True(rows[indexOf(rows, "repair")].Repair)
	s.Equal(100.0, byID["exact"].EffectiveQ)
	s.Equal(12.0, byID["exact"].QueryBonus)
	s.Zero(byID["keyword"].EffectiveQ)
	s.Zero(byID["keyword"].QueryBonus)
	s.Zero(byID["repair"].EffectiveQ)
	s.Zero(byID["repair"].QueryBonus)
}

func indexOf(records []Record, id string) int {
	for n := range records {
		if records[n].ID == id {
			return n
		}
	}
	return -1
}

func (s *relevanceSuite) TestCompleteAndEvidenceAndMetadataCannotWeakenOrAccumulate() {
	cases := []struct {
		name   string
		fields []Field
		class  string
	}{
		{"all-title", []Field{{Kind: FieldName, Value: "Alpha Beta Tools"}}, "R4"},
		{"cross-field", []Field{{Kind: FieldName, Value: "Alpha"}, {Kind: FieldKeyword, Value: "Beta"}}, "R5"},
		{"necessary-weak", []Field{{Kind: FieldName, Value: "xalphaz"}, {Kind: FieldKeyword, Value: "Beta"}}, "R6"},
		{"necessary-comment", []Field{{Kind: FieldName, Value: "Alpha"}, {Kind: FieldComment, Value: "Beta"}}, "R7"},
		{"better-alternative", []Field{
			{Kind: FieldName, Value: "xalphaz"},
			{Kind: FieldKeyword, Value: "Alpha"},
			{Kind: FieldKeyword, Value: "Beta"},
		}, "R5"},
	}
	for _, tc := range cases {
		s.Run(tc.name, func() {
			record := Record{ID: "item", Title: "Shown", Fields: tc.fields}
			_, before := NewIndex([]Record{record}, DefaultPolicy()).Explain(
				context.Background(), "alpha beta", "", Personalization{}, nil,
			)
			s.Require().Len(before, 1)
			s.Equal(tc.class, before[0].Class)
			record.Fields = append(slices.Clone(record.Fields), Field{Kind: FieldComment, Value: "alpha beta"})
			record.Fields = append(record.Fields, tc.fields...)
			_, after := NewIndex([]Record{record}, DefaultPolicy()).Explain(
				context.Background(), "alpha alpha beta", "", Personalization{}, nil,
			)
			s.Require().Len(after, 1)
			s.Equal(before[0].Class, after[0].Class)
			s.Equal(before[0].TextScore, after[0].TextScore)
			s.Len(after[0].Tokens, 2)
		})
	}
	// Once R5 is necessary, prefer the stronger complete semantic evidence rather than
	// greedily keeping a lower-scoring title token just because its individual class is R4.
	record := Record{ID: "item", Fields: []Field{
		{Kind: FieldName, Value: "Visual Studio Code"},
		{Kind: FieldKeyword, Value: "code"},
		{Kind: FieldGenericName, Value: "browser"},
	}}
	_, evidence := NewIndex([]Record{record}, DefaultPolicy()).Explain(
		context.Background(), "code browser", "", Personalization{}, nil,
	)
	s.Require().Len(evidence, 1)
	s.Equal("R5", evidence[0].Class)
	s.Equal(100.0, evidence[0].TextScore)
	s.Equal(FieldKeyword, evidence[0].Tokens[0].Field)
	punctuated := Record{ID: "cpp", Fields: []Field{
		{Kind: FieldName, Value: "C++"}, {Kind: FieldKeyword, Value: "browser"},
	}}
	_, evidence = NewIndex([]Record{punctuated}, DefaultPolicy()).Explain(
		context.Background(), "c++ browser", "", Personalization{}, nil,
	)
	s.Require().Len(evidence, 1)
	s.Equal("R5", evidence[0].Class)
	s.Equal(100.0, evidence[0].TextScore, "exact punctuated names retain title-leading token quality")
}

func (s *relevanceSuite) TestSemanticScalesOrderAndSelectedOriginalTitles() {
	records := []Record{
		{ID: "subtitle", Title: "A", Subtitle: "browser"},
		{ID: "prefix", Fields: []Field{{Kind: FieldGenericName, Value: "browsers"}}},
		{ID: "word", Fields: []Field{{Kind: FieldKeyword, Value: "web browser"}}},
		{ID: "exact", Fields: []Field{{Kind: FieldKeyword, Value: "browser"}}},
	}
	s.Equal([]string{"exact", "subtitle", "word", "prefix"}, recordIDs(
		NewIndex(records, DefaultPolicy()).SearchWithUsage(context.Background(), "browser", Personalization{}),
	))
	records = []Record{
		{ID: "reversed", Title: "Tools Beta Alpha"},
		{ID: "ordered", Title: "Tools Alpha Beta"},
		{ID: "leading", Title: "Alpha Beta Tools"},
		{ID: "translated", Title: "Калькулятор", Fields: []Field{
			{Kind: FieldName, Value: "Calculator"}, {Kind: FieldName, Value: "Калькулятор"},
		}},
	}
	index := NewIndex(records, DefaultPolicy())
	_, evidence := index.Explain(context.Background(), "alpha beta", "", Personalization{}, nil)
	s.Equal([]string{"leading", "ordered", "reversed"}, recordIDs(index.Search(context.Background(), "alpha beta")))
	s.Require().Len(evidence, 3)
	s.Equal([]float64{100, 98, 97}, []float64{evidence[0].TextScore, evidence[1].TextScore, evidence[2].TextScore})
	for _, query := range []string{"calculator", "калькулятор"} {
		_, evidence = index.Explain(context.Background(), query, "", Personalization{}, nil)
		s.Require().Len(evidence, 1)
		s.Equal("R3", evidence[0].Class)
	}
}

func (s *relevanceSuite) TestRecentUsageWinsEqualTextAsOldUsageDecays() {
	index := NewIndex([]Record{
		{ID: "a-stale", Title: "Text Editor"},
		{ID: "z-recent", Title: "Text Editor"},
	}, DefaultPolicy())
	personalization := Personalization{
		NowMS: 0,
		Frecency: map[string]frecency.Value{
			"a-stale":  {Score: 1_000_000, ReferenceMS: -280 * 24 * 60 * 60 * 1000},
			"z-recent": {Score: 1},
		},
	}
	rows, explanations := index.Explain(context.Background(), "text editor", "", personalization, nil)
	s.Equal([]string{"z-recent", "a-stale"}, recordIDs(rows))
	s.Equal(1.0, explanations[0].EffectiveD)
	s.Equal(0.5, explanations[0].FrecencyBonus)
	s.Less(explanations[1].EffectiveD, explanations[0].EffectiveD)
	s.Less(explanations[1].FrecencyBonus, explanations[0].FrecencyBonus)
}

func (s *relevanceSuite) TestDeterministicTypeTitleAndFullIdentityTies() {
	records := []Record{
		{ID: "shortcut", Title: "Code", Type: "Shortcut", ProviderID: "a", DisplayID: "a"},
		{ID: "command", Title: "Code", Type: "Command", ProviderID: "a", DisplayID: "a"},
		{ID: "b", Title: "Code", Type: "Application", ProviderID: "b", DisplayID: "a"},
		{ID: "ab", Title: "CODE", Type: "Application", ProviderID: "a", DisplayID: "b"},
		{ID: "aa", Title: "code", Type: "Application", ProviderID: "a", DisplayID: "a"},
	}
	expected := []string{"aa", "ab", "b", "command", "shortcut"}
	for range 3 {
		index := NewIndex(records, DefaultPolicy())
		s.Equal(expected, recordIDs(index.SearchWithUsage(
			context.Background(), "code", Personalization{},
		)))
		slices.Reverse(records)
	}
}
