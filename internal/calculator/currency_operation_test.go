package calculator

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"time"
)

func (s *currencyServiceSuite) operationFixture(
	handler http.HandlerFunc,
	commit func(context.Context, []RateDownload) ([]RateCommit, error),
	options CurrencyOptions,
) *CurrencyService {
	s.T().Helper()
	server := httptest.NewTLSServer(handler)
	s.T().Cleanup(server.Close)
	options.Client = server.Client()
	if options.Now == nil {
		options.Now = time.Now
	}
	providedSources := options.sources
	options.sources = func() ([]RateSource, error) {
		var sources []RateSource
		var err error
		if providedSources == nil {
			sources = []RateSource{{Index: 1}}
		} else {
			sources, err = providedSources()
			if err != nil {
				return nil, err
			}
		}
		for index := range sources {
			sources[index].URL = server.URL + "/" + fmt.Sprint(sources[index].Index)
		}
		return sources, nil
	}
	if commit != nil {
		options.commit = commit
	}
	service, err := NewCurrencyService(
		&Runtime{}, currencyPolicyFixture(s.T(), s.T().TempDir()),
		currencyMetadataFixture(s.T(), s.T().TempDir()), options)
	s.Require().NoError(err)
	s.T().Cleanup(service.Close)
	return service
}

func (s *currencyServiceSuite) TestManualOperationStagesAndDuplicateRejection() {
	started, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	markStarted := sync.OnceFunc(func() { close(started) })
	serverHandler := func(w http.ResponseWriter, _ *http.Request) {
		markStarted()
		<-release
		_, _ = w.Write([]byte("rates"))
	}
	events := make(chan CurrencyOperation, 8)
	service := s.operationFixture(
		serverHandler,
		func(_ context.Context, downloads []RateDownload) ([]RateCommit, error) {
			return []RateCommit{{Index: downloads[0].Source.Index, QuoteTime: time.Now()}}, nil
		},
		CurrencyOptions{OnOperation: func(event CurrencyOperation) { events <- event }},
	)
	finished := make(chan error, 1)
	go func() { finished <- service.Refresh(context.Background()) }()
	preparing := <-events
	s.Equal("preparing", preparing.Stage)
	select {
	case <-started:
	case <-time.After(time.Second):
		s.FailNow("manual download did not start")
	}
	downloading := <-events
	s.Equal("downloading", downloading.Stage)
	s.Error(service.Refresh(context.Background()), "concurrent manual refresh must be rejected")
	select {
	case event := <-events:
		s.Failf("duplicate refresh emitted an event", "%+v", event)
	default:
	}
	unblock()
	s.NoError(<-finished)
	applying, done := <-events, <-events
	s.Equal([]string{"applying", "finished"}, []string{applying.Stage, done.Stage})
	s.Equal(preparing.ID, downloading.ID)
	s.Equal(preparing.ID, applying.ID)
	s.Equal(preparing.ID, done.ID)
	s.True(done.Committed)
	s.False(service.State().Pending)
}

func (s *currencyServiceSuite) blockedRefresh() (*CurrencyService, uint64, <-chan CurrencyOperation, <-chan error) {
	s.T().Helper()
	started := make(chan struct{})
	events := make(chan CurrencyOperation, 8)
	service := s.operationFixture(func(_ http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
	}, nil, CurrencyOptions{OnOperation: func(event CurrencyOperation) { events <- event }})
	finished := make(chan error, 1)
	go func() { finished <- service.Refresh(context.Background()) }()
	preparing := <-events
	s.Equal("preparing", preparing.Stage)
	select {
	case <-started:
	case <-time.After(time.Second):
		s.FailNow("manual download did not start")
	}
	s.Equal("downloading", (<-events).Stage)
	return service, preparing.ID, events, finished
}

