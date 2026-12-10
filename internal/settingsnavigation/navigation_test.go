package settingsnavigation

import (
	"testing"

	"github.com/stretchr/testify/suite"
	"runix/data/licenses"
)

func TestNavigationSuite(t *testing.T) { suite.Run(t, new(NavigationSuite)) }

type NavigationSuite struct{ suite.Suite }

func (s *NavigationSuite) TestSearchCoversLazyPagesOperationsAndBilingualSynonyms() {
	results := Search("proxy")
	s.Require().NotEmpty(results)
	s.Equal(Route{Page: General, Anchor: "proxy-mode"}, results[0].Route)
	s.Equal("General › Network", results[0].Path)
	s.Equal("Start at login", Search("start at login")[0].Label)
	s.Equal(Route{Page: General, Anchor: "login"}, Search("автозапуск")[0].Route)
	s.Equal(Route{Page: Calculator, Anchor: "refresh-rates"}, Search("обновить курс")[0].Route)
	s.Equal(Route{Page: General, Anchor: "default-browser"}, Search("браузер")[0].Route)
	s.Equal(Route{Page: General, Anchor: "content-language"}, Search("язык")[0].Route)
	s.Equal(Route{Page: General, Anchor: "content-language"}, Search("application names")[0].Route)
	s.Equal(Route{Page: General, Anchor: "formatting-locale"}, Search("format locale")[0].Route)
	secretStorage := Search("secret storage")
	s.Require().NotEmpty(secretStorage)
	s.Equal("secret-storage", secretStorage[0].ID)
	s.Equal(Route{Page: General, Anchor: "secret-storage"}, secretStorage[0].Route)
	s.Equal(Route{Page: General, Anchor: "formatting-locale"}, Search("локаль формат")[0].Route)
	s.Equal(Route{Page: Appearance, Anchor: "interface-scale"}, Search("restart required")[0].Route)
	s.Equal(Route{Page: Appearance, Anchor: "tray-icon-color"}, Search("tray icon color")[0].Route)
	s.Equal(Route{Page: General, Anchor: "toggle-shortcut"}, Search("check again")[0].Route)
	s.Equal(Route{Page: General, Anchor: "toggle-shortcut"}, Search("remove shortcut")[0].Route)
	s.Contains(Search("check secret storage"), SearchResult{
		ID: "proxy-configure", Label: "Custom proxy", Description: "Configure the saved custom proxy profile",
		Path: "General › Network", Route: Route{Page: General, Anchor: "proxy-configure"},
	})
	s.Equal(Route{Page: General, Anchor: "proxy-configure"}, Search("protocol host")[0].Route)
	s.Equal(Route{Page: General, Anchor: "proxy-configure"}, Search("host profile")[0].Route)
	s.Equal(Route{Page: Appearance, Object: "themes", Anchor: "appearance-mode"}, Search("theme mode")[0].Route)
	s.Equal(Route{Page: Appearance, Object: "themes", Anchor: "background-mode"},
		Search("simulated transparency")[0].Route)
	s.Equal(Route{Page: Appearance, Object: "themes", Anchor: "background-mode"},
		Search("прозрачность фона")[0].Route)
	s.Equal(Route{Page: Appearance, Anchor: "background-transparency"},
		Search("window transparency")[0].Route)
	s.Equal(Route{Page: Appearance, Anchor: "background-transparency"},
		Search("background opacity")[0].Route)
	s.Equal(Route{Page: Notes, Anchor: "notes-retention"}, Search("keep deleted notes")[0].Route)
	s.Equal(Route{Page: Notes, Anchor: "notes-retention"}, Search("корзина")[0].Route)
	s.Equal(Route{Page: Storage, Anchor: "storage-information"}, Search("database wal media")[0].Route)
	s.Equal(Route{Page: Storage, Anchor: "storage-information"}, Search("хранилище изображения")[0].Route)
	s.Equal(Route{Page: Storage, Anchor: "storage-automatic"}, Search("automatic maintenance")[0].Route)
	s.Equal(Route{Page: Storage, Anchor: "storage-optimize"}, Search("clean unused media")[0].Route)
	s.Equal(Route{Page: Storage, Anchor: "storage-optimize"}, Search("compact database")[0].Route)
	s.Empty(Search(""))
	s.Empty(Search("credential-password"))
	s.Empty(Search("secret-endpoint-value"))
}

