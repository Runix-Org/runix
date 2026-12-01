package settingsnavigation

import (
	"testing"

	"github.com/stretchr/testify/suite"
	"runix/internal/settingsnavigation"
)

func TestAdapterSuite(t *testing.T) { suite.Run(t, new(AdapterSuite)) }

type AdapterSuite struct{ suite.Suite }

func (s *AdapterSuite) TestResolveDoesNotMutateHistoryAndAcceptsCurrentRoute() {
	history, err := settingsnavigation.NewHistory(settingsnavigation.Route{Page: settingsnavigation.General})
	s.Require().NoError(err)
	adapter := &Adapter{history: history}
	s.True(adapter.dispatch(command{
		Action: "resolve", Route: settingsnavigation.Route{Page: settingsnavigation.General},
	}))
	s.Equal(&settingsnavigation.Route{Page: settingsnavigation.General}, adapter.resolved)
	s.Len(history.Entries(), 1)
	s.False(adapter.dispatch(command{
		Action: "resolve", Route: settingsnavigation.Route{Page: settingsnavigation.General, Anchor: "missing"},
	}))
	s.Len(history.Entries(), 1)
	s.True(adapter.dispatch(command{
		Action: "route", Route: settingsnavigation.Route{Page: settingsnavigation.General},
	}))
	s.Len(history.Entries(), 1)
}

func (s *AdapterSuite) TestSearchStateDoesNotChangeHistoryOrRevision() {
	history, err := settingsnavigation.NewHistory(settingsnavigation.Route{Page: settingsnavigation.General})
	s.Require().NoError(err)
	adapter := &Adapter{history: history}
	s.True(adapter.dispatch(command{Action: "search", Query: "proxy"}))
	state := adapter.state()
	s.Equal("proxy", state.SearchQuery)
	s.Contains(state.SearchResults, settingsnavigation.SearchResult{
		ID: "proxy-mode", Label: "Proxy mode", Description: "Choose how network traffic uses a proxy",
		Path: "Network", Route: settingsnavigation.Route{Page: settingsnavigation.Network, Anchor: "proxy-mode"},
	})
	s.Equal(uint64(0), state.Revision)
	s.Len(state.Entries, 1)
	s.True(adapter.dispatch(command{Action: "search", Query: ""}))
	s.Empty(adapter.state().SearchResults)
	s.Equal(uint64(0), adapter.state().Revision)
}
