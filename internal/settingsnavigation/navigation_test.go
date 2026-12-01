package settingsnavigation

import (
	"testing"

	"github.com/stretchr/testify/suite"
)

func TestHistorySuite(t *testing.T) {
	suite.Run(t, new(HistorySuite))
}

type HistorySuite struct{ suite.Suite }

func (s *HistorySuite) TestSearchCoversLazyPagesOperationsAndBilingualSynonyms() {
	results := Search("proxy")
	s.Require().NotEmpty(results)
	s.Equal(Route{Page: Network, Anchor: "proxy-mode"}, results[0].Route)
	s.Equal("Network", results[0].Path)
	s.Equal("Start at login", Search("start at login")[0].Label)
	s.Equal(Route{Page: General, Anchor: "login"}, Search("автозапуск")[0].Route)
	s.Equal(Route{Page: Calculator, Anchor: "refresh-rates"}, Search("обновить курс")[0].Route)
	s.Equal(Route{Page: Browser, Anchor: "default-browser"}, Search("браузер")[0].Route)
	s.Equal(Route{Page: General, Anchor: "content-language"}, Search("язык")[0].Route)
	s.Equal(Route{Page: General, Anchor: "content-language"}, Search("application names")[0].Route)
	s.Equal(Route{Page: General, Anchor: "formatting-locale"}, Search("format locale")[0].Route)
	s.Equal(Route{Page: General, Anchor: "formatting-locale"}, Search("локаль формат")[0].Route)
	s.Equal(Route{Page: Appearance, Anchor: "interface-scale"}, Search("restart required")[0].Route)
	s.Equal(Route{Page: Shortcut, Anchor: "toggle-shortcut"}, Search("check again")[0].Route)
	s.Equal(Route{Page: Shortcut, Anchor: "toggle-shortcut"}, Search("remove shortcut")[0].Route)
	s.Contains(Search("check secret storage"), SearchResult{
		ID: "proxy-configure", Label: "Custom proxy", Description: "Configure the saved custom proxy profile",
		Path: "Network", Route: Route{Page: Network, Anchor: "proxy-configure"},
	})
	s.Equal(Route{Page: Network, Anchor: "proxy-configure"}, Search("protocol host")[0].Route)
	s.Equal(Route{Page: Network, Anchor: "proxy-configure"}, Search("host profile")[0].Route)
	s.Equal(Route{Page: Appearance, Anchor: "light-theme"}, Search("theme")[0].Route)
	s.Empty(Search(""))
	s.Empty(Search("credential-password"))
	s.Empty(Search("secret-endpoint-value"))
}

func (s *HistorySuite) TestCommandHotkeySearchRoutesAreBoundedAndCanonical() {
	cases := []struct {
		query  string
		anchor string
	}{
		{"command hotkey", "hotkey-assignments"},
		{"settings command hotkey", "command-settings"},
		{"create shortcut command hotkey", "command-create-shortcut"},
		{"notification history command hotkey", "command-notifications-history"},
		{"translate command hotkey", "command-translate"},
	}
	for _, test := range cases {
		s.Run(test.anchor, func() {
			results := Search(test.query)
			want := Route{Page: Shortcut, Anchor: test.anchor}
			found := false
			for _, result := range results {
				if result.Route == want {
					found = true
					break
				}
			}
			s.True(found, "missing route %v", want)
			resolved, err := Resolve(want)
			s.Require().NoError(err)
			s.Equal(want, resolved)
		})
	}
	s.Empty(Search("arbitrary application catalog"))
}

func (s *HistorySuite) TestTranslatorSearchResolvesUnloadedPageWithoutValues() {
	for _, query := range []string{"translation providers", "провайдеры", "proxy direct"} {
		results := Search(query)
		s.Require().NotEmpty(results)
		s.Equal(Route{Page: Translator, Anchor: "translator-providers"}, results[0].Route)
		resolved, err := Resolve(results[0].Route)
		s.NoError(err)
		s.Equal(results[0].Route, resolved)
	}
	s.Equal(Route{Page: Translator, Anchor: "translator-cloud"}, Search("cloud translation")[0].Route)
	s.Equal(Route{Page: Translator, Anchor: "translator-languages"}, Search("языки перевода")[0].Route)
	s.Empty(Search("acceptedProviderNotices"))
	s.Empty(Search("private translation source"))
}

func (s *HistorySuite) TestSearchFindsResetRankingOperationInEnglishAndRussian() {
	for _, query := range []string{
		"reset ranking", "search personalization", "сбросить ранжирование", "настройки поиска",
	} {
		results := Search(query)
		s.Require().NotEmpty(results, query)
		s.Equal("reset-search-ranking", results[0].ID, query)
		s.Equal("Reset Search Ranking", results[0].Label)
		s.Equal(Route{Page: General, Anchor: "reset-search-ranking"}, results[0].Route)
	}
}

func (s *HistorySuite) TestSearchRanksExactLabelBeforePrefixAndMetadata() {
	results := Search("custom proxy")
	s.Require().NotEmpty(results)
	s.Equal("Custom proxy", results[0].Label)
	settings := Settings()
	for i := range settings {
		if settings[i].ID == "proxy-configure" {
			settings[i].Keywords[0] = "mutated"
		}
	}
	s.Equal(Route{Page: Network, Anchor: "proxy-configure"}, Search("custom proxy")[0].Route)
}

func (s *HistorySuite) TestSearchDeduplicatesStableRoutes() {
	results := Search("import")
	seen := make(map[Route]bool)
	for _, result := range results {
		s.False(seen[result.Route])
		seen[result.Route] = true
	}
	_, err := Resolve(Route{Page: Appearance, Anchor: "missing-target"})
	s.ErrorIs(err, ErrUnknownTarget)
}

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
