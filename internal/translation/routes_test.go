package translation

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"runix/internal/networksettings"
	"runix/internal/preferences"
)

func (s *PreferencesSuite) TestRouteDefaultsAndMalformedIntentSurviveUnrelatedSave() {
	store := &memoryPreferenceStore{root: map[string]json.RawMessage{"translation": json.RawMessage(
		`{"preferredLanguages":["en"],` +
			`"providerRoutes":{"google":"future","deepl":false,"yandex":"proxy","unknown":{"keep":true}}}`)}}
	settings, err := loadSettings(store)
	s.Require().NoError(err)
	s.Equal(RouteDirect, settings.ProviderRoute("microsoft"))
	s.Equal(RouteProxy, settings.ProviderRoute("yandex"))
	s.Empty(settings.ProviderRoute("google"))
	s.Empty(settings.ProviderRoute("deepl"))
	s.Zero(store.writes)
	before := store.root[settingsKey]
	settings.AutoTranslate = false
	s.Require().NoError(saveSettings(store, settings))
	var old, next map[string]json.RawMessage
	s.Require().NoError(json.Unmarshal(before, &old))
	s.Require().NoError(json.Unmarshal(store.root[settingsKey], &next))
	s.JSONEq(string(old["providerRoutes"]), string(next["providerRoutes"]))
	s.Equal(RouteGlobal, DefaultSettings().ProviderRoute("deepl"))
	for _, id := range []string{"google", "microsoft", "yandex"} {
		s.Equal(RouteDirect, DefaultSettings().ProviderRoute(id))
	}
}

func (s *serviceSuite) TestOneRouteCommitPreservesUnknownValuesAndRollsBackOnFailure() {
	store := &memoryPreferenceStore{root: map[string]json.RawMessage{
		"other": json.RawMessage(`{"keep":true}`), "translation": json.RawMessage(
			`{"providerRoutes":{"google":"future","deepl":false,"unknown":{"keep":true}}}`),
	}}
	settings, err := loadSettings(store)
	s.Require().NoError(err)
	service := newService(store, testEngine(&recordingAdapter{}, newTestOperationClock()), settings)
	defer service.Close()
	before := service.Snapshot()
	store.updateErr = errors.New("synthetic save failure")
	s.ErrorIs(service.SaveProviderRoute(before.Revision, "google", RouteGlobal), ErrSave)
	s.Equal(before, service.Snapshot())
	store.updateErr = nil
	// An unrelated transaction added another entry since the domain snapshot was loaded.
	s.Require().NoError(store.Update(func(root map[string]json.RawMessage) error {
		root[settingsKey] = json.RawMessage(
			`{"providerRoutes":{"google":"future","deepl":false,"unknown":{"keep":true},"later":"custom"}}`)
		return nil
	}))
	s.Require().NoError(service.SaveProviderRoute(before.Revision, "google", RouteGlobal))
	var saved struct {
		Routes map[string]json.RawMessage `json:"providerRoutes"`
	}
	s.Require().NoError(json.Unmarshal(store.root[settingsKey], &saved))
	s.JSONEq(`"global"`, string(saved.Routes["google"]))
	s.JSONEq(`false`, string(saved.Routes["deepl"]))
	s.JSONEq(`{"keep":true}`, string(saved.Routes["unknown"]))
	s.JSONEq(`"custom"`, string(saved.Routes["later"]))
	s.Equal(before.Settings.EnabledProviders, service.Snapshot().Settings.EnabledProviders)
	s.Equal(before.Settings.DefaultProvider, service.Snapshot().Settings.DefaultProvider)
	s.ErrorIs(service.SaveProviderRoute(before.Revision, "google", RouteDirect), ErrStaleIntent)
}

func (s *serviceSuite) TestRoutePersistsInConfigAcrossServiceRestart() {
	root := s.T().TempDir()
	store := preferences.New(root)
	manager := testNetworkManager(s.T(), store)
	service, err := NewService(store, manager)
	s.Require().NoError(err)
	s.Require().NoError(service.SaveProviderRoute(service.Snapshot().Revision, "deepl", RouteDirect))
	service.Close()
	data, err := os.ReadFile(filepath.Join(root, "runix", "config.json"))
	s.Require().NoError(err)
	s.Contains(string(data), `"providerRoutes"`)
	restarted, err := NewService(store, manager)
	s.Require().NoError(err)
	defer restarted.Close()
	s.Equal(RouteDirect, restarted.Snapshot().Settings.ProviderRoute("deepl"))
	s.Equal(DefaultSettings().EnabledProviders, restarted.Snapshot().Settings.EnabledProviders)
	s.Require().NoError(restarted.SaveProviderRoute(restarted.Snapshot().Revision, "deepl", RouteGlobal))
	s.Equal(RouteGlobal, restarted.Snapshot().Settings.ProviderRoute("deepl"))
}

