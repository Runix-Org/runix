package translation

import (
	"testing"

	"github.com/stretchr/testify/suite"
	"runix/internal/choices"
)

type choicesSuite struct{ suite.Suite }

func TestChoicesSuite(t *testing.T) { suite.Run(t, new(choicesSuite)) }

func (s *choicesSuite) TestLanguageChoicesUseVerifiedPairsAndPriority() {
	provider := Provider{ID: "test", Admitted: true, Pairs: []Pair{
		{Source: "fr", Target: "en"},
		{Source: "en", Target: "ru"},
		{Source: "ru", Target: "en"},
		{Source: "auto", Target: "ru"},
	}}
	source := LanguageChoices(provider, true, "ru")
	s.Equal([]string{"auto", "en", "ru", "fr"}, choiceIDs(source))
	s.True(source[0].Available)
	target := LanguageChoices(provider, false, "en")
	s.Equal([]string{"en", "ru"}, choiceIDs(target))
	s.False(target[0].Available)
	s.True(target[1].Available)
	for _, item := range target {
		s.NotEqual("auto", item.ID)
	}
	source = LanguageChoices(provider, true, "en")
	s.Equal([]string{"auto", "en", "ru", "fr"}, choiceIDs(source))
	s.False(source[0].Available)
	s.NotEmpty(source[0].Reason)
	s.False(source[1].Available)
	s.True(source[2].Available)
	s.True(source[3].Available)
}

func (s *choicesSuite) TestRegistryProjectionUsesAdmissionCatalog() {
	items := ProviderChoices(Providers())
	s.Equal([]string{"yandex", "google", "deepl", "microsoft"}, choiceIDs(items))
	s.True(items[0].Available)
	s.True(items[1].Available)
	s.Empty(items[1].Reason)
	s.True(items[2].Available)
	s.Empty(items[2].Reason)
	s.True(items[3].Available)
	s.Empty(items[3].Reason)
	provider := Providers()[0]
	s.Equal([]string{"auto", "en", "ru"}, choiceIDs(LanguageChoices(provider, true, "ru")))
}

func (s *choicesSuite) TestProviderChoicesExplainUnavailableProviders() {
	items := ProviderChoices([]Provider{{ID: "ok", Name: "Ready", Admitted: true}, {
		ID: "blocked", Name: "Blocked", UnavailableReason: "Not admitted yet.",
	}})
	s.True(items[0].Available)
	s.False(items[1].Available)
	s.Equal("Not admitted yet.", items[1].Reason)
}

func choiceIDs(items []choices.Item) []string {
	ids := make([]string, len(items))
	for n, item := range items {
		ids[n] = item.ID
	}
	return ids
}
