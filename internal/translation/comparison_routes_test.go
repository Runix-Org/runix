package translation

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"

	"github.com/woozymasta/transitext/providers/bingfree"
	"runix/internal/confirmation"
	"runix/internal/networksettings"
	"runix/internal/preferences"
)

func (s *integrationSuite) TestComparisonKeepsIndependentDirectAndProxyRoutes() {
	var proxyCalls, directCalls atomic.Int64
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxyCalls.Add(1)
		s.Equal(http.MethodConnect, r.Method)
		s.Equal("www.bing.com:443", r.Host)
		w.WriteHeader(http.StatusForbidden)
	}))
	defer proxy.Close()
	s.T().Setenv("HTTPS_PROXY", proxy.URL)
	s.T().Setenv("https_proxy", proxy.URL)
	manager, err := networksettings.New(preferences.New(s.T().TempDir()))
	s.Require().NoError(err)
	defer manager.Close()
	s.Require().NoError(manager.Save(s.T().Context(),
		networksettings.Config{Mode: "custom", URL: proxy.URL}, "", false))
	origin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		directCalls.Add(1)
		s.Empty(r.Header.Get("Proxy-Authorization"))
		if !s.NoError(r.ParseForm()) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		s.Equal("Synthetic comparison text", r.Form.Get("text"))
		s.Equal("en-ru", r.Form.Get("lang"))
		_, _ = io.WriteString(w, `{"code":200,"text":["Синтетический текст"],"lang":"en-ru"}`)
	}))
	defer origin.Close()
	yandex, cleanup := s.adapterFor(origin)
	defer cleanup()
	bing := &bingAdapter{translator: bingfree.New(bingfree.Options{
		HTTPClient: guardedBingClient(manager.Client()), MaxItems: 1, MaxChars: 1000, MaxTextChars: 1000,
	})}
	engine := newEngine(map[string]adapter{"yandex": yandex, "microsoft": bing}, newTestOperationClock())
	settings := DefaultSettings()
	settings.EnabledProviders = []string{"yandex", "microsoft"}
	service := newService(&memoryPreferenceStore{}, engine, settings)
	defer service.Close()
	intent := service.NewIntent(context.Background())
	defer intent.Cancel()
	request := Request{Provider: "yandex", Source: "en", Target: "ru", Text: "Synthetic comparison text"}
	consent, err := service.RequireComparisonConsent(intent, []string{"yandex", "microsoft"}, request)
	s.Require().NoError(err)
	message := consent.Confirmation("comparison-route-test").Message
	s.Contains(message, "bypasses the application and environment proxies")
	s.Contains(message, "Follows the committed application network setting")
	s.Zero(directCalls.Load())
	s.Zero(proxyCalls.Load())
	grant, err := service.Resolve(consent, confirmation.Confirmed)
	s.Require().NoError(err)
	result, err := service.TranslateComparison(intent, grant, request)
	s.Require().NoError(err)
	s.Equal("Синтетический текст", result.Text)
	request.Provider = "microsoft"
	_, err = service.TranslateComparison(intent, grant, request)
	var safe *Error
	s.Require().ErrorAs(err, &safe)
	s.Equal(Network, safe.Category)
	s.Equal(int64(1), directCalls.Load(), "failed proxy traffic must never fall back to the direct route")
	s.Equal(int64(1), proxyCalls.Load(), "a denied proxy request must not retry")
	s.Equal("Синтетический текст", result.Text, "a failed neighbor must not change a successful result")
}
