package translation

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"github.com/woozymasta/transitext"
	"github.com/woozymasta/transitext/providers/yandexfree"
	"runix/internal/networksettings"
	"runix/internal/preferences"
)

type integrationSuite struct{ suite.Suite }

func TestIntegrationSuite(t *testing.T) { suite.Run(t, new(integrationSuite)) }

type wireRequest struct {
	form      url.Values
	time      time.Time
	proxyAuth string
}

type yandexFixture struct {
	mu       sync.Mutex
	requests []wireRequest
	reply    func(int, url.Values) (int, http.Header, string)
}

func (f *yandexFixture) handler(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "fixture read failure", http.StatusInternalServerError)
		return
	}
	form, err := url.ParseQuery(string(body))
	if err != nil {
		http.Error(w, "fixture form failure", http.StatusInternalServerError)
		return
	}
	f.mu.Lock()
	index := len(f.requests)
	f.requests = append(f.requests, wireRequest{
		form: form, time: time.Now(), proxyAuth: r.Header.Get("Proxy-Authorization"),
	})
	f.mu.Unlock()
	status, headers, response := f.reply(index, form)
	for key, values := range headers {
		for _, value := range values {
			w.Header().Add(key, value)
		}
	}
	w.WriteHeader(status)
	_, _ = io.WriteString(w, response)
}

func (f *yandexFixture) snapshot() []wireRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]wireRequest(nil), f.requests...)
}

func (s *integrationSuite) adapterFor(origin *httptest.Server) (*yandexAdapter, func()) {
	base := networksettings.NewDirectClient()
	transport, ok := base.Transport.(*http.Transport)
	s.Require().True(ok)
	roots := x509.NewCertPool()
	roots.AddCert(origin.Certificate())
	originURL, err := url.Parse(origin.URL)
	s.Require().NoError(err)
	transport.TLSClientConfig = &tls.Config{RootCAs: roots, ServerName: "127.0.0.1", MinVersion: tls.VersionTLS12}
	transport.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, net.JoinHostPort("127.0.0.1", originURL.Port()))
	}
	client := guardedYandexClient(base)
	translator := yandexfree.New(yandexfree.Options{
		HTTPClient: client, MaxItems: 1, MaxChars: 10000, MaxTextChars: 10000,
	})
	return &yandexAdapter{translator: translator}, func() {
		client.CloseIdleConnections()
		base.CloseIdleConnections()
	}
}

func (s *integrationSuite) engineFor(fixture *yandexFixture) (*Engine, func()) {
	origin := httptest.NewTLSServer(http.HandlerFunc(fixture.handler))
	providerAdapter, cleanup := s.adapterFor(origin)
	engine := newEngine(map[string]adapter{"yandex": providerAdapter}, wallClock{})
	engine.cleanup = cleanup
	return engine, func() {
		engine.Close()
		origin.Close()
	}
}

func (s *integrationSuite) TestAutoCorrectionUsesTypedAdapterSameTextAndPacesHTTP() {
	original := "  Привет 🌍\n"
	fixture := &yandexFixture{reply: func(index int, form url.Values) (int, http.Header, string) {
		if index == 0 {
			return http.StatusOK, nil, `{"code":200,"text":["  Привет 🌍\n"],"lang":"ru-ru"}`
		}
		return http.StatusOK, nil, `{"code":200,"text":["  Hello 🌍\n"],"lang":"ru-en"}`
	}}
	engine, cleanup := s.engineFor(fixture)
	defer cleanup()
	result, err := engine.Translate(context.Background(), Request{
		Provider: "yandex", Source: "auto", Target: "ru", ReverseTarget: "en", AutoReverse: true, Text: original,
	})
	s.Require().NoError(err)
	s.Equal("  Hello 🌍\n", result.Text)
	s.Equal("ru", result.Source)
	s.Equal("en", result.Target)
	s.True(result.Reversed)
	requests := fixture.snapshot()
	s.Require().Len(requests, 2)
	s.Equal(original, requests[0].form.Get("text"))
	s.Equal("ru", requests[0].form.Get("lang"))
	s.Equal(original, requests[1].form.Get("text"))
	s.Equal("ru-en", requests[1].form.Get("lang"))
	s.Empty(requests[0].proxyAuth)
	s.Empty(requests[1].proxyAuth)
	s.GreaterOrEqual(requests[1].time.Sub(requests[0].time), 900*time.Millisecond)
}

