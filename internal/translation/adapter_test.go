package translation

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"github.com/woozymasta/transitext"
	"github.com/woozymasta/transitext/providers/yandexfree"

	"runix/internal/translationwire"
)

type adapterSuite struct{ suite.Suite }

func TestAdapterSuite(t *testing.T) { suite.Run(t, new(adapterSuite)) }

func (s *adapterSuite) TestUnavailableProviderNeverSendsToAdmittedService() {
	calls := 0
	engine := newEngine(map[string]adapter{
		"yandex": adapterFunc(func(context.Context, string, string, string) (exchange, error) {
			calls++
			return exchange{Text: "translation", Source: "en"}, nil
		}),
	}, newTestOperationClock())
	defer engine.Close()
	for _, provider := range []string{"google", "deepl", "unknown"} {
		req := request("en", "ru", "private text")
		req.Provider = provider
		_, err := engine.Translate(context.Background(), req)
		var safe *Error
		s.Require().ErrorAs(err, &safe)
		s.Equal(Unavailable, safe.Category)
	}
	s.Zero(calls)
}

type adapterFunc func(context.Context, string, string, string) (exchange, error)

func (f adapterFunc) translate(ctx context.Context, source, target, text string) (exchange, error) {
	return f(ctx, source, target, text)
}

func (s *adapterSuite) TestGuardValidatesBoundedResponseAndTarget() {
	for _, tc := range []struct {
		name, body, target string
		wantErr            bool
	}{
		{name: "regional brazilian target", body: `{"code":200,"text":["ответ"],"lang":"en-pt-BR"}`, target: "pt-BR"},
		{name: "regional portuguese target", body: `{"code":200,"text":["ответ"],"lang":"en-pt"}`, target: "pt-PT"},
		{
			name: "unrecognized destination", body: `{"code":200,"text":["answer"],"lang":"en-xx"}`,
			target: "ru", wantErr: true,
		},
		{name: "missing detection", body: `{"code":200,"text":["ответ"]}`, target: "ru"},
		{name: "complete", body: `{"code":200,"text":["ответ"],"lang":"zz-ru"}`, target: "ru"},
		{name: "partial", body: `{"code":200,"text":["one","two"],"lang":"en-ru"}`, target: "ru", wantErr: true},
		{name: "wrong target", body: `{"code":200,"text":["ok"],"lang":"en-de"}`, target: "ru", wantErr: true},
		{name: "oversize", body: strings.Repeat("x", (1<<20)+1), target: "ru", wantErr: true},
		{
			name: "invalid utf8", body: "{\"code\":200,\"text\":[\"\xff\"],\"lang\":\"en-ru\"}",
			target: "ru", wantErr: true,
		},
	} {
		s.Run(tc.name, func() {
			base := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				s.Equal("https", req.URL.Scheme)
				s.Equal("translate.yandex.net", req.URL.Host)
				s.Empty(req.Header.Get("Proxy-Authorization"))
				return response(http.StatusOK, tc.body), nil
			})}
			client := guardedYandexClient(base)
			ctx := translationwire.WithTargetContext(s.T().Context(), tc.target)
			req, err := http.NewRequestWithContext(ctx, http.MethodPost,
				"https://translate.yandex.net/api/v1/tr.json/translate", strings.NewReader("text=x"))
			s.Require().NoError(err)
			resp, err := client.Do(req)
			if tc.wantErr {
				s.Error(err)
				var invalid translationwire.InvalidResponseError
				s.ErrorAs(err, &invalid)
				return
			}
			s.Require().NoError(err)
			s.Equal(http.StatusOK, resp.StatusCode)
			body, readErr := io.ReadAll(resp.Body)
			s.NoError(readErr)
			s.NoError(resp.Body.Close())
			s.Contains(string(body), "ответ")
		})
	}
}

func (s *adapterSuite) TestYandexRegionalTargetsBeforeAndAfterDetection() {
	for _, tc := range []struct {
		source, target, requestLang, responseLang, detected string
	}{
		{source: "en", target: "pt-BR", requestLang: "en-pt-BR", responseLang: "en-pt-BR", detected: "en"},
		{source: "pt-br", target: "en", requestLang: "pt-BR-en", responseLang: "pt-BR-en", detected: "pt-br"},
		{source: "en", target: "pt-PT", requestLang: "en-pt", responseLang: "en-pt", detected: "en"},
		{source: "auto", target: "pt-BR", requestLang: "pt-BR", responseLang: "ja-pt-BR", detected: "ja"},
		{source: "auto", target: "pt-PT", requestLang: "pt", responseLang: "ja-pt", detected: "ja"},
	} {
		s.Run(tc.source+" to "+tc.target, func() {
			client := guardedYandexClient(&http.Client{
				Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
					body, err := io.ReadAll(req.Body)
					s.Require().NoError(err)
					form, err := url.ParseQuery(string(body))
					s.Require().NoError(err)
					s.Equal(tc.requestLang, form.Get("lang"))
					return response(http.StatusOK,
						`{"code":200,"text":["translation"],"lang":"`+tc.responseLang+`"}`), nil
				}),
			})
			adapter := &yandexAdapter{translator: yandexfree.New(yandexfree.Options{
				HTTPClient: client, MaxItems: 1, MaxChars: 10000, MaxTextChars: 10000,
			})}
			result, err := adapter.translate(context.Background(), tc.source, tc.target, "text")
			s.Require().NoError(err)
			s.Equal(tc.detected, result.Source)
			s.Equal("translation", result.Text)
		})
	}
}

