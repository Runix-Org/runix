package translationsettings

import (
	"testing"

	"github.com/stretchr/testify/suite"
	"runix/internal/choices"
	"runix/internal/networksettings"
	"runix/internal/preferences"
	"runix/internal/secretstorage"
	"runix/internal/translation"
)

type AdapterSuite struct{ suite.Suite }

func TestAdapterSuite(t *testing.T) { suite.Run(t, new(AdapterSuite)) }

func (s *AdapterSuite) TestProviderRoutesAreClosedChoices() {
	direct, err := parseRoute("direct")
	s.Require().NoError(err)
	s.Equal(translation.RouteDirect, direct)
	proxy, err := parseRoute("proxy")
	s.Require().NoError(err)
	s.Equal(translation.RouteProxy, proxy)
	_, err = parseRoute("auto")
	s.Error(err)
}

func (s *AdapterSuite) TestLanguageProjectionUsesVerifiedPairsAndRetainsUnavailableIntent() {
	store := preferences.New(s.T().TempDir())
	secrets, err := secretstorage.New(store)
	s.Require().NoError(err)
	s.T().Cleanup(secrets.Close)
	network, err := networksettings.New(store, secrets)
	s.Require().NoError(err)
	s.T().Cleanup(network.Close)
	service, err := translation.NewService(store, network)
	s.Require().NoError(err)
	s.T().Cleanup(service.Close)
	adapter := &Adapter{service: service}
	initialDefaults := adapter.providerChoices(service.Snapshot().Settings)
	s.Require().Len(initialDefaults, 1)
	s.Equal("yandex", initialDefaults[0].ID)
	s.Require().NoError(service.SetProviderEnabled(service.Snapshot().Revision, "yandex", false))
	s.Empty(adapter.providerChoices(service.Snapshot().Settings))
	s.Require().NoError(service.SetProviderEnabled(service.Snapshot().Revision, "google", true))
	defaults := adapter.providerChoices(service.Snapshot().Settings)
	s.Require().Len(defaults, 1)
	s.Equal("google", defaults[0].ID)
	settings := translation.DefaultSettings()
	catalog := adapter.languageChoices(settings)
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
	catalog = adapter.languageChoices(settings)
	source, sourceOK := find(catalog.source, "en")
	preferred, preferredOK := find(catalog.preferred, "en")
	reverse, reverseOK := find(catalog.reverse, "ru")
	s.Require().True(sourceOK && preferredOK && reverseOK)
	s.True(source.Available && preferred.Available && reverse.Available,
		"each verified code remains selectable while editing another tuple member")
	settings.Source = "not-a-language"
	catalog = adapter.languageChoices(settings)
	retained, ok := find(catalog.source, "not-a-language")
	s.Require().True(ok)
	s.False(retained.Available)
	s.Equal("Saved language is not available for this provider.", retained.Reason)

	settings.DefaultProvider = "deepl"
	settings.Source = "eo"
	catalog = adapter.languageChoices(settings)
	retained, ok = find(catalog.source, "eo")
	s.Require().True(ok)
	s.False(retained.Available)
	s.Equal("Esperanto", retained.Name)
}