func (s *integrationSuite) TestExplicitDirectionAndSameLanguageShortCircuit() {
	fixture := &yandexFixture{reply: func(_ int, _ url.Values) (int, http.Header, string) {
		return http.StatusOK, nil, `{"code":200,"text":["hello"],"lang":"ru-en"}`
	}}
	engine, cleanup := s.engineFor(fixture)
	defer cleanup()
	result, err := engine.Translate(context.Background(), Request{
		Provider: "yandex", Source: "ru", Target: "en", Text: "привет",
	})
	s.Require().NoError(err)
	s.Equal("hello", result.Text)
	requests := fixture.snapshot()
	s.Require().Len(requests, 1)
	s.Equal("ru-en", requests[0].form.Get("lang"))

	same, err := engine.Translate(context.Background(), Request{
		Provider: "yandex", Source: "ru", Target: "ru", Text: "same",
	})
	s.Require().NoError(err)
	s.True(same.SameLanguage)
	s.Len(fixture.snapshot(), 1)
}

func (s *integrationSuite) TestAdapterItemErrorIsSafe() {
	providerAdapter := &yandexAdapter{translator: integrationTranslator{result: transitext.Result{
		Items: []transitext.TranslatedItem{{
			ID: translationRequestID, Error: &transitext.ItemError{Message: "private provider detail"},
		}},
	}}}
	engine := newEngine(map[string]adapter{"yandex": providerAdapter}, wallClock{})
	defer engine.Close()
	_, err := engine.Translate(context.Background(), Request{
		Provider: "yandex", Source: "en", Target: "ru", Text: "text",
	})
	s.Require().Error(err)
	var safe *Error
	s.Require().ErrorAs(err, &safe)
	s.Equal(InvalidResponse, safe.Category)
	s.NotContains(err.Error(), "private provider detail")
}

func (s *integrationSuite) TestStatusMalformedAndRedirectResultsNeverRetry() {
	for _, tc := range []struct {
		name, body string
		status     int
		header     http.Header
		category   Category
	}{
		{name: "access denied", status: http.StatusForbidden, body: "private response", category: AccessDenied},
		{name: "unsupported", status: http.StatusBadRequest, body: "private response", category: Unsupported},
		{name: "too long", status: http.StatusRequestEntityTooLarge, body: "private response", category: TooLong},
		{
			name: "rate limited", status: http.StatusTooManyRequests, body: "private response",
			header: http.Header{"Retry-After": []string{"999999999"}}, category: RateLimited,
		},
		{
			name: "malformed", status: http.StatusOK,
			body: `{"code":200,"text":["one","two"],"lang":"en-ru"}`, category: InvalidResponse,
		},
		{
			name: "upstream API error", status: http.StatusOK,
			body: `{"code":400,"text":[],"lang":"en-ru"}`, category: InvalidResponse,
		},
		{
			name: "redirect", status: http.StatusFound, body: "",
			header: http.Header{"Location": []string{"https://elsewhere.invalid/"}}, category: InvalidResponse,
		},
	} {
		s.Run(tc.name, func() {
			fixture := &yandexFixture{reply: func(_ int, _ url.Values) (int, http.Header, string) {
				return tc.status, tc.header, tc.body
			}}
			engine, cleanup := s.engineFor(fixture)
			defer cleanup()
			_, err := engine.Translate(context.Background(), Request{
				Provider: "yandex", Source: "en", Target: "ru", Text: "request",
			})
			s.Require().Error(err)
			var safe *Error
			s.Require().ErrorAs(err, &safe)
			s.Equal(tc.category, safe.Category)
			s.NotContains(err.Error(), "private response")
			s.Len(fixture.snapshot(), 1)
		})
	}
}