func (s *serviceSuite) TestNewRouteChoicesRejectLegacyProxyWrites() {
	store := &memoryPreferenceStore{root: map[string]json.RawMessage{}}
	settings := DefaultSettings()
	service := newService(store, testEngine(&recordingAdapter{}, newTestOperationClock()), settings)
	defer service.Close()
	before := service.Snapshot()
	var routeError *Error
	s.ErrorAs(service.SaveProviderRoute(before.Revision, "yandex", RouteProxy), &routeError)
	s.Equal(InvalidInput, routeError.Category)
	s.Equal(before, service.Snapshot())
}

func (s *serviceSuite) TestRouteChangeCancelsActiveWorkWithoutResettingCooldown() {
	started, release := make(chan struct{}), make(chan struct{})
	service, a, _ := s.fixture(enabledSettings(), adapterReply{started: started, release: release})
	intent := service.NewIntent(s.T().Context())
	defer intent.Cancel()
	done := make(chan error, 1)
	go func() { _, err := service.Translate(intent, request("en", "ru", "synthetic")); done <- err }()
	<-started
	state := service.engine.providers["yandex"]
	service.engine.mu.Lock()
	next := state.next
	state.cooldown = service.engine.clock.Now().Add(time.Minute)
	cooldown := state.cooldown
	service.engine.mu.Unlock()
	s.Require().NoError(service.SaveProviderRoute(service.Snapshot().Revision, "yandex", RouteGlobal))
	select {
	case err := <-done:
		s.Equal(Cancelled, operationError(err).Category)
	case <-time.After(time.Second):
		s.FailNow("route change did not cancel active translation")
	}
	service.engine.mu.Lock()
	s.Equal(next, state.next)
	s.Equal(cooldown, state.cooldown)
	service.engine.mu.Unlock()
	s.Len(a.snapshot(), 1)
	_, err := service.Translate(intent, request("en", "ru", "synthetic"))
	s.Equal(RateLimited, operationError(err).Category)
}

func (s *serviceSuite) TestProxyUnavailableAndInvalidRouteSendNothing() {
	var calls atomic.Int64
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(403)
	}))
	defer proxy.Close()
	store := preferences.New(s.T().TempDir())
	s.Require().NoError(store.Update(func(values map[string]json.RawMessage) error {
		values[settingsKey] = json.RawMessage(`{"providerRoutes":{"yandex":"proxy"}}`)
		return nil
	}))
	manager := testNetworkManager(s.T(), store)
	s.Require().NoError(manager.Save(s.T().Context(), networksettings.Config{Mode: "direct"}, "", false))
	service, err := NewService(store, manager)
	s.Require().NoError(err)
	defer service.Close()
	intent := service.NewIntent(s.T().Context())
	defer intent.Cancel()
	_, err = service.Translate(intent, request("en", "ru", "synthetic"))
	s.Equal(RouteUnavailable, operationError(err).Category)
	s.Equal("Global network settings", service.RouteStatus("deepl").Label)
	s.Equal("Unavailable", service.RouteStatus("yandex").Label)
	s.NotEmpty(service.RouteStatus("yandex").Reason)
	s.Zero(calls.Load())
}

func (s *sessionSuite) TestOtherProviderRouteChangePreservesReadySession() {
	provider := &recordingAdapter{replies: []adapterReply{{result: exchange{Text: "ответ", Source: "en"}}}}
	settings := authorizedSettings()
	settings.AutoTranslate = false
	controller, service, _ := s.fixture(settings, provider)
	controller.Open("synthetic")
	choices := controller.View().Choices
	choices.Source = "en"
	choices.Target = "ru"
	controller.Choose(choices)
	s.Require().NoError(controller.TranslateNow(controller.View().Identity))
	ready := s.state(controller, Ready)
	s.Require().NoError(service.SaveProviderRoute(service.Snapshot().Revision, "microsoft", RouteDirect))
	after := controller.View()
	s.Equal(ready.Identity, after.Identity)
	s.Equal(ready.Result, after.Result)
	s.True(after.CanCopy)
	s.Require().NoError(service.SaveProviderRoute(service.Snapshot().Revision, "yandex", RouteGlobal))
	changed := controller.View()
	s.NotEqual(ready.Identity, changed.Identity)
	s.Equal(ready.Result, changed.Result)
	s.True(changed.ResultStale)
	s.False(changed.CanCopy)
	s.Len(provider.snapshot(), 1)
}