func (s *adapterSuite) TestRecipientAndStatusFailuresAreSafe() {
	calls := 0
	client := guardedYandexClient(&http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		calls++
		return response(http.StatusTooManyRequests, "secret response"), nil
	})})
	request, err := http.NewRequestWithContext(s.T().Context(), http.MethodPost,
		"https://example.com/api/v1/tr.json/translate", nil)
	s.Require().NoError(err)
	resp, err := client.Do(request)
	if resp != nil {
		s.NoError(resp.Body.Close())
	}
	s.Error(err)
	s.Zero(calls)

	request, err = http.NewRequestWithContext(s.T().Context(), http.MethodPost,
		"https://translate.yandex.net/api/v1/tr.json/translate", nil)
	s.Require().NoError(err)
	resp, err = client.Do(request)
	if resp != nil {
		s.NoError(resp.Body.Close())
	}
	s.Error(err)
	s.Equal(1, calls)
	var status interface {
		StatusCodeValue() int
		RetryAfterValue() string
	}
	s.Require().ErrorAs(err, &status)
	s.Equal(http.StatusTooManyRequests, status.StatusCodeValue())
	s.NotContains(err.Error(), "secret")
	s.Equal(&Error{Category: RateLimited}, sanitizeAdapterError(context.Background(), err))
}

func (s *adapterSuite) TestYandexMapsChineseScriptRequestCode() {
	translator := &recordingTranslator{result: transitext.Result{Items: []transitext.TranslatedItem{{
		ID: translationRequestID, Text: "translation",
	}}}}
	adapter := &yandexAdapter{translator: translator}
	result, err := adapter.translate(context.Background(), "zh-Hans", "en", "text")
	s.Require().NoError(err)
	s.Empty(result.Source)
	s.Equal("zh-CN", translator.request.SourceLang)
	s.Equal("en", translator.request.TargetLang)
}

type recordingTranslator struct {
	request transitext.Request
	result  transitext.Result
}

func (f *recordingTranslator) Translate(_ context.Context, request transitext.Request) (transitext.Result, error) {
	f.request = request
	return f.result, nil
}

func (f *recordingTranslator) Capabilities() transitext.Capabilities {
	return transitext.Capabilities{}
}

func (s *adapterSuite) TestUnrecognizedDetectionRemainsUnknown() {
	adapter := &yandexAdapter{translator: fixedTranslator{result: transitext.Result{Items: []transitext.TranslatedItem{{
		ID: translationRequestID, Text: "translation", DetectedSource: "zz",
	}}}}}
	result, err := adapter.translate(context.Background(), "auto", "ru", "text")
	s.Require().NoError(err)
	s.Equal(exchange{Text: "translation"}, result)
}

func (s *adapterSuite) TestExplicitDirectionContradictionFails() {
	translator := &recordingTranslator{result: transitext.Result{Items: []transitext.TranslatedItem{{
		ID: translationRequestID, Text: "translation", DetectedSource: "ru",
	}}}}
	adapter := &yandexAdapter{translator: translator}
	_, err := adapter.translate(context.Background(), "en", "ru", "text")
	s.Equal(&Error{Category: InvalidResponse}, err)
}

func (s *adapterSuite) TestRetryAfterHonorsSecondsAndHTTPDates() {
	s.Equal(2*time.Minute, parseRetryAfter("120"))
	s.Equal(999999999*time.Second, parseRetryAfter("999999999"))
	s.Equal(time.Duration(1<<63-1), parseRetryAfter("18446744073709551615"))
	s.Zero(parseRetryAfter("Wed, 21 Oct 2015 07:28:00 GMT"))
	s.Zero(parseRetryAfter("secret-invalid-header"))
	future := time.Now().Add(2 * time.Minute).UTC().Truncate(time.Second)
	s.InDelta(float64(time.Until(future)), float64(parseRetryAfter(future.Format(http.TimeFormat))),
		float64(time.Second))
}

type fixedTranslator struct{ result transitext.Result }

func (f fixedTranslator) Translate(context.Context, transitext.Request) (transitext.Result, error) {
	return f.result, nil
}
func (f fixedTranslator) Capabilities() transitext.Capabilities { return transitext.Capabilities{} }

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func response(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}