func (s *integrationSuite) TestDirectAdapterBypassesEnvironmentAndCommittedProxyWithoutFallback() {
	var proxyRequests atomic.Int64
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxyRequests.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer proxy.Close()
	s.T().Setenv("HTTPS_PROXY", proxy.URL)
	s.T().Setenv("https_proxy", proxy.URL)
	manager, err := networksettings.New(preferences.New(s.T().TempDir()))
	s.Require().NoError(err)
	defer manager.Close()
	s.Require().NoError(manager.Save(s.T().Context(),
		networksettings.Config{Mode: "custom", URL: proxy.URL}, "", false))

	var originRequests atomic.Int64
	origin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		originRequests.Add(1)
		s.Empty(r.Header.Get("Proxy-Authorization"))
		_, _ = io.WriteString(w, `{"code":200,"text":["ok"],"lang":"en-ru"}`)
	}))
	adapter, cleanup := s.adapterFor(origin)
	defer func() {
		cleanup()
		origin.Close()
	}()
	_, err = adapter.translate(s.T().Context(), "en", "ru", "text")
	s.Require().NoError(err)
	s.Equal(int64(1), originRequests.Load())
	s.Zero(proxyRequests.Load())

	// A failed direct route is not retried through either the environment or saved proxy.
	base := networksettings.NewDirectClient()
	transport, ok := base.Transport.(*http.Transport)
	s.Require().True(ok)
	transport.DialContext = func(context.Context, string, string) (net.Conn, error) {
		return nil, context.DeadlineExceeded
	}
	direct := guardedYandexClient(base)
	request, requestErr := http.NewRequestWithContext(s.T().Context(), http.MethodPost,
		"https://translate.yandex.net/api/v1/tr.json/translate", strings.NewReader("text=x"))
	s.Require().NoError(requestErr)
	response, requestErr := direct.Do(request)
	if response != nil {
		s.NoError(response.Body.Close())
	}
	s.Error(requestErr)
	s.Zero(proxyRequests.Load())
	base.CloseIdleConnections()
}

func (s *integrationSuite) TestManagerCommittedProxyAndDirectUpdateRemainObservable() {
	var proxyRequests atomic.Int64
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxyRequests.Add(1)
		s.Equal("target.invalid", r.URL.Hostname())
		w.WriteHeader(http.StatusNoContent)
	}))
	defer proxy.Close()
	manager, err := networksettings.New(preferences.New(s.T().TempDir()))
	s.Require().NoError(err)
	defer manager.Close()
	s.Require().NoError(manager.Save(s.T().Context(),
		networksettings.Config{Mode: "custom", URL: proxy.URL}, "", false))
	request, err := http.NewRequestWithContext(s.T().Context(), http.MethodGet, "http://target.invalid/path", nil)
	s.Require().NoError(err)
	response, err := manager.Client().Do(request)
	s.Require().NoError(err)
	s.NoError(response.Body.Close())
	s.Equal(int64(1), proxyRequests.Load())

	s.Require().NoError(manager.Save(s.T().Context(), networksettings.Config{Mode: "direct"}, "", false))
	request, err = http.NewRequestWithContext(s.T().Context(), http.MethodGet, "http://target.invalid/path", nil)
	s.Require().NoError(err)
	response, err = manager.Client().Do(request)
	if response != nil {
		_ = response.Body.Close()
	}
	s.Error(err)
	s.Equal(int64(1), proxyRequests.Load())
}

func (s *integrationSuite) TestHTTPPacingWaitHonorsCancellation() {
	calls := 0
	transport := &pacedTransport{
		next: integrationRoundTripper(func(*http.Request) (*http.Response, error) {
			calls++
			return integrationResponse(http.StatusOK, `{"code":200,"text":["ok"],"lang":"en-ru"}`), nil
		}),
		token: make(chan struct{}, 1), last: time.Now(),
	}
	transport.token <- struct{}{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost,
		"https://translate.yandex.net/api/v1/tr.json/translate", nil)
	s.Require().NoError(err)
	done := make(chan error, 1)
	go func() {
		response, requestErr := transport.RoundTrip(request)
		if response != nil {
			if closeErr := response.Body.Close(); requestErr == nil {
				requestErr = closeErr
			}
		}
		done <- requestErr
	}()
	time.Sleep(20 * time.Millisecond)
	cancel()
	select {
	case requestErr := <-done:
		s.ErrorIs(requestErr, context.Canceled)
	case <-time.After(time.Second):
		s.FailNow("paced request did not stop after cancellation")
	}
	s.Zero(calls)
}

type integrationTranslator struct{ result transitext.Result }

func (t integrationTranslator) Translate(context.Context, transitext.Request) (transitext.Result, error) {
	return t.result, nil
}

func (integrationTranslator) Capabilities() transitext.Capabilities { return transitext.Capabilities{} }

type integrationRoundTripper func(*http.Request) (*http.Response, error)

func (f integrationRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func integrationResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}
