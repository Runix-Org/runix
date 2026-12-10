package choices

import (
	"testing"

	"github.com/stretchr/testify/suite"
)

type catalogSuite struct{ suite.Suite }

func TestCatalogSuite(t *testing.T) { suite.Run(t, new(catalogSuite)) }

func (s *catalogSuite) TestFilteringAndOwnership() {
	input := []Item{
		{ID: "english", Name: "English", Code: "en", Group: "Priority", Terms: []string{"Anglais"}, Available: true},
		{ID: "russian", Name: "Russian", Code: "ru", Group: "Priority", Available: true},
	}
	catalog := New(input)
	input[0].Terms[0] = "changed"
	s.Equal("english", catalog.Filter("")[0].ID)
	whitespaceRows := catalog.Filter("\u00a0 \t")
	s.Require().Len(whitespaceRows, 2)
	s.Equal("english", whitespaceRows[0].ID)
	for _, query := range []string{"englsh", "en", "anglai"} {
		s.Require().Len(catalog.Filter(query), 1)
		s.Equal("english", catalog.Filter(query)[0].ID)
	}
	rows := catalog.Filter("")
	rows[0].Terms[0] = "mutated"
	s.Equal("Anglais", catalog.Filter("")[0].Terms[0])
	accepted, ok := catalog.Accept("english", catalog.Generation())
	s.True(ok)
	s.Equal("english", accepted.ID)
	accepted.Terms[0] = "changed"
	s.Equal("Anglais", catalog.Filter("")[0].Terms[0])
}

func (s *catalogSuite) TestSearchPreservesSectionAndCatalogOrder() {
	catalog := New([]Item{
		{ID: "auto", Name: "Auto-detect", Group: "Priority", Available: true},
		{
			ID: "preferred-third", Name: "Japanese", Code: "ja", Group: "Preferred languages",
			Terms: []string{"日本語", "Nihongo"}, Available: true,
		},
		{
			ID: "rest-first", Name: "French", Code: "fr", Group: "Languages",
			Terms: []string{"Français"}, Available: true,
		},
		{
			ID: "rest-second", Name: "German", Code: "de", Group: "Languages",
			Terms: []string{"Deutsch"}, Available: true,
		},
	})

	for _, query := range []string{"nihongo", "日本語", "ja"} {
		rows := catalog.Filter(query)
		s.Require().Len(rows, 1, query)
		s.Equal("preferred-third", rows[0].ID, query)
	}
	s.Equal("rest-second", catalog.Filter("deutsch")[0].ID)

	rows := catalog.Filter("French")
	s.Require().Len(rows, 1)
	s.Equal("rest-first", rows[0].ID)
}

func (s *catalogSuite) TestMultiMatchSearchPreservesCatalogOrder() {
	catalog := New([]Item{
		{ID: "zh-hant", Name: "Chinese (Traditional)", Group: "Preferred languages", Available: true},
		{ID: "zh", Name: "Chinese", Group: "All languages", Available: true},
		{ID: "zh-hans", Name: "Chinese (Simplified)", Group: "All languages", Available: true},
	})

	rows := catalog.Filter("CHINESE")
	s.Require().Len(rows, 3)
	s.Equal([]string{"zh-hant", "zh", "zh-hans"}, []string{rows[0].ID, rows[1].ID, rows[2].ID})
}

func (s *catalogSuite) TestReplaceRejectsStaleAndUnavailableChoices() {
	catalog := New([]Item{{ID: "one", Name: "One", Available: true}})
	generation := catalog.Generation()
	catalog.Replace([]Item{{ID: "one", Name: "One", Available: false, Reason: "Temporarily unavailable."}})
	s.Greater(catalog.Generation(), generation)
	_, ok := catalog.Accept("one", generation)
	s.False(ok)
	_, ok = catalog.Accept("one", catalog.Generation())
	s.False(ok)
	rows := catalog.Filter("one")
	s.Require().Len(rows, 1)
	s.Equal("Temporarily unavailable.", rows[0].Reason)
}
