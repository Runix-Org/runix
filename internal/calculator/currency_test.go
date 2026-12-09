package calculator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"runix/internal/datadb"
	"runix/internal/preferences"
)

type currencyServiceSuite struct{ suite.Suite }

func TestCurrencyServiceSuite(t *testing.T) { suite.Run(t, new(currencyServiceSuite)) }

func (s *currencyServiceSuite) TestDefaultPolicyDoesNotStartAutomaticRefresh() {
	store := currencyPolicyFixture(s.T(), s.T().TempDir())
	service, err := NewCurrencyService(Shared(), store, store, CurrencyOptions{})
	s.Require().NoError(err)
	defer service.Close()
	s.Equal(CurrencyOff, service.State().Interval)
	s.False(service.State().Pending)
	values, err := store.Read()
	s.Require().NoError(err)
	s.NotContains(values, currencyPolicyKey)
}

func (s *currencyServiceSuite) TestUnknownPolicyFailsClosed() {
	store := currencyPolicyFixture(s.T(), s.T().TempDir())
	s.Require().NoError(store.Update(func(values map[string]json.RawMessage) error {
		values[currencyPolicyKey] = json.RawMessage(`"daily"`)
		values["unrelated"] = json.RawMessage(`true`)
		return nil
	}))
	service, err := NewCurrencyService(Shared(), store, store, CurrencyOptions{})
	s.Error(err)
	s.Require().NotNil(service)
	defer service.Close()
	s.Equal(CurrencyOff, service.State().Interval)
	values, readErr := store.Read()
	s.Require().NoError(readErr)
	s.Equal(json.RawMessage(`true`), values["unrelated"])
}

func (s *currencyServiceSuite) TestPerSourceInitialTimestampFreshness() {
	now := time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)
	service, err := NewCurrencyService(
		Shared(), currencyPolicyFixture(s.T(), s.T().TempDir()),
		currencyMetadataFixture(s.T(), s.T().TempDir()), CurrencyOptions{
			Now: func() time.Time { return now },
		})
	s.Require().NoError(err)
	defer service.Close()
	result := service.StateForSources([]CurrencySource{
		{Index: 1, Timestamp: now.Add(-24 * time.Hour).Unix()},
		{Index: 2, Timestamp: now.Add(-72 * time.Hour).Unix()},
		{Index: 3},
		{Index: 4, Timestamp: now.Add(time.Hour).Unix()},
	})
	s.Require().Len(result, 4)
	s.True(result[0].Fresh)
	s.False(result[1].Fresh)
	s.True(result[1].Stale)
	s.True(result[2].Unknown)
	s.False(result[2].Fresh)
	s.False(result[3].Fresh)
	boundary := service.StateForSources([]CurrencySource{
		{Index: 1, Timestamp: now.Add(-48 * time.Hour).Unix()},
		{Index: 2, Timestamp: now.Add(-48*time.Hour - time.Second).Unix()},
	})
	s.True(boundary[0].Fresh)
	s.True(boundary[1].Stale)
}

func (s *currencyServiceSuite) TestPersistedMetadataKeepsCheckAndQuoteDatesSeparate() {
	root := s.T().TempDir()
	policyStore := currencyPolicyFixture(s.T(), root)
	metadataStore := currencyMetadataFixture(s.T(), root)
	checked := time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC)
	quoted := time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)
	attempted := time.Date(2026, 11, 29, 1, 2, 0, 0, time.UTC)
	saved, err := json.Marshal(currencyMetadataRecord{
		Sources:     map[string]currencyMetadata{"1": {CheckedAt: checked, QuoteTime: quoted}},
		LastAttempt: attempted,
	})
	s.Require().NoError(err)
	s.Require().NoError(policyStore.Update(func(values map[string]json.RawMessage) error {
		values[currencyPolicyKey] = json.RawMessage("0")
		return nil
	}))
	s.Require().NoError(metadataStore.Update(func(values map[string]json.RawMessage) error {
		values[currencyMetadataKey] = saved
		values["other"] = json.RawMessage(`"kept"`)
		return nil
	}))
	now := time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)
	service, err := NewCurrencyService(Shared(), policyStore, metadataStore, CurrencyOptions{
		Now: func() time.Time { return now },
	})
	s.Require().NoError(err)
	defer service.Close()
	s.Equal(attempted, service.State().LastAttempt)
	freshness := service.StateForSources([]CurrencySource{{Index: 1}, {Index: 2}})
	s.Require().Len(freshness, 2)
	s.True(freshness[0].Fresh)
	s.Equal(checked, freshness[0].CheckedAt)
	s.Equal(quoted, freshness[0].QuoteTime)
	s.False(freshness[1].Fresh)
	values, readErr := metadataStore.Read()
	s.Require().NoError(readErr)
	s.Equal(json.RawMessage(`"kept"`), values["other"])
	policyValues, readErr := policyStore.Read()
	s.Require().NoError(readErr)
	s.NotContains(policyValues, currencyMetadataKey)
}

