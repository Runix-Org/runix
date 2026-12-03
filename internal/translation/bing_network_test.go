package translation

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"time"

	"runix/internal/networksettings"
	"runix/internal/preferences"
)

func (s *bingAdapterSuite) TestCommittedProxyChangesApplyWithoutDirectFallback() {
	var firstCalls, secondCalls atomic.Int64
	proxy := func(calls *atomic.Int64) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			s.Equal(http.MethodConnect, r.Method)
			s.Equal("www.bing.com:443", r.Host)
			w.WriteHeader(http.StatusForbidden)
		}))
	}
	first, second := proxy(&firstCalls), proxy(&secondCalls)
	defer first.Close()
	defer second.Close()
	manager, err := networksettings.New(preferences.New(s.T().TempDir()))
	s.Require().NoError(err)
	defer manager.Close()
	s.Require().NoError(manager.Save(s.T().Context(),
		networksettings.Config{Mode: "custom", URL: first.URL}, "", false))
	engine, err := NewEngine(manager.Client())
	s.Require().NoError(err)
	defer engine.Close()
	translate := func() {
		ctx, cancel := context.WithTimeout(s.T().Context(), 2*time.Second)
		defer cancel()
		_, translateErr := engine.Translate(ctx, Request{
			Provider: "microsoft", Source: "en", Target: "ru", Text: "Synthetic text",
		})
		var safe *Error
		s.Require().ErrorAs(translateErr, &safe)
		s.Equal(Network, safe.Category)
	}
	translate()
	s.Equal(int64(1), firstCalls.Load())
	s.Zero(secondCalls.Load())
	s.Require().NoError(manager.Save(s.T().Context(),
		networksettings.Config{Mode: "custom", URL: second.URL}, "", false))
	translate()
	s.Equal(int64(1), firstCalls.Load())
	s.Equal(int64(1), secondCalls.Load())
}

func (s *bingAdapterSuite) TestBingEnabledProviderSendsDirectlyAndKeepsYandexDefault() {
	provider := &recordingAdapter{replies: []adapterReply{{result: exchange{Text: "Привет", Source: "en"}}}}
	engine := newEngine(map[string]adapter{"microsoft": provider}, newTestOperationClock())
	settings := DefaultSettings()
	settings.CloudEnabled = true
	settings.EnabledProviders = append(settings.EnabledProviders, "microsoft")
	service := newService(&memoryPreferenceStore{}, engine, settings)
	defer service.Close()
	intent := service.NewIntent(context.Background())
	defer intent.Cancel()
	request := Request{Provider: "microsoft", Source: "en", Target: "ru", Text: "Hello"}
	result, err := service.Translate(intent, request)
	s.Require().NoError(err)
	s.Equal("Привет", result.Text)
	s.Equal([]adapterCall{{"en", "ru", "Hello"}}, provider.snapshot())
	s.Equal("yandex", service.Snapshot().Settings.DefaultProvider)
}