func (s *NavigationSuite) TestShortcutSearchAndRoutesExposeOnlyMainToggle() {
	results := Search("hotkey")
	s.Require().NotEmpty(results)
	s.Equal(Route{Page: General, Anchor: "toggle-shortcut"}, results[0].Route)
	for _, anchor := range []string{
		"hotkey-assignments", "command-settings", "command-create-shortcut",
		"command-notifications-history", "command-translate", "command-notes-search",
		"command-notes-create", "command-notes-open-last", "command-missing",
	} {
		_, err := Resolve(Route{Page: Shortcut, Anchor: anchor})
		s.ErrorIs(err, ErrUnknownTarget)
	}
	for _, destination := range []string{"shortcut", "shortcut#toggle-shortcut"} {
		resolved, err := ParseDestination(destination)
		s.Require().NoError(err)
		s.Equal(Route{Page: General, Anchor: "toggle-shortcut"}, resolved)
	}
}

func (s *NavigationSuite) TestProviderRouteAnchorsResolveAndSearch() {
	for _, id := range []string{"google", "microsoft", "yandex", "deepl"} {
		anchor := "provider-route-" + id
		route, err := Resolve(Route{Page: Translator, Anchor: anchor})
		s.Require().NoError(err)
		s.Equal(anchor, route.Anchor)
	}
	results := Search("DeepL direct proxy маршрут прокси")
	s.Require().NotEmpty(results)
	s.Equal("provider-route-deepl", results[0].Route.Anchor)
}

func (s *NavigationSuite) TestPreferredLanguagesOwnCanonicalSearchRoute() {
	results := Search("preferred languages automatic target")
	s.Require().NotEmpty(results)
	s.Equal("translator-preferred-languages", results[0].ID)
	canonical := Route{Page: Translator, Anchor: "translator-preferred-languages"}
	resolved, err := Resolve(canonical)
	s.Require().NoError(err)
	s.Equal(canonical, resolved)
	for _, old := range []string{
		"translator-languages", "translator-preferred-language",
		"translator-reverse-language", "translator-auto-reverse",
	} {
		_, err := Resolve(Route{Page: Translator, Anchor: old})
		s.ErrorIs(err, ErrUnknownTarget)
	}
}

func (s *NavigationSuite) TestTranslatorSearchResolvesUnloadedPageWithoutValues() {
	results := Search("translator providers")
	s.Require().NotEmpty(results)
	resolved, err := Resolve(results[0].Route)
	s.Require().NoError(err)
	s.Equal(Translator, resolved.Page)
	for _, query := range []string{"cloud translation", "privacy integration", "desktop text integration"} {
		for _, result := range Search(query) {
			s.NotEqual(Translator, result.Route.Page, query)
		}
	}
}

func (s *NavigationSuite) TestSearchFindsResetRankingOperationInEnglishAndRussian() {
	s.Equal("reset-search-ranking", Search("clear search ranking")[0].ID)
	s.Equal("reset-search-ranking", Search("сбросить ранжирование")[0].ID)
}

func (s *NavigationSuite) TestSearchRepairsWrongKeyboardLayout() {
	results := Search("дщпшт")
	s.Require().NotEmpty(results)
	s.Equal(Route{Page: General, Anchor: "login"}, results[0].Route)
}

func (s *NavigationSuite) TestSearchRanksExactLabelBeforePrefixAndMetadata() {
	results := Search("proxy")
	s.Require().NotEmpty(results)
	s.Equal("proxy-mode", results[0].ID)
}