func (s *currencyServiceSuite) TestIntervalValuesAreClosedSet() {
	for _, interval := range []CurrencyInterval{
		CurrencyOff, Currency1Hour, Currency2Hours, Currency6Hours, Currency12Hours, Currency24Hours,
	} {
		s.True(interval.valid())
	}
	s.False(CurrencyInterval(time.Minute).valid())
}

type currencyTimer struct{ calls chan chan time.Time }

func newCurrencyTimer() *currencyTimer { return &currencyTimer{calls: make(chan chan time.Time, 8)} }

func (t *currencyTimer) after(time.Duration) <-chan time.Time {
	ch := make(chan time.Time, 1)
	t.calls <- ch
	return ch
}

func (s *currencyServiceSuite) fixture(
	tick func(time.Duration) <-chan time.Time, sources []RateSource, now *time.Time,
	handler http.HandlerFunc, commit func(context.Context, []RateDownload) ([]RateCommit, error),
) (*CurrencyService, *httptest.Server, *atomic.Int32) {
	requests := &atomic.Int32{}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		handler(w, r)
	}))
	for i := range sources {
		sources[i].URL = server.URL + "/" + fmt.Sprint(sources[i].Index)
	}
	service, err := NewCurrencyService(
		&Runtime{}, currencyPolicyFixture(s.T(), s.T().TempDir()),
		currencyMetadataFixture(s.T(), s.T().TempDir()), CurrencyOptions{
			Client: server.Client(), Now: func() time.Time { return *now }, After: tick,
			sources: func() ([]RateSource, error) { return append([]RateSource(nil), sources...), nil },
			commit:  commit,
		})
	s.Require().NoError(err)
	return service, server, requests
}

func (s *currencyServiceSuite) TestOffManualRefreshAndUnchangedQuoteRefreshCheck() {
	now := time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)
	quote := now.Add(-48 * time.Hour)
	service, server, requests := s.fixture(nil, []RateSource{{Index: 1}}, &now,
		func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("rates")) },
		func(_ context.Context, downloads []RateDownload) ([]RateCommit, error) {
			return []RateCommit{{Index: downloads[0].Source.Index, QuoteTime: quote}}, nil
		})
	defer server.Close()
	defer service.Close()
	s.Equal(CurrencyOff, service.State().Interval)
	s.Equal(int32(0), requests.Load(), "Off must not start automatic requests")
	s.Require().NoError(service.Refresh(context.Background()))
	first := service.StateForSources([]CurrencySource{{Index: 1}})[0]
	s.Equal(quote, first.QuoteTime)
	s.Equal(now, first.CheckedAt)
	now = now.Add(time.Hour)
	s.Require().NoError(service.Refresh(context.Background()))
	second := service.StateForSources([]CurrencySource{{Index: 1}})[0]
	s.Equal(quote, second.QuoteTime)
	s.Equal(now, second.CheckedAt)
	s.Equal(int32(2), requests.Load())
}

func (s *currencyServiceSuite) TestRestartRefreshesDespiteFailedAttemptCooldown() {
	now := time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)
	timer := newCurrencyTimer()
	service, server, requests := s.fixture(timer.after, []RateSource{{Index: 1}}, &now,
		func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "offline", http.StatusServiceUnavailable) },
		func(context.Context, []RateDownload) ([]RateCommit, error) { return nil, nil })
	defer server.Close()
	s.Require().NoError(service.SetInterval(Currency1Hour))
	select {
	case <-timer.calls:
	case <-time.After(time.Second):
		s.FailNow("scheduler did not reach its timer")
	}
	s.Equal(int32(1), requests.Load())
	service.Close()

	restarted, err := NewCurrencyService(&Runtime{}, service.policyStore, service.metadataStore, CurrencyOptions{
		Now: func() time.Time { return now }, After: timer.after, Client: server.Client(),
		sources: func() ([]RateSource, error) { return []RateSource{{Index: 1, URL: server.URL + "/1"}}, nil },
		commit:  func(context.Context, []RateDownload) ([]RateCommit, error) { return nil, nil },
	})
	s.Require().NoError(err)
	defer restarted.Close()
	var retry chan time.Time
	select {
	case retry = <-timer.calls:
	case <-time.After(time.Second):
		s.FailNow("restart scheduler did not reach its timer")
	}
	s.Equal(int32(2), requests.Load(), "every enabled process startup must attempt a refresh")
	now = now.Add(time.Hour)
	retry <- now
	select {
	case <-timer.calls:
	case <-time.After(time.Second):
		s.FailNow("due timer did not schedule the next cadence")
	}
	s.Equal(int32(3), requests.Load(), "a failed attempt retries at the next configured interval")
}

