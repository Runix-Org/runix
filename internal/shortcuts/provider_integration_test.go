package shortcuts_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"runix/internal/datadb"
	"runix/internal/launchable"
	"runix/internal/runixcommands"
	"runix/internal/search"
	"runix/internal/shortcuts"
)

type ProviderIntegrationSuite struct{ suite.Suite }

func TestProviderIntegrationSuite(t *testing.T) { suite.Run(t, new(ProviderIntegrationSuite)) }

func (s *ProviderIntegrationSuite) TestLoadFailureDoesNotDisableOtherProviders() {
	data, dataErr := datadb.Open(context.Background(), datadb.Environment{DataHome: "relative", Home: "relative"})
	provider := shortcuts.NewProvider(data, dataErr, nil, nil, nil)
	registry, err := launchable.NewRegistry(runixcommands.NewProvider(provider), provider)
	s.Require().NoError(err)
	updates := make(chan launchable.Update, 8)
	s.Require().NoError(registry.Start(context.Background(), func(update launchable.Update) { updates <- update }))
	defer registry.Close()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case update := <-updates:
			if update.Catalog == nil || !update.Catalog.Unavailable() {
				continue
			}
			results := update.Catalog.Search(context.Background(), "Settings", search.Personalization{})
			s.Require().Len(results, 1)
			s.Equal("runix", results[0].ProviderID)
			diagnostics := update.Catalog.Diagnostics()
			s.Require().Len(diagnostics, 1)
			s.Equal("shortcut", diagnostics[0].ProviderID)
			return
		case <-deadline:
			s.FailNow("failed shortcuts did not leave the command provider searchable")
		}
	}
}
