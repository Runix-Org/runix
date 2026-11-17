package calculator

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"time"

	"runix/internal/preferences"
)

type currencyFixtureTransport struct {
	base http.RoundTripper
	url  *url.URL
}

func (t currencyFixtureTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	local := request.Clone(request.Context())
	local.URL.Scheme = t.url.Scheme
	local.URL.Host = t.url.Host
	local.Host = t.url.Host
	return t.base.RoundTrip(local)
}

func (s *runtimeSuite) TestCurrencyDownloadDoesNotBlockNativeMath() {
	started := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	defer once.Do(func() { close(release) })
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "eurofxref-daily.xml") {
			http.Error(w, "fixture source unavailable", http.StatusServiceUnavailable)
			return
		}
		close(started)
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		_, _ = w.Write([]byte(`<gesmes:Envelope xmlns:gesmes="http://www.gesmes.org/xml/2002-08-01" ` +
			`xmlns="http://www.ecb.int/vocabulary/2002-08-01/eurofxref"><Cube><Cube time="2026-11-27">` +
			`<Cube currency="USD" rate="2"/></Cube></Cube></gesmes:Envelope>`))
	}))
	defer server.Close()
	localURL, err := url.Parse(server.URL)
	s.Require().NoError(err)
	client := server.Client()
	client.Transport = currencyFixtureTransport{base: client.Transport, url: localURL}
	committed := make(chan uint64, 1)
	service, err := NewCurrencyService(Shared(), preferences.New(s.T().TempDir()), CurrencyOptions{
		Client:   client,
		Now:      func() time.Time { return time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC) },
		OnCommit: func(revision uint64) { committed <- revision },
	})
	s.Require().NoError(err)
	defer service.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	finished := make(chan error, 1)
	go func() { finished <- service.Refresh(ctx) }()
	select {
	case <-started:
	case <-ctx.Done():
		s.FailNow("Currency download did not start")
	}
	s.ErrorContains(service.Refresh(ctx), "already running")
	math := make(chan Result, 1)
	go func() { math <- Shared().Evaluate(ctx, "1+2*3") }()
	select {
	case result := <-math:
		s.Equal(Success, result.Outcome)
		s.Equal("7", result.Answer)
	case <-ctx.Done():
		s.FailNow("Network waiting blocked ordinary math")
	}
	once.Do(func() { close(release) })
	select {
	case refreshErr := <-finished:
		s.Error(refreshErr, "Other sources fail without discarding the valid ECB update")
	case <-ctx.Done():
		s.FailNow("Currency refresh did not finish")
	}
	select {
	case revision := <-committed:
		s.Equal(uint64(1), revision)
	case <-ctx.Done():
		s.FailNow("Partial native commit did not publish its data revision")
	}
	answer := Shared().EvaluateQuery(ctx, "5 USD to EUR")
	s.Equal(IntentEligible, answer.Reason, "%+v", answer)
	s.Equal("EUR 2.50", answer.CopyAnswer)
	s.Require().NotEmpty(answer.CurrencySources)
	s.Equal(1, answer.CurrencySources[0].Index)
}
