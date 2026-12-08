package product

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"runix/internal/launchable"
	"runix/internal/runixcommands"
	"runix/internal/usage"
)

type scopedSearchSuite struct{ suite.Suite }

type pendingDesktopProvider struct{ itemHotkeyProvider }

func (*pendingDesktopProvider) Start(context.Context, func(launchable.ProviderUpdate)) error {
	return nil
}

func TestScopedSearchSuite(t *testing.T) { suite.Run(t, new(scopedSearchSuite)) }

func (s *scopedSearchSuite) TestCommandsHomeDoesNotWaitForUnrelatedDesktopDiscovery() {
	ctx := context.Background()
	registry, err := launchable.NewRegistry(
		&pendingDesktopProvider{itemHotkeyProvider: itemHotkeyProvider{id: "desktop"}},
		runixcommands.NewProvider(),
	)
	s.Require().NoError(err)
	defer registry.Close()
	s.Require().NoError(registry.Start(ctx, func(launchable.Update) {}))
	s.Require().Eventually(func() bool {
		return !registry.Catalog().ScopeLoading(launchable.ScopeCommands)
	}, time.Second, time.Millisecond)
	s.True(registry.Catalog().Loading())
	delivery := &catalogDelivery{inputChanged: make(chan struct{})}
	delivery.input.Store(newCatalogSearch(registry.Catalog(), &usage.Snapshot{}, &usage.PreferenceSnapshot{}, nil))
	delivery.scope.Store(uint32(launchable.ScopeCommands))
	bounded, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	rows := delivery.find(bounded, "")
	s.Require().NotEmpty(rows, "ready commands must remain usable while desktop discovery is pending")
	foundApplications := false
	for _, row := range rows {
		s.Equal("runix", row.ProviderID)
		foundApplications = foundApplications || row.DisplayID == "applications-search"
	}
	s.True(foundApplications)
	delivery.scope.Store(uint32(launchable.ScopeApplications))
	cancelled, stop := context.WithCancel(ctx)
	stop()
	s.Empty(delivery.find(cancelled, ""), "an obsolete scoped request must not publish rows")
}
