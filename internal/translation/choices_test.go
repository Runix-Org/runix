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

func (s *choicesSuite) TestSessionChoicesKeepAutomaticModesAndPreferredOrder() {
	provider := Providers()[0]
	items := SessionLanguageChoices(provider, false, []string{"ru", "en"}, "automatic")
	s.Require().NotEmpty(items)
	s.Equal("automatic", items[0].ID)
	s.Empty(items[0].Group)
	s.Equal("ru", items[1].ID)
	s.Equal("en", items[2].ID)
	for _, item := range items {
		s.NotEqual("automatic", item.Code)
	}
	source := SessionLanguageChoices(provider, true, []string{"ru", "en"}, "auto")
	s.Require().NotEmpty(source)
	s.Equal("auto", source[0].ID)
	s.Empty(source[0].Group)
	s.Equal("ru", source[1].ID)
}

func (s *choicesSuite) TestSessionCatalogKeepsPreferredAndSideCatalogPolicy() {
	provider := Providers()[0]
	provider.Capabilities.Sources = []string{"fr", "ja", "en", "ja"}
	provider.Capabilities.Targets = []string{"de", "fr"}
	items := SessionLanguageChoices(provider, true, []string{"xx", "de", "ja", "fr", "ja"}, "auto")
	s.Require().Len(items, 4)
	s.Equal("auto", items[0].ID)
	s.Equal("ja", items[1].ID)
	s.Equal("fr", items[2].ID)
	s.Equal("en", items[3].ID)
	s.Equal("Preferred languages", items[1].Group)
	s.Equal("All languages", items[3].Group)

	targets := SessionLanguageChoices(provider, false, []string{"fr", "de"}, "automatic")
	s.Require().Len(targets, 3)
	s.Equal("automatic", targets[0].ID)
	s.Equal("Choose from preferred languages", targets[0].Description)
	s.Equal([]string{"fr", "de"}, []string{targets[1].ID, targets[2].ID})

	same := s.choice(SessionLanguageChoices(provider, false, nil, "automatic"), "fr")
	s.True(same.Available, "same-language catalog entry stays selectable")
	unavailable := SessionLanguageChoices(provider, true, nil, "xx")
	s.Equal("Unavailable", unavailable[len(unavailable)-1].Group)
	s.Equal("xx", unavailable[len(unavailable)-1].ID)
}

func (s *choicesSuite) TestProviderChoicesExplainUnavailableProviders() {
	items := ProviderChoices([]Provider{{ID: "ok", Name: "Ready", Admitted: true}, {
		ID: "blocked", Name: "Blocked", UnavailableReason: "Not admitted yet.",
	}})
	s.True(items[0].Available)
	s.False(items[1].Available)
	s.Equal("Not admitted yet.", items[1].Reason)
}
