package translationprobe

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/suite"
)

type probeSuite struct {
	suite.Suite
	requests int
	status   int
	body     string
	retry    string
	last     *http.Request
	response *http.Response
}

func (s *probeSuite) SetupTest() {
	s.requests = 0
	s.status = 200
	s.retry = ""
	s.body = `[[["hello","hello",null,null,1]],null,"en"]`
}

func (s *probeSuite) transport() http.RoundTripper {
	return roundTripFunc(func(r *http.Request) (*http.Response, error) {
		s.requests++
		s.last = r.Clone(r.Context())
		status := s.status
		if status == 0 {
			status = 200
		}
		response := &http.Response{
			StatusCode: status,
			Header: http.Header{
				"Retry-After": {s.retry},
				"Location":    {"https://translate.googleapis.com/translate_a/single?redirect=1"},
			},
			Body:    io.NopCloser(strings.NewReader(s.body)),
			Request: r,
		}
		s.response = response
		return response, nil
	})
}

func (s *probeSuite) TestSingleRequestAndDirection() {
	p, err := New("google", s.transport())
	s.Require().NoError(err)
	const source = "  Привет 👋!\n\nline 2\t "
	item, err := p.Translate(context.Background(), "en", "ru", source)
	s.Require().NoError(err)
	s.Equal("hello", item.Text)
	s.Equal("admission-probe", item.ID)
	s.Equal(1, s.requests)
	s.Equal("translate.googleapis.com", s.last.URL.Host)
	s.Equal("/translate_a/single", s.last.URL.Path)
	s.Equal("en", s.last.URL.Query().Get("sl"))
	s.Equal("ru", s.last.URL.Query().Get("tl"))
	s.Equal(source, s.last.URL.Query().Get("q"))
}

func (s *probeSuite) TestByteAndRuneBoundsWithoutSend() {
	for _, tc := range []struct {
		provider string
		text     string
	}{
		{"google", strings.Repeat("界", 1667)},
		{"deepl", strings.Repeat("界", 1667)},
		{"yandex", strings.Repeat("界", 3334)},
		{"google", strings.Repeat("a", 5001)},
		{"deepl", strings.Repeat("a", 5001)},
		{"yandex", strings.Repeat("a", 10001)},
		{"yandex", strings.Repeat("a", 5001)},
	} {
		s.requests = 0
		p, err := New(tc.provider, s.transport())
		s.Require().NoError(err)
		_, err = p.Translate(context.Background(), "en", "ru", tc.text)
		s.Error(err)
		s.Zero(s.requests)
	}
}

func (s *probeSuite) TestMalformedAndOversizeResponses() {
	p, err := New("google", s.transport())
	s.Require().NoError(err)
	s.body = `[[["partial"]],null,"en"]`
	_, err = p.Translate(context.Background(), "en", "ru", "x")
	s.Error(err)
	s.body = `[[["valid","valid",null,null,1],["partial",null]],null,"en"]`
	_, err = p.Translate(context.Background(), "en", "ru", "x")
	s.Error(err)
	s.body = `[[["valid","valid",null,null,1]],null,null]`
	_, err = p.Translate(context.Background(), "en", "ru", "x")
	s.Error(err)
	s.body = strings.Repeat("x", responseLimit+1)
	_, err = p.Translate(context.Background(), "en", "ru", "x")
	s.Error(err)
}

func (s *probeSuite) TestExplicitDetectionMismatchRejected() {
	s.body = `[[["valid","valid",null,null,1]],null,"ru"]`
	p, err := New("google", s.transport())
	s.Require().NoError(err)
	_, err = p.Translate(context.Background(), "en", "ru", "x")
	s.Error(err)
}

