package settingsnavigation

import (
	"testing"

	"github.com/stretchr/testify/suite"
)

func TestHistorySuite(t *testing.T) {
	suite.Run(t, new(HistorySuite))
}

type HistorySuite struct{ suite.Suite }

func (s *HistorySuite) TestResolveAliasesAndRejectsUnavailableTargets() {
	route, err := Resolve(Route{Page: "settings"})
	s.Require().NoError(err)
	s.Equal(Route{Page: General}, route)
	for _, page := range []Page{Appearance, Shortcut} {
		resolved, resolveErr := Resolve(Route{Page: page})
		s.Require().NoError(resolveErr)
		s.Equal(page, resolved.Page)
	}
	for _, anchor := range []string{"", "import-source", "import-json", "import-file"} {
		target := Route{Page: Appearance, Object: "import", Anchor: anchor}
		resolved, resolveErr := Resolve(target)
		s.Require().NoError(resolveErr)
		s.Equal(target, resolved)
	}
	for _, anchor := range []string{"proxy-mode", "proxy-configure", "proxy-status"} {
		target := Route{Page: Network, Anchor: anchor}
		resolved, resolveErr := Resolve(target)
		s.Require().NoError(resolveErr)
		s.Equal(target, resolved)
	}
	for _, anchor := range []string{"rate-updates", "calculator-runtime", "refresh-rates"} {
		target := Route{Page: Calculator, Anchor: anchor}
		resolved, resolveErr := Resolve(target)
		s.Require().NoError(resolveErr)
		s.Equal(target, resolved)
	}
	_, err = Resolve(Route{Page: Appearance, Object: "stale-import"})
	s.ErrorIs(err, ErrUnknownTarget)
	_, err = Resolve(Route{Page: General, Anchor: "not-installed"})
	s.ErrorIs(err, ErrUnknownTarget)
	_, err = Resolve(Route{Page: General, Object: "stale-object"})
	s.ErrorIs(err, ErrUnknownTarget)
	_, err = Resolve(Route{Page: "unknown"})
	s.ErrorIs(err, ErrUnknownPage)
}

func (s *HistorySuite) TestDistinctHistoryRestoresViewsAndTruncatesForward() {
	history, err := NewHistory(Route{Page: General})
	s.Require().NoError(err)
	history.SaveView(View{Scroll: 0.4, FocusID: "login"})
	changed, err := history.Navigate(Route{Page: Appearance})
	s.Require().NoError(err)
	s.True(changed)
	changed, err = history.Navigate(Route{Page: Appearance})
	s.Require().NoError(err)
	s.False(changed)
	history.SaveView(View{Scroll: 0.8, FocusID: "interface-scale"})
	s.True(history.Back())
	s.Equal(View{Scroll: 0.4, FocusID: "login"}, history.Current().View)
	s.True(history.Forward())
	s.Equal(View{Scroll: 0.8, FocusID: "interface-scale"}, history.Current().View)
	s.True(history.Back())
	_, err = history.Navigate(Route{Page: Browser})
	s.Require().NoError(err)
	s.False(history.CanForward())
	s.Equal([]Entry{
		{Route: Route{Page: General}, View: View{Scroll: 0.4, FocusID: "login"}},
		{Route: Route{Page: Browser}},
	}, history.Entries())
}
