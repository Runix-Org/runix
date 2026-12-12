package translationsettings

import (
	"context"
	"testing"

	"github.com/stretchr/testify/suite"
	"runix/internal/choices"
	"runix/internal/datadb"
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
	_, err = parseRoute("proxy")
	s.Error(err)
	global, err := parseRoute("global")
	s.Require().NoError(err)
	s.Equal(translation.RouteGlobal, global)
	_, err = parseRoute("auto")
	s.Error(err)
}

func (s *AdapterSuite) TestPreferredLanguageProjectionUsesFullRegistry() {
	data, err := datadb.Open(s.T().Context(), datadb.Environment{DataHome: s.T().TempDir()})
	s.Require().NoError(err)
	s.T().Cleanup(func() { s.Require().NoError(data.Close(context.Background())) })
	store := preferences.NewDatabase(data)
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
	catalog := adapter.languageChoices(translation.DefaultSettings())
	find := func(id string) (choices.Item, bool) {
		for _, item := range catalog.preferred {
			if item.ID == id {
				return item, true
			}
		}
		return choices.Item{}, false
	}
	french, ok := find("fr")
	s.Require().True(ok)
	s.True(french.Available)
	s.Equal("French", french.Name)
	japanese, ok := find("ja")
	s.Require().True(ok)
	s.True(japanese.Available)
	s.Equal("Japanese", japanese.Name)
	rows := projectLanguageChoices(catalog.preferred)
	s.Equal(len(catalog.preferred), len(rows))
	projectedFrench := false
	for _, row := range rows {
		projectedFrench = projectedFrench || row.ID == "fr"
	}
	s.True(projectedFrench)
}