func (s *probeSuite) TestRecipientBlockDoesNotSend() {
	called := false
	guard := &guardTransport{
		policy: endpointPolicy{"translate.googleapis.com", "/translate_a/single", 5000, 5000},
		next: roundTripFunc(func(*http.Request) (*http.Response, error) {
			called = true
			return nil, nil
		}),
	}
	req, err := http.NewRequestWithContext(s.T().Context(), http.MethodGet,
		"https://evil.example/translate_a/single", nil)
	s.Require().NoError(err)
	response, err := guard.RoundTrip(req)
	if response != nil {
		s.NoError(response.Body.Close())
	}
	s.Error(err)
	s.False(called)
}

func (s *probeSuite) TestMalformedYandexAndDeepLResponses() {
	cases := []struct{ provider, body string }{
		{"yandex", `{"code":200,"text":["one","two"]}`},
		{"yandex", `{"code":"200","text":["one"]}`},
		{"yandex", `{"code":200,"text":["one"],"lang":"en-de"}`},
		{"deepl", `{"result":{"texts":[{"text":"one"},{"text":"two"}]}}`},
	}
	for _, tc := range cases {
		s.body = tc.body
		p, err := New(tc.provider, s.transport())
		s.Require().NoError(err)
		_, err = p.Translate(context.Background(), "en", "ru", "x")
		s.Error(err)
	}
}

func (s *probeSuite) TestYandexAcceptsUnderRuneLimitWithMultibyteText() {
	s.body = `{"code":200,"text":["translated"],"lang":"en-ru"}`
	p, err := New("yandex", s.transport())
	s.Require().NoError(err)
	item, err := p.Translate(context.Background(), "en", "ru", strings.Repeat("界", 2000))
	s.Require().NoError(err)
	s.Equal("translated", item.Text)
	s.Equal(1, s.requests)
}

func (s *probeSuite) TestWrappedURLContextErrorIsRedacted() {
	upstream := &url.Error{
		Op: "Get", URL: "https://translate.googleapis.com/translate_a/single?q=secret",
		Err: context.DeadlineExceeded,
	}
	got := safeError(fmt.Errorf("request: %w", upstream))
	s.Equal(context.DeadlineExceeded, got)
	s.NotContains(got.Error(), "secret")
}

func (s *probeSuite) TestRedirectIsNotFollowed() {
	s.status = http.StatusFound
	s.body = "redirect payload"
	s.retry = ""
	p, err := New("google", s.transport())
	s.Require().NoError(err)
	_, err = p.Translate(context.Background(), "en", "ru", "x")
	var statusErr *StatusError
	s.Require().ErrorAs(err, &statusErr)
	s.Equal(http.StatusFound, statusErr.StatusCode)
	s.Equal("https://translate.googleapis.com/translate_a/single?redirect=1", s.response.Header.Get("Location"))
	s.Equal(1, s.requests)
}

func (s *probeSuite) TestStatusSafeAndSingleAttempt() {
	for _, status := range []int{403, 429} {
		s.requests = 0
		s.status = status
		s.retry = "60"
		s.body = "sensitive payload"
		p, err := New("google", s.transport())
		s.Require().NoError(err)
		_, err = p.Translate(context.Background(), "en", "ru", "x")
		var statusErr *StatusError
		s.Require().ErrorAs(err, &statusErr)
		s.Equal(status, statusErr.StatusCode)
		s.Equal("60", statusErr.RetryAfter)
		s.NotContains(err.Error(), "sensitive")
		s.Equal(1, s.requests)
	}
}

func (s *probeSuite) TestCancellation() {
	p, err := New("google", roundTripFunc(func(r *http.Request) (*http.Response, error) {
		<-r.Context().Done()
		return nil, r.Context().Err()
	}))
	s.Require().NoError(err)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = p.Translate(ctx, "en", "ru", "x")
	s.Error(err)
}
func TestProbeSuite(t *testing.T) { suite.Run(t, new(probeSuite)) }
func (s *probeSuite) TestMissingTransportRejected() {
	_, err := New("google", nil)
	s.Error(err)
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
