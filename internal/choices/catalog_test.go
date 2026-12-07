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
