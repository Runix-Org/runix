package translation

import (
	"testing"

	"github.com/stretchr/testify/suite"
	"runix/internal/choices"
)

type choicesSuite struct{ suite.Suite }

func TestChoicesSuite(t *testing.T) { suite.Run(t, new(choicesSuite)) }

func (s *choicesSuite) TestLanguageChoicesUseAdapterCapabilities() {
	provider := Providers()[2]
	source := LanguageChoices(provider, true, "ru")
	target := LanguageChoices(provider, false, "auto")
	s.Equal("auto", source[0].ID)
	for _, id := range []string{"fr", "ja", "en"} {
		item := s.choice(source, id)
		s.True(item.Available, id)
		s.NotEqual(id, item.Name)
		s.NotEmpty(item.Terms)
	}
	for _, id := range []string{"en-us", "en-gb", "pt-br", "pt-pt"} {
		s.True(s.choice(target, id).Available, id)
	}
	for _, item := range target {
		s.NotEqual("auto", item.ID)
	}
	for _, item := range LanguageChoices(provider, false, "not-a-language") {
		s.False(item.Available)
		s.NotEmpty(item.Reason)
	}
}

func (s *choicesSuite) choice(items []choices.Item, id string) choices.Item {
	for _, item := range items {
		if item.ID == id {
			return item
		}
	}
	s.Require().FailNow("missing language", id)
	return choices.Item{}
}

func (s *choicesSuite) TestProviderChoicesExplainUnavailableProviders() {
	items := ProviderChoices([]Provider{{ID: "ok", Name: "Ready", Admitted: true}, {
		ID: "blocked", Name: "Blocked", UnavailableReason: "Not admitted yet.",
	}})
	s.True(items[0].Available)
	s.False(items[1].Available)
	s.Equal("Not admitted yet.", items[1].Reason)
}
