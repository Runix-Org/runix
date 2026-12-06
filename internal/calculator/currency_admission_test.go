package calculator

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"time"
)

func (s *currencyServiceSuite) TestAutomaticRefreshWaitsForCredentialsBeforeTransferBudget() {
	policy := currencyPolicyFixture(s.T(), s.T().TempDir())
	s.Require().NoError(policy.Update(func(values map[string]json.RawMessage) error {
		values[currencyPolicyKey] = json.RawMessage("3600000000000")
		return nil
	}))
	metadata := currencyMetadataFixture(s.T(), s.T().TempDir())
	entered := make(chan bool, 1)
	release := make(chan struct{})
	committed := make(chan struct{}, 1)
	var requests atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte("rates"))
	}))
	defer server.Close()
	service, err := NewCurrencyService(&Runtime{}, policy, metadata, CurrencyOptions{
		Client: server.Client(),
		BeforeRefresh: func(ctx context.Context) error {
			_, hasDeadline := ctx.Deadline()
			entered <- hasDeadline
			select {
			case <-release:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		},
		sources: func() ([]RateSource, error) { return []RateSource{{Index: 1, URL: server.URL}}, nil },
		commit: func(_ context.Context, downloads []RateDownload) ([]RateCommit, error) {
			return []RateCommit{{Index: downloads[0].Source.Index, QuoteTime: time.Now().UTC()}}, nil
		},
		OnCommit: func(uint64) { committed <- struct{}{} },
	})
	s.Require().NoError(err)
	defer service.Close()
	select {
	case hasDeadline := <-entered:
		s.False(hasDeadline, "waiting for foreground access must not consume the transfer timeout")
	case <-time.After(time.Second):
		s.FailNow("automatic update did not reach credential admission")
	}
	s.Zero(requests.Load())
	values, readErr := metadata.Read()
	s.Require().NoError(readErr)
	s.NotContains(values, currencyMetadataKey, "a deferred update is not a network attempt")
	close(release)
	select {
	case <-committed:
		s.Equal(int32(1), requests.Load())
	case <-time.After(time.Second):
		s.FailNow("credential access did not resume the deferred update")
	}
}

func (s *currencyServiceSuite) TestCloseCancelsCredentialWaitWithoutNetworkAttempt() {
	metadata := currencyMetadataFixture(s.T(), s.T().TempDir())
	entered := make(chan struct{})
	var sources atomic.Int32
	service, err := NewCurrencyService(&Runtime{}, currencyPolicyFixture(s.T(), s.T().TempDir()), metadata,
		CurrencyOptions{
			BeforeRefresh: func(ctx context.Context) error {
				close(entered)
				<-ctx.Done()
				return ctx.Err()
			},
			sources: func() ([]RateSource, error) {
				sources.Add(1)
				return nil, nil
			},
		})
	s.Require().NoError(err)
	defer service.Close()
	finished := make(chan error, 1)
	go func() { finished <- service.Refresh(context.Background()) }()
	select {
	case <-entered:
	case <-time.After(time.Second):
		s.FailNow("update did not wait for credential access")
	}
	service.Close()
	select {
	case refreshErr := <-finished:
		s.ErrorIs(refreshErr, context.Canceled)
	case <-time.After(time.Second):
		s.FailNow("shutdown did not join the deferred update")
	}
	s.Zero(sources.Load())
	values, readErr := metadata.Read()
	s.Require().NoError(readErr)
	s.NotContains(values, currencyMetadataKey)
}
