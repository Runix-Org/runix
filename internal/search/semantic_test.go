package search

import (
	"context"
	"testing"

	"github.com/stretchr/testify/suite"
)

type SemanticSuite struct{ suite.Suite }

func TestSemanticSuite(t *testing.T) { suite.Run(t, new(SemanticSuite)) }

func (s *SemanticSuite) TestCatalogPresenceAndAbsence() {
	index := NewIndex(semanticCatalog(), DefaultPolicy())
	for _, tc := range []struct {
		query           string
		present, absent []string
	}{
		{"fire", []string{"firefox"}, []string{"code", "calculator"}},
		{"ffx", []string{"firefox"}, []string{"code", "network"}},
		{"vsc", []string{"code"}, []string{"firefox", "obs"}},
		{"nm", []string{"network"}, []string{"calculator"}},
		{"vis code", []string{"code"}, []string{"obsidian"}},
		{"code studio", []string{"code"}, []string{"obs"}},
		{"net man", []string{"network"}, []string{"code"}},
		{"буф ист", []string{"clipboard"}, []string{"calculator"}},
		{"fire browser", []string{"firefox"}, []string{"code"}},
		{"calculator", []string{"calculator"}, []string{"clipboard"}},
		{"кальк", []string{"calculator"}, []string{"clipboard"}},
		{"cafe\u0301", []string{"cafe"}, []string{"calculator"}},
		{"obs", []string{"obs", "obsidian"}, []string{"code"}},
		{"x", nil, []string{"firefox", "network"}},
		{"fx", nil, []string{"firefox"}},
		{"br", nil, []string{"firefox"}},
		{"web", []string{"firefox"}, nil},
		{"ivate", nil, []string{"firefox"}},
		{"brw", nil, []string{"firefox"}},
		{"fir private", []string{"firefox"}, nil},
		{"f pr", nil, []string{"firefox"}},
	} {
		s.Run(tc.query, func() {
			ids := recordIDs(index.Search(context.Background(), tc.query))
			for _, id := range tc.present {
				s.Contains(ids, id)
			}
			for _, id := range tc.absent {
				s.NotContains(ids, id)
			}
		})
	}
	for query, id := range map[string]string{"c": "c", "c++": "cpp", "c#": "csharp"} {
		got := index.Search(context.Background(), query)
		s.Require().NotEmpty(got)
		s.Equal(id, got[0].ID)
	}
	s.Equal(
		recordIDs(index.Search(context.Background(), "fire browser")),
		recordIDs(index.Search(context.Background(), "fire browser fire")),
	)
	s.Equal(
		recordIDs(index.Search(context.Background(), "firefox")),
		recordIDs(index.Search(context.Background(), "firefox firefox")),
	)
}

func (s *SemanticSuite) TestFieldPoliciesAndAuthoritativeMetadata() {
	index := NewIndex([]Record{
		{ID: "opaque-browser-id", Title: "Quiet", Category: "technicalcategory", Subtitle: "Useful Subtitle"},
		{ID: "empty", Title: "Browser", Subtitle: "Browser", Fields: []Field{}},
		{ID: "generic", Fields: []Field{
			{Kind: FieldGenericName, Value: "Go"}, {Kind: FieldGenericName, Value: "Web Browser"},
		}},
		{ID: "keyword", Fields: []Field{{Kind: FieldKeyword, Value: "Go"}, {Kind: FieldKeyword, Value: "Web Browser"}}},
		{ID: "comment", Fields: []Field{{Kind: FieldComment, Value: "Go Web Browser"}}},
		{ID: "split", Fields: []Field{{Kind: FieldName, Value: "red"}, {Kind: FieldKeyword, Value: "fox"}}},
	}, DefaultPolicy())
	for _, q := range []string{"opaque-browser-id", "technicalcategory", "rowser", "wbr", "brw", "browesr", "redfox"} {
		s.Empty(index.Search(context.Background(), q), q)
	}
	s.Equal([]string{"opaque-browser-id"}, recordIDs(index.Search(context.Background(), "useful")))
	s.ElementsMatch([]string{"generic", "keyword"}, recordIDs(index.Search(context.Background(), "go")))
	s.Empty(index.Search(context.Background(), "g"))
	s.Empty(index.Search(context.Background(), "we"))
	s.ElementsMatch(
		[]string{"generic", "keyword", "comment"},
		recordIDs(index.Search(context.Background(), "browser web")),
	)
	s.Equal([]string{"split"}, recordIDs(index.Search(context.Background(), "red fox")))
}

func (s *SemanticSuite) TestUnicodeBoundariesAndDensity() {
	index := NewIndex([]Record{
		{ID: "camel", Title: "NetworkManager"},
		{ID: "http", Title: "HTTPServer"},
		{ID: "punctuation", Title: "Visual-Studio.Code"},
		{ID: "emoji", Title: "🙂Firefox"},
		{ID: "cyrillic", Title: "🙂Мозила"},
		{ID: "marks", Title: "q\u0307uartz Редактор"},
		{ID: "sparse", Title: "faaaaaaaafaaaaaaaax"},
		{ID: "sparse-cyrillic", Title: "маааааааазаааааааал"},
	}, DefaultPolicy())
	for q, id := range map[string]string{
		"nm": "camel", "net man": "camel", "hs": "http", "http server": "http",
		"vsc": "punctuation", "ffx": "emoji", "мзл": "cyrillic", "q\u0307ua": "marks",
	} {
		got := recordIDs(index.Search(context.Background(), q))
		s.Contains(got, id, q)
		s.NotContains(got, "sparse", q)
		s.NotContains(got, "sparse-cyrillic", q)
	}
	s.Empty(index.Search(context.Background(), "ns"))
}
