package search

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/suite"
)

type highlightSuite struct{ suite.Suite }

func TestHighlightSuite(t *testing.T) { suite.Run(t, new(highlightSuite)) }

func (s *highlightSuite) TestOriginalUTF16Spans() {
	cases := []struct {
		name, title, query string
		want               []TextRange
	}{
		{"prefix", "Firefox", "fire", []TextRange{{0, 4}}},
		{"subsequence", "Firefox", "ffx", []TextRange{{0, 1}, {4, 5}, {6, 7}}},
		{"acronym", "Visual Studio Code", "vsc", []TextRange{{0, 1}, {7, 8}, {14, 15}}},
		{"Cyrillic", "Привет Мир", "при", []TextRange{{0, 3}}},
		{"nonBMP prefix", "😀 Firefox", "fire", []TextRange{{3, 7}}},
		{"nonBMP subsequence", "😀 Firefox", "ffx", []TextRange{{3, 4}, {7, 8}, {9, 10}}},
		{"composed", "Café", "café", []TextRange{{0, 4}}},
		{"decomposed", "Café", "café", []TextRange{{0, 5}}},
		{"mark stays with starter", "Álpha", "á", []TextRange{{0, 2}}},
		{"case mapping", "İmage", "im", []TextRange{{0, 2}}},
		{"whitespace", "  Red\t\u2003Blue  ", "red blue", []TextRange{{2, 11}}},
		{"word prefix", "Red\t\u2003Blue", "blu", []TextRange{{5, 8}}},
		{"reordered words", "Red\t\u2003Blue", "blue red", []TextRange{{0, 3}, {5, 9}}},
		{"literal markup", "<b>Alpha & Omega</b>", "alpha", []TextRange{{3, 8}}},
		{"typo omitted", "Firefox", "friefox", nil},
	}
	for _, c := range cases {
		s.Run(c.name, func() {
			record := Record{ID: "fixture", Title: c.title}
			index := NewIndex([]Record{record}, DefaultPolicy())
			got := index.Search(context.Background(), c.query)
			s.Require().Len(got, 1)
			s.Equal(c.title, got[0].Title)
			s.Equal(c.want, got[0].TitleRanges)
			s.Empty(got[0].AliasRanges)
			// A previous consumer cannot change later accepted-query evidence.
			if len(got[0].TitleRanges) > 0 {
				got[0].TitleRanges[0].End = 999
			}
			again := index.Search(context.Background(), c.query)
			s.Require().Len(again, 1)
			s.Equal(c.want, again[0].TitleRanges)
			home := index.Search(context.Background(), " \t ")
			s.Require().Len(home, 1)
			s.Empty(home[0].TitleRanges)
			s.Empty(index.Search(context.Background(), "zzzzzzzzzz"))
		})
	}
}

func (s *highlightSuite) TestChosenFieldsNeverInventTitleEvidence() {
	for _, kind := range []FieldKind{FieldName, FieldGenericName, FieldKeyword, FieldSubtitle, FieldComment} {
		s.Run(string(kind), func() {
			record := Record{ID: "hidden", Title: "Literal title", Fields: []Field{
				{Kind: kind, Value: "Hidden evidence"},
			}}
			got, evidence := NewIndex([]Record{record}, DefaultPolicy()).Explain(
				context.Background(), "hidden", "", Personalization{}, nil)
			s.Require().Len(got, 1)
			s.Empty(got[0].TitleRanges)
			s.Require().Len(evidence, 1)
			s.Require().Len(evidence[0].Tokens, 1)
			s.Equal(kind, evidence[0].Tokens[0].Field)
		})
	}
	// Once semantic evidence is required, the chosen higher-quality keyword must
	// not be replaced by an incidental weak displayed-title substring.
	record := Record{ID: "mixed", Title: "Decode editor", Fields: []Field{
		{Kind: FieldName, Value: "Decode editor"},
		{Kind: FieldKeyword, Value: "code"},
		{Kind: FieldKeyword, Value: "browser"},
	}}
	got, evidence := NewIndex([]Record{record}, DefaultPolicy()).Explain(
		context.Background(), "code browser", "", Personalization{}, nil)
	s.Require().Len(got, 1)
	s.Empty(got[0].TitleRanges)
	s.Require().Len(evidence, 1)
	for _, token := range evidence[0].Tokens {
		s.Equal(FieldKeyword, token.Field)
	}
	// Different tokens may still select displayed title and hidden metadata.
	record.Fields[2].Value = "browser"
	got = NewIndex([]Record{record}, DefaultPolicy()).Search(context.Background(), "editor browser")
	s.Require().Len(got, 1)
	s.Equal([]TextRange{{7, 13}}, got[0].TitleRanges)
}

func (s *highlightSuite) TestCustomNormalizationAndReplacementOmitUnreliableSpans() {
	policy := DefaultPolicy()
	policy.Normalize = func(value string) string { return strings.ReplaceAll(normalize(value), "é", "e") }
	got := NewIndex([]Record{{ID: "one", Title: "Café"}}, policy).Search(context.Background(), "cafe")
	s.Require().Len(got, 1)
	s.Empty(got[0].TitleRanges)
	before := NewIndex([]Record{{ID: "one", Title: "😀 Alpha"}}, DefaultPolicy())
	after := NewIndex([]Record{{ID: "one", Title: "Alpha renamed"}}, DefaultPolicy())
	s.Equal([]TextRange{{3, 8}}, before.Search(context.Background(), "alpha")[0].TitleRanges)
	s.Equal([]TextRange{{0, 5}}, after.Search(context.Background(), "alpha")[0].TitleRanges)
}
