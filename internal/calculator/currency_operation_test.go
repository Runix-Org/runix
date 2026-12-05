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
) (*CurrencyService, *httptest.Server) {
	server := httptest.NewTLSServer(handler)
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
	return service, server
}

func (s *currencyServiceSuite) TestManualOperationStagesAndDuplicateRejection() {
	started, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	serverHandler := func(w http.ResponseWriter, _ *http.Request) {
		once.Do(func() { close(started) })
		<-release
		_, _ = w.Write([]byte("rates"))
	}
	events := make(chan CurrencyOperation, 8)
	var service *CurrencyService
	service, server := s.operationFixture(
		serverHandler,
		func(_ context.Context, downloads []RateDownload) ([]RateCommit, error) {
			return []RateCommit{{Index: downloads[0].Source.Index, QuoteTime: time.Now()}}, nil
		},
		CurrencyOptions{OnOperation: func(event CurrencyOperation) { events <- event }},
	)
	defer server.Close()
	defer service.Close()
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
	close(release)
	s.NoError(<-finished)
	applying, done := <-events, <-events
	s.Equal([]string{"applying", "finished"}, []string{applying.Stage, done.Stage})
	s.Equal(preparing.ID, downloading.ID)
	s.Equal(preparing.ID, applying.ID)
	s.Equal(preparing.ID, done.ID)
	s.True(done.Committed)
	s.False(service.State().Pending)
}

func (s *currencyServiceSuite) TestCancelOperationAcknowledgementAndStaleIDs() {
	started := make(chan struct{})
	server := httptest.NewTLSServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
	}))
	events := make(chan CurrencyOperation, 8)
	service, err := NewCurrencyService(
		&Runtime{}, currencyPolicyFixture(s.T(), s.T().TempDir()),
		currencyMetadataFixture(s.T(), s.T().TempDir()), CurrencyOptions{
			Client: server.Client(), OnOperation: func(event CurrencyOperation) { events <- event },
			sources: func() ([]RateSource, error) { return []RateSource{{Index: 1, URL: server.URL}}, nil },
		})
	s.Require().NoError(err)
	defer server.Close()
	defer service.Close()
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
	s.True(service.CancelOperation(preparing.ID))
	s.False(service.CancelOperation(preparing.ID))
	s.False(service.CancelOperation(0))
	done := <-events
	s.Equal("finished", done.Stage)
	s.Equal(preparing.ID, done.ID)
	s.True(done.Cancelled)
	s.False(done.Shutdown)
	s.Error(<-finished)
	s.False(service.CancelOperation(preparing.ID), "completed IDs are stale")
}

func (s *currencyServiceSuite) TestCloseReportsShutdownWithoutUserCancellation() {
	started := make(chan struct{})
	server := httptest.NewTLSServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
	}))
	events := make(chan CurrencyOperation, 8)
	service, err := NewCurrencyService(
		&Runtime{}, currencyPolicyFixture(s.T(), s.T().TempDir()),
		currencyMetadataFixture(s.T(), s.T().TempDir()), CurrencyOptions{
			Client: server.Client(), OnOperation: func(event CurrencyOperation) { events <- event },
			sources: func() ([]RateSource, error) { return []RateSource{{Index: 1, URL: server.URL}}, nil },
		})
	s.Require().NoError(err)
	defer server.Close()
	finished := make(chan error, 1)
	go func() { finished <- service.Refresh(context.Background()) }()
	preparing := <-events
	<-events // downloading
	select {
	case <-started:
	case <-time.After(time.Second):
		s.FailNow("manual download did not start")
	}
	service.Close()
	done := <-events
	s.Equal(preparing.ID, done.ID)
	s.Equal("finished", done.Stage)
	s.True(done.Shutdown)
	s.False(done.Cancelled)
	s.Error(<-finished)
}

func (s *currencyServiceSuite) TestApplyingCannotBeCancelledAndPartialCommitIsReported() {
	release := make(chan struct{})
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
	service, server := s.operationFixture(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("rates"))
	}, func(_ context.Context, downloads []RateDownload) ([]RateCommit, error) {
		close(entered)
		<-release
		return []RateCommit{{Index: 1, QuoteTime: time.Now()}}, nil
	}, options)
	defer server.Close()
	defer service.Close()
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
	close(release)
	err := <-finished
	s.Error(err, "the second source was rejected by the native cache")
	done := <-events
	s.Equal(preparing.ID, done.ID)
	s.True(done.Committed)
	s.Error(done.Err)
}

func (s *currencyServiceSuite) TestAllNativeRejectedReturnsErrorAndSetIntervalKeepsManualWork() {
	started, release := make(chan struct{}), make(chan struct{})
	events := make(chan CurrencyOperation, 8)
	service, server := s.operationFixture(func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		<-release
		_, _ = w.Write([]byte("rates"))
	}, func(context.Context, []RateDownload) ([]RateCommit, error) { return nil, nil }, CurrencyOptions{
		OnOperation: func(event CurrencyOperation) { events <- event },
	})
	defer server.Close()
	defer service.Close()
	finished := make(chan error, 1)
	go func() { finished <- service.Refresh(context.Background()) }()
	prep := <-events
	<-events // downloading
	<-started
	s.Require().NoError(service.SetInterval(Currency1Hour))
	close(release)
	s.Error(<-finished, "a native rejection without an error must not appear successful")
	<-events // applying
	done := <-events
	s.Equal(prep.ID, done.ID)
	s.False(done.Committed)
}

func (s *currencyServiceSuite) TestOnErrorReportsAutomaticFailuresOnly() {
	var failures []error
	service, server := s.operationFixture(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "offline", http.StatusServiceUnavailable)
	}, nil, CurrencyOptions{
		OnError: func(err error) { failures = append(failures, err) },
		sources: func() ([]RateSource, error) { return nil, errors.New("automatic source failure") },
	})
	defer server.Close()
	defer service.Close()
	s.Error(service.Refresh(context.Background()))
	s.Empty(failures, "manual failures use operation completion, not OnError")
	s.Error(service.refresh(context.Background(), false))
	s.Require().Len(failures, 1)
	s.EqualError(failures[0], "automatic source failure")
}