func (s *NavigationSuite) TestSearchDeduplicatesStableRoutes() {
	results := Search("language")
	seen := make(map[Route]bool)
	for _, result := range results {
		s.False(seen[result.Route])
		seen[result.Route] = true
	}
}

func (s *NavigationSuite) TestResolveRejectsUnavailableTargetsAndLegacyPage() {
	_, err := Resolve(Route{Page: "settings"})
	s.ErrorIs(err, ErrUnknownPage)
	for _, page := range []Page{Appearance, General} {
		resolved, resolveErr := Resolve(Route{Page: page})
		s.Require().NoError(resolveErr)
		s.Equal(page, resolved.Page)
	}
	target := Route{Page: Appearance, Object: "problems"}
	resolved, resolveErr := Resolve(target)
	s.Require().NoError(resolveErr)
	s.Equal(target, resolved)
	themes := Route{Page: Appearance, Object: "themes"}
	resolved, resolveErr = Resolve(themes)
	s.Require().NoError(resolveErr)
	s.Equal(themes, resolved)
	for _, anchor := range []string{
		"appearance-mode", "light-theme", "dark-theme", "improve-contrast",
	} {
		resolved, resolveErr = ParseDestination("appearance#" + anchor)
		s.Require().NoError(resolveErr)
		s.Equal(Route{Page: Appearance, Object: "themes", Anchor: anchor}, resolved)
	}
	for _, anchor := range []string{"theme-directory", "background-transparency"} {
		resolved, resolveErr = ParseDestination("appearance#" + anchor)
		s.Require().NoError(resolveErr)
		s.Equal(Route{Page: Appearance, Anchor: anchor}, resolved)
	}
	_, err = Resolve(Route{Page: Appearance, Object: "themes", Anchor: "interface-scale"})
	s.ErrorIs(err, ErrUnknownTarget)
	_, err = Resolve(Route{Page: "network"})
	s.ErrorIs(err, ErrUnknownPage)
	_, err = Resolve(Route{Page: General, Anchor: "proxy-status"})
	s.ErrorIs(err, ErrUnknownTarget)
	for _, anchor := range []string{"proxy-mode", "proxy-configure"} {
		target := Route{Page: General, Anchor: anchor}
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
	_, err = Resolve(Route{Page: Appearance, Object: "stale-theme-object"})
	s.ErrorIs(err, ErrUnknownTarget)
	_, err = Resolve(Route{Page: General, Anchor: "not-installed"})
	s.ErrorIs(err, ErrUnknownTarget)
	_, err = Resolve(Route{Page: General, Object: "stale-object"})
	s.ErrorIs(err, ErrUnknownTarget)
	_, err = Resolve(Route{Page: "unknown"})
	s.ErrorIs(err, ErrUnknownPage)
}

func (s *NavigationSuite) TestCalculatorInformationRoutesAndCallerView() {
	state, err := NewState(Route{Page: Calculator, Anchor: "refresh-rates"})
	s.Require().NoError(err)
	caller := View{Scroll: 112, FocusID: "settings-calculator-refresh"}
	state.SaveView(caller)
	for _, object := range []string{"sources", "diagnostics"} {
		route := Route{Page: Calculator, Object: object}
		resolved, resolveErr := Resolve(route)
		s.Require().NoError(resolveErr)
		s.Equal(route, resolved)
		_, navigateErr := state.Navigate(route)
		s.Require().NoError(navigateErr)
		s.Equal(View{}, state.Current().View)
	}
	_, err = Resolve(Route{Page: Calculator, Object: "not-a-source"})
	s.ErrorIs(err, ErrUnknownTarget)
	_, err = state.Navigate(Route{Page: Calculator, Anchor: "refresh-rates"})
	s.Require().NoError(err)
	s.Equal(caller, state.Current().View)
}

func (s *NavigationSuite) TestStorageInformationRoutesRestoreCallerView() {
	state, err := NewState(Route{Page: Storage, Anchor: "storage-information"})
	s.Require().NoError(err)
	caller := View{Scroll: 36, FocusID: "settings-storage-details"}
	state.SaveView(caller)
	for _, object := range []string{"details", "diagnostics"} {
		route := Route{Page: Storage, Object: object}
		resolved, resolveErr := Resolve(route)
		s.Require().NoError(resolveErr)
		s.Equal(route, resolved)
		_, navigateErr := state.Navigate(route)
		s.Require().NoError(navigateErr)
		s.Equal(View{}, state.Current().View)
	}
	_, err = Resolve(Route{Page: Storage, Object: "unknown"})
	s.ErrorIs(err, ErrUnknownTarget)
	_, err = state.Navigate(Route{Page: Storage, Anchor: "storage-information"})
	s.Require().NoError(err)
	s.Equal(caller, state.Current().View)
}

func (s *NavigationSuite) TestLicenseSearchAndRoutesStayLocalAndRejectUnknownComponents() {
	for _, query := range []string{"licenses", "open source", "attributions", "лицензии", "открытый код"} {
		s.Run(query, func() {
			results := Search(query)
			s.Require().NotEmpty(results)
			s.Equal(Route{Page: About, Object: "licenses"}, results[0].Route)
		})
	}
	for _, route := range []Route{
		{Page: About}, {Page: About, Object: "licenses"},
	} {
		resolved, err := Resolve(route)
		s.Require().NoError(err)
		s.Equal(route, resolved)
	}
	components, err := licenses.Load()
	s.Require().NoError(err)
	for _, component := range components {
		route := Route{Page: About, Object: "licenses/" + component.ID}
		resolved, resolveErr := Resolve(route)
		s.Require().NoError(resolveErr)
		s.Equal(route, resolved)
	}
	state, err := NewState(Route{Page: About, Object: "licenses"})
	s.Require().NoError(err)
	before := state.Current()
	for _, object := range []string{"licenses/", "licenses/not-a-shipped-component", "unknown"} {
		changed, routeErr := state.Navigate(Route{Page: About, Object: object})
		s.ErrorIs(routeErr, ErrUnknownTarget)
		s.False(changed)
		s.Equal(before, state.Current())
	}
}

func (s *NavigationSuite) TestCategoryViewsRestoreAndObjectViewIsSeparate() {
	state, err := NewState(Route{Page: General})
	s.Require().NoError(err)
	generalView := View{Scroll: 0.4, FocusID: "login"}
	state.SaveView(generalView)
	changed, err := state.Navigate(Route{Page: Appearance})
	s.Require().NoError(err)
	s.True(changed)
	s.Equal(View{}, state.Current().View)
	appearanceView := View{Scroll: 0.8, FocusID: "interface-scale"}
	state.SaveView(appearanceView)
	_, err = state.Navigate(Route{Page: Calculator})
	s.Require().NoError(err)
	_, err = state.Navigate(Route{Page: General})
	s.Require().NoError(err)
	s.Equal(generalView, state.Current().View)
	_, err = state.Navigate(Route{Page: Appearance, Anchor: "interface-scale"})
	s.Require().NoError(err)
	s.Equal(appearanceView, state.Current().View)
	_, err = state.Navigate(Route{Page: Appearance, Object: "problems"})
	s.Require().NoError(err)
	objectView := View{Scroll: 0.2, FocusID: "theme-problems"}
	state.SaveView(objectView)
	_, err = state.Navigate(Route{Page: General})
	s.Require().NoError(err)
	s.Equal(generalView, state.Current().View)
	_, err = state.Navigate(Route{Page: Appearance, Object: "problems"})
	s.Require().NoError(err)
	s.Equal(objectView, state.Current().View)
}

func (s *NavigationSuite) TestInvalidRouteDoesNotMutateState() {
	state, err := NewState(Route{Page: General})
	s.Require().NoError(err)
	state.SaveView(View{Scroll: 0.6, FocusID: "login"})
	before := state.Current()
	changed, err := state.Navigate(Route{Page: General, Anchor: "missing"})
	s.ErrorIs(err, ErrUnknownTarget)
	s.False(changed)
	s.Equal(before, state.Current())
}