func (s *adapterSuite) TestGoogleExactTextSegmentsDetectionAndSingleAttempt() {
	text := "  Please open \"C:\\Users\\Ada\\file.txt\".\n🙂 "
	calls := 0
	base := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		s.Equal(text, req.URL.Query().Get("q"))
		s.Equal("auto", req.URL.Query().Get("sl"))
		s.Equal("ru", req.URL.Query().Get("tl"))
		return response(200, `[[["Первая строка.\n","First line.\n",null,null,1],`+
			`["Вторая 🙂","Second 🙂",null,null,1],[null,null,"Vtoraya"],[null,null,null,"Second"]],null,"en"]`), nil
	})}
	a, err := makeAdapter("google", base)
	s.Require().NoError(err)
	result, err := a.translate(s.T().Context(), "auto", "ru", text)
	s.Require().NoError(err)
	s.Equal("Первая строка.\nВторая 🙂", result.Text)
	s.Equal("en", result.Source)
	s.Equal(1, calls)
	for _, status := range []int{302, 403, 429, 451} {
		s.Run(http.StatusText(status), func() {
			sends := 0
			a, err := makeAdapter("google", &http.Client{Transport: roundTripFunc(func(
				*http.Request,
			) (*http.Response, error) {
				sends++
				resp := response(status, "private failure")
				resp.Header.Set("Location", "https://elsewhere.invalid/")
				return resp, nil
			})})
			s.Require().NoError(err)
			_, err = a.translate(context.Background(), "en", "ru", "synthetic")
			s.Require().Error(err)
			s.Equal(1, sends)
			s.NotContains(err.Error(), "private failure")
		})
	}
}

func (s *operationSuite) TestDeepLUTF16BoundRejectsBeforeAdapter() {
	a := &recordingAdapter{}
	engine := newEngine(map[string]adapter{"deepl": a}, newTestOperationClock())
	defer engine.Close()
	_, err := engine.Translate(s.T().Context(), Request{
		Provider: "deepl", Source: "en", Target: "ru", Text: strings.Repeat("🙂", 751),
	})
	s.Equal(TooLong, operationError(err).Category)
	s.Empty(a.snapshot())
}

func (s *serviceSuite) TestNetworkChangeCancelsProxyButJoinsWithoutTouchingDirectWork() {
	store := preferences.New(s.T().TempDir())
	manager := testNetworkManager(s.T(), store)
	service, err := NewService(store, manager)
	s.Require().NoError(err)
	defer service.Close()
	proxyStarted, directStarted := make(chan struct{}), make(chan struct{})
	proxyRelease, directRelease := make(chan struct{}), make(chan struct{})
	proxyAdapter := &recordingAdapter{replies: []adapterReply{{started: proxyStarted, release: proxyRelease}}}
	directAdapter := &recordingAdapter{replies: []adapterReply{{
		started: directStarted, release: directRelease, result: exchange{Text: "answer", Source: "ru"},
	}}}
	s.Require().NoError(service.SaveProviderRoute(service.Snapshot().Revision, "yandex", RouteGlobal))
	service.engine.providers["yandex"].adapter = proxyAdapter
	service.engine.providers["microsoft"].adapter = directAdapter
	s.Require().NoError(service.SetProviderEnabled(service.Snapshot().Revision, "microsoft", true))
	s.Require().NoError(service.SaveProviderRoute(service.Snapshot().Revision, "microsoft", RouteDirect))
	intent := service.NewIntent(s.T().Context())
	defer intent.Cancel()
	proxyDone, directDone := make(chan error, 1), make(chan error, 1)
	go func() {
		_, translateErr := service.Translate(intent, request("en", "ru", "synthetic"))
		proxyDone <- translateErr
	}()
	go func() {
		_, translateErr := service.Translate(intent, Request{
			Provider: "microsoft", Source: "ru", Target: "en", Text: "synthetic",
		})
		directDone <- translateErr
	}()
	<-proxyStarted
	<-directStarted
	beforePolicy := service.Snapshot()
	s.Require().NoError(manager.Save(s.T().Context(), networksettings.Config{Mode: "direct"}, "", false))
	select {
	case translateErr := <-proxyDone:
		s.Equal(Cancelled, operationError(translateErr).Category)
	case <-time.After(time.Second):
		s.FailNow("network policy change did not cancel proxy work")
	}
	s.Equal(beforePolicy.Revision, service.Snapshot().Revision,
		"network policy must not replace the translation preference revision")
	select {
	case translateErr := <-directDone:
		s.FailNow("unrelated Direct work finished before release", translateErr)
	default:
	}
	close(directRelease)
	select {
	case translateErr := <-directDone:
		s.NoError(translateErr)
	case <-time.After(time.Second):
		s.FailNow("Direct work did not finish after release")
	}
	s.Len(proxyAdapter.snapshot(), 1)
	s.Len(directAdapter.snapshot(), 1)
}
