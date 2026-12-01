package settingsnavigation

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/suite"
	"runix/internal/settingsnavigation"
)

func TestAdapterSuite(t *testing.T) { suite.Run(t, new(AdapterSuite)) }

type AdapterSuite struct{ suite.Suite }

func (s *AdapterSuite) TestResolveDoesNotMutateStateAndAcceptsCurrentRoute() {
	state, err := settingsnavigation.NewState(settingsnavigation.Route{Page: settingsnavigation.General})
	s.Require().NoError(err)
	adapter := &Adapter{viewState: state}
	before := state.Current()
	s.True(adapter.dispatch(command{Action: "resolve", Route: before.Route}))
	s.Equal(&settingsnavigation.Route{Page: settingsnavigation.General}, adapter.resolved)
	s.Equal(before, state.Current())
	s.False(adapter.dispatch(command{
		Action: "resolve", Route: settingsnavigation.Route{Page: settingsnavigation.General, Anchor: "missing"},
	}))
	s.Equal(before, state.Current())
	s.True(adapter.dispatch(command{
		Action: "route", Route: settingsnavigation.Route{Page: settingsnavigation.Network},
	}))
	s.Equal(settingsnavigation.Network, state.Current().Route.Page)
	s.False(adapter.dispatch(command{Action: "back"}))
	s.False(adapter.dispatch(command{Action: "forward"}))
}

func (s *AdapterSuite) TestSearchStateDoesNotChangeRouteOrRevision() {
	state, err := settingsnavigation.NewState(settingsnavigation.Route{Page: settingsnavigation.General})
	s.Require().NoError(err)
	adapter := &Adapter{viewState: state}
	before := state.Current()
	s.True(adapter.dispatch(command{Action: "search", Query: "proxy"}))
	got := adapter.state()
	s.Equal("proxy", got.SearchQuery)
	s.Contains(got.SearchResults, settingsnavigation.SearchResult{
		ID: "proxy-mode", Label: "Proxy mode", Description: "Choose how network traffic uses a proxy",
		Path: "Network", Route: settingsnavigation.Route{Page: settingsnavigation.Network, Anchor: "proxy-mode"},
	})
	s.Equal(uint64(0), got.Revision)
	s.Equal(before, state.Current())
	s.True(adapter.dispatch(command{Action: "search", Query: ""}))
	s.Empty(adapter.state().SearchResults)
	s.Equal(uint64(0), adapter.state().Revision)
}

func (s *AdapterSuite) TestSnapshotHasCurrentViewAndNoHistoryContract() {
	state, err := settingsnavigation.NewState(settingsnavigation.Route{Page: settingsnavigation.General})
	s.Require().NoError(err)
	adapter := &Adapter{viewState: state}
	data, err := json.Marshal(adapter.state())
	s.Require().NoError(err)
	text := string(data)
	s.Contains(text, `"current"`)
	s.NotContains(text, `"entries"`)
	s.NotContains(text, `"canBack"`)
	s.NotContains(text, `"canForward"`)
}
