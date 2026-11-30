package translationsettings

import (
	"testing"

	"github.com/stretchr/testify/suite"
	"runix/internal/choices"
	"runix/internal/translation"
)

type AdapterSuite struct{ suite.Suite }

func TestAdapterSuite(t *testing.T) { suite.Run(t, new(AdapterSuite)) }

func (s *AdapterSuite) TestEffectiveRoutesRespectProviderProxyPolicy() {
	providers := translation.Providers()
	var direct, google, application translation.Provider
	for _, provider := range providers {
		switch provider.ID {
		case "yandex":
			direct = provider
		case "google":
			google = provider
		case "microsoft":
			application = provider
		}
	}
	s.Equal("Direct (ignores proxy)", effectiveRoute(direct, "custom"))
	s.Equal("Direct (ignores proxy)", effectiveRoute(google, "custom"))
	s.Equal("Application network setting (No proxy)", effectiveRoute(application, "direct"))
	s.Equal("Application network setting (From environment)", effectiveRoute(application, "system"))
	s.Equal("Application network setting (Custom proxy)", effectiveRoute(application, "custom"))
}

func (s *AdapterSuite) TestLanguageProjectionUsesVerifiedPairsAndRetainsUnavailableIntent() {
	settings := translation.DefaultSettings()
	catalog := (&Adapter{}).languageChoices(settings)
	find := func(items []choices.Item, id string) (choices.Item, bool) {
		for _, item := range items {
			if item.ID == id {
				return item, true
			}
		}
		return choices.Item{}, false
	}
	auto, ok := find(catalog.source, "auto")
	s.Require().True(ok)
	s.True(auto.Available)
	s.Equal("auto", projectLanguageChoices(catalog.source)[0].ID)

	settings.Source = "en"
	settings.Target = "en"
	settings.ReverseTarget = "ru"
	settings.AutoReverse = true
	catalog = (&Adapter{}).languageChoices(settings)
	source, sourceOK := find(catalog.source, "en")
	preferred, preferredOK := find(catalog.preferred, "en")
	reverse, reverseOK := find(catalog.reverse, "ru")
	s.Require().True(sourceOK && preferredOK && reverseOK)
	s.True(source.Available && preferred.Available && reverse.Available,
		"each verified code remains selectable while editing another tuple member")

	settings.Source = "fr"
	catalog = (&Adapter{}).languageChoices(settings)
	retained, ok := find(catalog.source, "fr")
	s.Require().True(ok)
	s.False(retained.Available)
	s.Equal("Saved language is not available for this provider.", retained.Reason)
}
