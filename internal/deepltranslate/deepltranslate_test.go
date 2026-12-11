package deepltranslate

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
)

type fixtureSuite struct {
	suite.Suite
	client             *Client
	calls              int
	requests           []*http.Request
	statuses           []int
	translationPayload string
}

func (s *fixtureSuite) SetupTest() {
	s.calls = 0
	s.requests = nil
	s.statuses = nil
	s.translationPayload = ""
	s.client = &Client{http: &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			s.calls++
			s.requests = append(s.requests, r.Clone(r.Context()))
			status := 200
			if len(s.statuses) > 0 {
				status = s.statuses[0]
				s.statuses = s.statuses[1:]
			}
			payload := `{"results":[{"trackId":1552407475,"bundleId":"com.linguee.DeepLMobileTranslator",` +
				`"sellerName":"DeepL SE","version":"26.61"}]}`
			if r.URL.Host == "oneshot-free.www.deepl.com" {
				payload = `{"translations":[{"text":"translated","detected_source_language":"EN"}]}`
				if s.translationPayload != "" {
					payload = s.translationPayload
				}
			}
			if status != 200 {
				payload = `denied`
			}
			header := make(http.Header)
			if status == http.StatusFound {
				header.Set("Location", "https://example.invalid/redirect")
			}
			return &http.Response{
				StatusCode: status, Header: header, Body: io.NopCloser(strings.NewReader(payload)), Request: r,
			}, nil
		}),
	}, instanceID: "stable-instance", sessionID: "stable-session"}
}
func (s *fixtureSuite) TearDownTest() { s.client.Close() }
func (s *fixtureSuite) TestLookupCacheAndWireProjection() {
	result, err := s.client.Translate(context.Background(), "auto", "ru", "hello")
	s.Require().NoError(err)
	s.Equal(Result{Text: "translated", Source: "en"}, result)
	s.Equal(2, s.calls)
	lookup, post := s.requests[0], s.requests[1]
	s.Equal("GET", lookup.Method)
	s.Equal(lookupURL, lookup.URL.String())
	s.Equal("POST", post.Method)
	s.Equal(translateURL, post.URL.String())
	s.Equal("None", post.Header.Get("Authorization"))
	s.Equal("DeepL/26.61 CFNetwork/3826.600.41 Darwin/25.0.0", post.Header.Get("User-Agent"))
	body, _ := io.ReadAll(post.Body)
	s.Contains(string(body), `"usage_type":"translate"`)
	s.NotContains(string(body), `"source_lang"`)
	s.Contains(string(body), `"target_lang":"ru"`)
	_, err = s.client.Translate(context.Background(), "en", "en-US", "hello")
	s.NoError(err)
	s.Equal(3, s.calls)
	s.Equal("POST", s.requests[2].Method)
}

func (s *fixtureSuite) TestEnglishTargetMappingAndDetectedVariant() {
	s.translationPayload = `{"translations":[{"text":"translated","detected_source_language":"EN-US"}]}`
	result, err := s.client.Translate(context.Background(), "auto", "en", "hello")
	s.Require().NoError(err)
	s.Equal(Result{Text: "translated", Source: "en-us"}, result)
	body, readErr := io.ReadAll(s.requests[1].Body)
	s.Require().NoError(readErr)
	s.Contains(string(body), `"target_lang":"en-US"`)
}

func (s *fixtureSuite) TestContradictoryDetectedSourceFails() {
	s.translationPayload = `{"translations":[{"text":"translated","detected_source_language":"fr"}]}`
	_, err := s.client.Translate(context.Background(), "en", "ru", "hello")
	s.Equal(&Error{Kind: "invalid_response"}, err)
}

func (s *fixtureSuite) TestInvalidUTF8InputAndResponseFail() {
	_, err := s.client.Translate(context.Background(), "auto", "ru", string([]byte{0xff}))
	s.Equal(&Error{Kind: "invalid_input"}, err)
	s.Zero(s.calls)

	s.translationPayload = `{"translations":[{"text":"` + string([]byte{0xff}) + `"}]}`
	_, err = s.client.Translate(context.Background(), "auto", "ru", "hello")
	s.Equal(&Error{Kind: "invalid_response"}, err)
}

func (s *fixtureSuite) TestDeniedTranslationSendsOnce() {
	s.statuses = []int{200, 403}
	_, err := s.client.Translate(context.Background(), "en", "ru", "hello")
	var providerErr *Error
	s.ErrorAs(err, &providerErr)
	s.Equal("access_denied", providerErr.Kind)
	s.Equal(403, providerErr.Status)
	s.Equal(2, s.calls)
}

func (s *fixtureSuite) TestBoundsAndContext() {
	_, err := s.client.Translate(context.Background(), "en", "ru", strings.Repeat("😀", 751))
	var providerErr *Error
	s.ErrorAs(err, &providerErr)
	s.Equal("too_long", providerErr.Kind)
	s.Zero(s.calls)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = s.client.Translate(ctx, "en", "ru", "hello")
	s.Error(err)
	s.Zero(s.calls)
}