func (s *currencyServiceSuite) TestEnabledStartupRefreshesRecentNativeData() {
	now := time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)
	timer := newCurrencyTimer()
	sources := []RateSource{{Index: 1, Timestamp: now.Add(-30 * time.Minute).Unix()}}
	service, server, requests := s.fixture(timer.after, sources, &now,
		func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("rates")) },
		func(_ context.Context, downloads []RateDownload) ([]RateCommit, error) {
			return []RateCommit{{Index: downloads[0].Source.Index, QuoteTime: now.Add(-time.Minute)}}, nil
		})
	defer server.Close()
	s.Require().NoError(service.policyStore.Update(func(values map[string]json.RawMessage) error {
		values[currencyPolicyKey] = json.RawMessage(fmt.Sprint(int64(Currency1Hour)))
		return nil
	}))
	started, err := NewCurrencyService(&Runtime{}, service.policyStore, service.metadataStore, CurrencyOptions{
		Client: server.Client(), Now: func() time.Time { return now }, After: timer.after,
		sources: service.sources, commit: service.commit,
	})
	s.Require().NoError(err)
	defer started.Close()
	var tick chan time.Time
	select {
	case tick = <-timer.calls:
	case <-time.After(time.Second):
		s.FailNow("enabled scheduler did not start")
	}
	s.Equal(int32(1), requests.Load(), "recent native data must not suppress process startup traffic")
	now = now.Add(time.Hour)
	tick <- now
	select {
	case <-timer.calls:
	case <-time.After(time.Second):
		s.FailNow("scheduler did not finish due refresh")
	}
	s.Equal(int32(2), requests.Load())
	service.Close()
}

func (s *currencyServiceSuite) TestManualRefreshDelaysNextAutomaticAttempt() {
	now := time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)
	timer := newCurrencyTimer()
	service, server, requests := s.fixture(timer.after, []RateSource{{Index: 1, Timestamp: now.Unix()}}, &now,
		func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("rates")) },
		func(context.Context, []RateDownload) ([]RateCommit, error) {
			return []RateCommit{{Index: 1, QuoteTime: now}}, nil
		})
	defer server.Close()
	defer service.Close()
	s.Require().NoError(service.SetInterval(Currency1Hour))
	var tick chan time.Time
	select {
	case tick = <-timer.calls:
	case <-time.After(time.Second):
		s.FailNow("Scheduler did not reach its timer")
	}
	s.Require().NoError(service.Refresh(context.Background()))
	now = now.Add(time.Minute)
	tick <- now
	select {
	case tick = <-timer.calls:
	case <-time.After(time.Second):
		s.FailNow("Scheduler did not finish its due check")
	}
	s.Equal(int32(1), requests.Load(), "A recent manual attempt must suppress an early automatic tick")
	now = now.Add(time.Hour)
	tick <- now
	select {
	case <-timer.calls:
	case <-time.After(time.Second):
		s.FailNow("Scheduler did not finish its due refresh")
	}
	s.Equal(int32(2), requests.Load())
}

func (s *currencyServiceSuite) TestPartialFailureIsSourceSpecific() {
	now := time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)
	service, server, _ := s.fixture(nil, []RateSource{{Index: 1}, {Index: 2}}, &now,
		func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/2" {
				http.Error(w, "offline", http.StatusServiceUnavailable)
				return
			}
			_, _ = w.Write([]byte("valid"))
		},
		func(_ context.Context, downloads []RateDownload) ([]RateCommit, error) {
			if len(downloads) != 1 {
				return nil, errors.New("expected one source")
			}
			return []RateCommit{{Index: 1, QuoteTime: now.Add(-time.Hour)}}, nil
		})
	defer server.Close()
	defer service.Close()
	s.Error(service.Refresh(context.Background()))
	state := service.StateForSources([]CurrencySource{{Index: 1}, {Index: 2}})
	s.Require().Len(state, 2)
	s.Empty(state[0].Error)
	s.NotEmpty(state[1].Error)
	s.True(state[0].Fresh)
}