func (s *currencyServiceSuite) TestCancelOperationAcknowledgementAndStaleIDs() {
	service, id, events, finished := s.blockedRefresh()
	s.True(service.CancelOperation(id))
	s.False(service.CancelOperation(id))
	s.False(service.CancelOperation(0))
	done := <-events
	s.Equal("finished", done.Stage)
	s.Equal(id, done.ID)
	s.True(done.Cancelled)
	s.False(done.Shutdown)
	s.Error(<-finished)
	s.False(service.CancelOperation(id), "completed IDs are stale")
}

func (s *currencyServiceSuite) TestCloseReportsShutdownWithoutUserCancellation() {
	service, id, events, finished := s.blockedRefresh()
	service.Close()
	done := <-events
	s.Equal(id, done.ID)
	s.Equal("finished", done.Stage)
	s.True(done.Shutdown)
	s.False(done.Cancelled)
	s.Error(<-finished)
}

func (s *currencyServiceSuite) TestApplyingCannotBeCancelledAndPartialCommitIsReported() {
	release := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	entered := make(chan struct{})
	var rejected bool
	events := make(chan CurrencyOperation, 8)
	var service *CurrencyService
	options := CurrencyOptions{
		OnOperation: func(event CurrencyOperation) {
			if event.Stage == "applying" {
				rejected = !service.CancelOperation(event.ID)
			}
			events <- event
		},
		sources: func() ([]RateSource, error) {
			return []RateSource{{Index: 1, URL: "https://rates.test/1"}, {Index: 2, URL: "https://rates.test/2"}}, nil
		},
	}
	service = s.operationFixture(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("rates"))
	}, func(_ context.Context, downloads []RateDownload) ([]RateCommit, error) {
		close(entered)
		<-release
		return []RateCommit{{Index: 1, QuoteTime: time.Now()}}, nil
	}, options)
	finished := make(chan error, 1)
	go func() { finished <- service.Refresh(context.Background()) }()
	preparing := <-events
	<-events // downloading
	applying := <-events
	s.Equal("applying", applying.Stage)
	select {
	case <-entered:
	case <-time.After(time.Second):
		s.FailNow("native commit did not start")
	}
	s.True(rejected)
	unblock()
	err := <-finished
	s.Error(err, "the second source was rejected by the native cache")
	done := <-events
	s.Equal(preparing.ID, done.ID)
	s.True(done.Committed)
	s.Error(done.Err)
}

func (s *currencyServiceSuite) TestAllNativeRejectedReturnsErrorAndSetIntervalKeepsManualWork() {
	started, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	events := make(chan CurrencyOperation, 8)
	service := s.operationFixture(func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		<-release
		_, _ = w.Write([]byte("rates"))
	}, func(context.Context, []RateDownload) ([]RateCommit, error) { return nil, nil }, CurrencyOptions{
		OnOperation: func(event CurrencyOperation) { events <- event },
	})
	finished := make(chan error, 1)
	go func() { finished <- service.Refresh(context.Background()) }()
	prep := <-events
	<-events // downloading
	<-started
	s.Require().NoError(service.SetInterval(Currency1Hour))
	unblock()
	s.Error(<-finished, "a native rejection without an error must not appear successful")
	<-events // applying
	done := <-events
	s.Equal(prep.ID, done.ID)
	s.False(done.Committed)
}

func (s *currencyServiceSuite) TestOnErrorReportsAutomaticFailuresOnly() {
	var failures []error
	service := s.operationFixture(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "offline", http.StatusServiceUnavailable)
	}, nil, CurrencyOptions{
		OnError: func(err error) { failures = append(failures, err) },
		sources: func() ([]RateSource, error) { return nil, errors.New("automatic source failure") },
	})
	s.Error(service.Refresh(context.Background()))
	s.Empty(failures, "manual failures use operation completion, not OnError")
	s.Error(service.refresh(context.Background(), false))
	s.Require().Len(failures, 1)
	s.EqualError(failures[0], "automatic source failure")
}