func (s *fixtureSuite) TestLookupDenialStopsBeforeTranslation() {
	s.statuses = []int{http.StatusForbidden}
	_, err := s.client.Translate(context.Background(), "en", "ru", "hello")
	var providerErr *Error
	s.ErrorAs(err, &providerErr)
	s.Equal("access_denied", providerErr.Kind)
	s.Equal(http.StatusForbidden, providerErr.Status)
	s.Equal(1, s.calls)
}

func (s *fixtureSuite) TestUnchangedTextIsValidAndUTF16LimitIsInclusive() {
	s.translationPayload = `{"translations":[{"text":"hello","detected_source_language":"en"}]}`
	result, err := s.client.Translate(context.Background(), "en", "ru", "hello")
	s.Require().NoError(err)
	s.Equal("hello", result.Text)
	s.Equal(2, s.calls)

	s.calls = 0
	s.requests = nil
	s.translationPayload = ""
	_, err = s.client.Translate(context.Background(), "en", "ru", strings.Repeat("😀", 750))
	s.NoError(err)
	s.Equal(1, s.calls)
}

func (s *fixtureSuite) TestResponseLimitAndRateLimit() {
	s.translationPayload = strings.Repeat("x", maxResponse+1)
	_, err := s.client.Translate(context.Background(), "en", "ru", "hello")
	var providerErr *Error
	s.ErrorAs(err, &providerErr)
	s.Equal("invalid_response", providerErr.Kind)
	s.Equal(2, s.calls)

	s.translationPayload = ""
	s.statuses = []int{http.StatusTooManyRequests}
	_, err = s.client.Translate(context.Background(), "en", "ru", "hello")
	s.ErrorAs(err, &providerErr)
	s.Equal("rate_limited", providerErr.Kind)
	s.Equal(http.StatusTooManyRequests, providerErr.Status)
	s.Equal(3, s.calls)
}

func (s *fixtureSuite) TestNoticeAndRedirectAreNotTranslations() {
	s.translationPayload = `{"message":"The client must be updated",` +
		`"translations":[{"text":"notice","detected_source_language":"en"}]}`
	_, err := s.client.Translate(context.Background(), "en", "ru", "hello")
	var providerErr *Error
	s.ErrorAs(err, &providerErr)
	s.Equal("invalid_response", providerErr.Kind)
	s.Equal(2, s.calls)

	s.requests = nil
	s.statuses = []int{http.StatusFound}
	_, err = s.client.Translate(context.Background(), "en", "ru", "hello")
	s.ErrorAs(err, &providerErr)
	s.Equal(302, providerErr.Status)
	s.Equal(3, s.calls)
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestFixtureSuite(t *testing.T)                                       { suite.Run(t, new(fixtureSuite)) }

func TestNewCopiesCapturedRouteAndTLS(t *testing.T) {
	roots := x509.NewCertPool()
	proxy := func(*http.Request) (*url.URL, error) { return url.Parse("http://proxy.capture.invalid:8080") }
	dial := func(context.Context, string, string) (net.Conn, error) { return nil, nil }
	base := &http.Transport{
		Proxy: proxy, DialContext: dial,
		TLSClientConfig: &tls.Config{
			RootCAs: roots, ServerName: "oneshot-free.www.deepl.com", MinVersion: tls.VersionTLS12,
		},
		TLSHandshakeTimeout: 4 * time.Second, ResponseHeaderTimeout: 5 * time.Second,
	}
	client, err := New(base)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if client.transport.Proxy == nil || client.transport.DialContext == nil ||
		client.transport.TLSHandshakeContext == nil {
		t.Fatal("captured proxy, dialer, or Safari TLS handshake missing")
	}
	proxyURL, err := client.transport.Proxy(&http.Request{
		URL: &url.URL{Scheme: "https", Host: "oneshot-free.www.deepl.com"},
	})
	if err != nil || proxyURL.Host != "proxy.capture.invalid:8080" {
		t.Fatalf("captured proxy route not preserved: %v", err)
	}
	if reflect.ValueOf(client.transport.DialContext).Pointer() != reflect.ValueOf(dial).Pointer() {
		t.Fatal("captured custom dialer not preserved")
	}
	if client.transport.TLSClientConfig.RootCAs != roots ||
		client.transport.TLSClientConfig.ServerName != "oneshot-free.www.deepl.com" ||
		client.transport.TLSClientConfig.MinVersion != tls.VersionTLS12 {
		t.Fatal("TLS verification configuration was not copied")
	}
	if client.transport.TLSHandshakeTimeout != 4*time.Second ||
		client.transport.ResponseHeaderTimeout != 5*time.Second {
		t.Fatal("transport timeouts were not copied")
	}
	second, err := New(base)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	if client.instanceID != second.instanceID || client.sessionID != second.sessionID {
		t.Fatal("mobile identity changed across client reconstruction")
	}
}

func TestNewKeepsDialOnlyProxyRoute(t *testing.T) {
	dial := func(context.Context, string, string) (net.Conn, error) { return nil, nil }
	base := &http.Transport{DialContext: dial}
	client, err := New(base)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if client.transport.Proxy != nil {
		t.Fatal("dial-only route acquired an ambient HTTP proxy")
	}
	if reflect.ValueOf(client.transport.DialContext).Pointer() != reflect.ValueOf(dial).Pointer() {
		t.Fatal("captured SOCKS-style dialer was not preserved")
	}
}