func (s *currencyServiceSuite) TestCloseCancelsAndJoinsManualDownload() {
	now := time.Now().UTC()
	started := make(chan struct{})
	var notifications atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
	}))
	service, err := NewCurrencyService(
		&Runtime{}, currencyPolicyFixture(s.T(), s.T().TempDir()),
		currencyMetadataFixture(s.T(), s.T().TempDir()), CurrencyOptions{
			Client: server.Client(), Now: func() time.Time { return now },
			sources: func() ([]RateSource, error) { return []RateSource{{Index: 1, URL: server.URL}}, nil },
			commit:  func(context.Context, []RateDownload) ([]RateCommit, error) { return nil, nil },
			OnError: func(error) { notifications.Add(1) },
		})
	s.Require().NoError(err)
	finished := make(chan error, 1)
	go func() { finished <- service.Refresh(context.Background()) }()
	select {
	case <-started:
	case <-time.After(time.Second):
		s.FailNow("download did not start")
	}
	service.Close()
	select {
	case refreshErr := <-finished:
		s.Error(refreshErr)
	case <-time.After(time.Second):
		s.FailNow("Close returned before refresh joined")
	}
	server.Close()
	s.Zero(notifications.Load(), "shutdown cancellation must not notify an update failure")
}

func (s *currencyServiceSuite) TestPolicySaveFailureKeepsPreviousPolicy() {
	root := s.T().TempDir()
	owner, err := datadb.Open(context.Background(), datadb.Environment{DataHome: filepath.Join(root, "DATA")})
	s.Require().NoError(err)
	s.T().Cleanup(func() { _ = owner.Close(context.Background()) })
	store := preferences.NewDatabase(owner)
	s.Require().NoError(store.Update(func(values map[string]json.RawMessage) error {
		values["other"] = json.RawMessage(`true`)
		return nil
	}))
	service, err := NewCurrencyService(&Runtime{}, store, store, CurrencyOptions{})
	s.Require().NoError(err)
	defer service.Close()
	s.Require().NoError(owner.Close(context.Background()))
	s.Error(service.SetInterval(Currency1Hour))
	s.Equal(CurrencyOff, service.State().Interval)
}

func (s *currencyServiceSuite) TestOnChangeRunsOutsideLockForPolicyAndFailureTransitions() {
	var service *CurrencyService
	var changes atomic.Int32
	options := CurrencyOptions{
		OnChange: func() {
			changes.Add(1)
			if service != nil {
				_ = service.State()
			}
		},
		sources: func() ([]RateSource, error) { return nil, errors.New("fixture source failure") },
	}
	var err error
	service, err = NewCurrencyService(
		&Runtime{}, currencyPolicyFixture(s.T(), s.T().TempDir()),
		currencyMetadataFixture(s.T(), s.T().TempDir()), options)
	s.Require().NoError(err)
	defer service.Close()
	before := changes.Load()
	s.Require().NoError(service.SetInterval(Currency1Hour))
	s.Greater(changes.Load(), before)
	before = changes.Load()
	s.Error(service.Refresh(context.Background()))
	s.Greater(changes.Load(), before)
	s.Contains(service.State().LastError, "fixture source failure")
}

func (s *currencyServiceSuite) TestEveryFailedAttemptReportsWithoutGUIStateDelivery() {
	var service *CurrencyService
	var failures []string
	options := CurrencyOptions{
		sources: func() ([]RateSource, error) { return nil, errors.New("fixture source failure") },
		OnError: func(err error) {
			failures = append(failures, err.Error())
			_ = service.State()
		},
	}
	var err error
	service, err = NewCurrencyService(
		&Runtime{}, currencyPolicyFixture(s.T(), s.T().TempDir()),
		currencyMetadataFixture(s.T(), s.T().TempDir()), options)
	s.Require().NoError(err)
	defer service.Close()
	s.Error(service.refresh(context.Background(), false))
	s.Error(service.refresh(context.Background(), false))
	s.Equal([]string{"fixture source failure", "fixture source failure"}, failures)
}
