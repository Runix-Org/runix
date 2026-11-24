package calculator

import (
	"context"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
)

type controlledQuery struct {
	input  string
	ctx    context.Context
	result chan QueryResult
}

type controllerSuite struct {
	suite.Suite
	controller *Controller
	calls      chan controlledQuery
	queue      chan func()
	updates    []Snapshot
}

func TestControllerSuite(t *testing.T) { suite.Run(t, new(controllerSuite)) }

func (s *controllerSuite) SetupTest() {
	s.calls = make(chan controlledQuery, 1)
	s.queue = make(chan func(), 4)
	s.updates = nil
	stop := make(chan struct{})
	s.controller = NewController(func(ctx context.Context, input string) QueryResult {
		call := controlledQuery{input: input, ctx: ctx, result: make(chan QueryResult, 1)}
		s.calls <- call
		select {
		case result := <-call.result:
			return result // Intentionally ignores cancellation to exercise late success.
		case <-stop:
			return QueryResult{Reason: IntentReason(Cancelled)}
		}
	}, func(callback func()) { s.queue <- callback }, func(snapshot Snapshot) {
		s.updates = append(s.updates, snapshot)
	})
	s.T().Cleanup(func() { close(stop); s.controller.Close() })
}

func (s *controllerSuite) call() controlledQuery {
	s.T().Helper()
	select {
	case call := <-s.calls:
		return call
	case <-time.After(3 * time.Second):
		s.FailNow("Evaluation did not start")
		return controlledQuery{}
	}
}

func (s *controllerSuite) callback() func() {
	s.T().Helper()
	select {
	case callback := <-s.queue:
		return callback
	case <-time.After(3 * time.Second):
		s.FailNow("Owner delivery was not posted")
		return nil
	}
}

func eligible(input, answer string) QueryResult {
	return QueryResult{
		Result: Result{Input: input, PreparedInput: input, Answer: answer, CopyAnswer: answer, Outcome: Success},
		Reason: IntentEligible,
	}
}

func (s *controllerSuite) TestSupersessionBoundsAndSelectionIntent() {
	c := s.controller
	c.Submit(1, "old")
	old := s.call()
	for revision := uint64(2); revision <= 100; revision++ {
		c.Submit(revision, "latest")
	}
	s.Equal(ControllerStats{Active: 1, Pending: 1}, c.Stats())
	s.Equal(QueryLoading, c.State().Status)
	s.Empty(c.State().CopyAnswer)
	select {
	case <-old.ctx.Done():
	default:
		s.FailNow("Superseded native context was not cancelled")
	}
	old.result <- eligible("old", "obsolete")
	latest := s.call()
	s.Equal("latest", latest.input)
	s.NoError(latest.ctx.Err(), "old cancellation must not cancel the next request")
	c.SelectionMoved(100)
	latest.result <- eligible("latest", "42")
	s.callback()()
	state := c.State()
	s.Equal(uint64(100), state.InputRevision)
	s.Equal(uint64(100), state.CalculationRevision)
	s.Equal("42", state.CopyAnswer)
	s.False(state.InitialSelection)
	s.Len(s.updates, 101, "only synchronous invalidations and the latest completion are published")
	s.Equal(ControllerStats{}, c.Stats())
}

func (s *controllerSuite) TestQueuedResultInvalidationAndOwnedSnapshots() {
	c := s.controller
	c.Submit(1, "1+1")
	first := s.call()
	first.result <- eligible(first.input, "2")
	queued := s.callback()
	s.Equal(1, c.Stats().Delivery)
	c.Submit(2, "2+2")
	second := s.call()
	queued()
	s.Len(s.updates, 2)
	s.Empty(c.State().CopyAnswer)
	result := eligible(second.input, "4")
	result.Diagnostics = []Diagnostic{{Message: "owned"}}
	result.CurrencySources = []CurrencySource{{Index: 1, Timestamp: 123}}
	second.result <- result
	s.callback()()
	state := c.State()
	s.True(state.InitialSelection)
	s.Equal(QueryReady, state.Status)
	state.Diagnostics[0].Message = "changed"
	state.CurrencySources[0].Timestamp = 0
	s.updates[len(s.updates)-1].Diagnostics[0].Message = "consumer changed"
	s.Equal("owned", c.State().Diagnostics[0].Message)
	s.Equal(int64(123), c.State().CurrencySources[0].Timestamp)
	c.Submit(2, "2+2") // Catalog/usage-only resubmission is inert.
	s.Equal(ControllerStats{}, c.Stats())
	s.Equal(state.CalculationRevision, c.State().CalculationRevision)
	c.RefreshCurrency(1) // Ordinary math is not scheduled again.
	s.Equal(ControllerStats{}, c.Stats())
}

func (s *controllerSuite) TestCoalescedDeliveryPublishesLatestAnswer() {
	c := s.controller
	c.Submit(1, "1+1")
	first := s.call()
	first.result <- eligible(first.input, "2")
	queued := s.callback() // Hold the sole GUI closure across another completion.
	c.Submit(2, "2+2")
	second := s.call()
	second.result <- eligible(second.input, "4")
	// Wait for observable worker quiescence, not an assumed scheduling delay.
	deadline := time.Now().Add(3 * time.Second)
	for c.Stats().Active != 0 {
		s.Require().True(time.Now().Before(deadline), "evaluation did not finish")
		runtime.Gosched()
	}
	s.Equal(ControllerStats{Delivery: 1}, c.Stats())
	select {
	case <-s.queue:
		s.FailNow("a second GUI closure was queued")
	default:
	}
	queued()
	s.Equal("4", c.State().CopyAnswer)
	s.Equal(uint64(2), c.State().InputRevision)
	s.Len(s.updates, 3)
}

func (s *controllerSuite) TestCurrencyRevisionDuringRecognitionAndRefresh() {
	c := s.controller
	c.Submit(7, "100 USD to EUR")
	old := s.call()
	c.RefreshCurrency(1)
	currency := eligible(old.input, "90 EUR")
	currency.Syntax.Currency = true
	currency.CurrencyUsed = true
	currency.CurrencySources = []CurrencySource{{Index: 1, Timestamp: 123}}
	old.result <- currency
	s.callback()() // Recognition used old data: never publish that answer.
	s.Empty(c.State().CopyAnswer)
	fresh := s.call()
	s.Equal(old.input, fresh.input)
	currency.Answer, currency.CopyAnswer = "91 EUR", "91 EUR"
	fresh.result <- currency
	s.callback()()
	state := c.State()
	s.Equal(uint64(7), state.InputRevision)
	s.Equal(uint64(1), state.CurrencyRevision)
	s.Equal("91 EUR", state.CopyAnswer)
	s.False(state.InitialSelection)
	c.RefreshCurrency(2)
	s.Empty(c.State().CopyAnswer)
	refresh := s.call()
	c.RefreshCurrency(2)
	s.Equal(ControllerStats{Active: 1}, c.Stats())
	refresh.result <- currency
	s.callback()()
	s.Equal(uint64(2), c.State().CurrencyRevision)
	s.False(c.State().InitialSelection)
}

func (s *controllerSuite) TestSuspendResumeAndExplicitRefresh() {
	c := s.controller
	c.Submit(1, "1+1")
	first := s.call()
	first.result <- eligible(first.input, "2")
	queued := s.callback()
	c.SetActive(false)
	queued()
	s.Equal(QueryInactive, c.State().Status)
	s.Empty(c.State().CopyAnswer)
	c.Submit(2, "2+2")
	s.Equal(ControllerStats{}, c.Stats())
	c.SetActive(true)
	resumed := s.call()
	s.Equal("2+2", resumed.input)
	resumed.result <- eligible(resumed.input, "4")
	s.callback()()
	s.False(c.State().InitialSelection)
	c.Refresh()
	refresh := s.call()
	refresh.result <- QueryResult{
		Result: Result{Input: refresh.input, Answer: "must hide", CopyAnswer: "must hide"},
		Reason: IntentIncomplete,
	}
	s.callback()()
	s.Equal(QueryHidden, c.State().Status)
	s.Equal(IntentIncomplete, c.State().Reason)
	s.Empty(c.State().Answer)
	s.Empty(c.State().CopyAnswer)
}

func (s *controllerSuite) TestDynamicResultLifecycleIsRequestBound() {
	c := s.controller
	c.Submit(4, "rand()")
	first := s.call()
	first.result <- eligible(first.input, "0.125")
	s.callback()()
	shown := c.State()
	s.Equal(QueryReady, shown.Status)
	s.Equal("0.125", shown.Answer)
	s.Equal("0.125", shown.CopyAnswer)

	c.Submit(4, "rand()") // Same input revision is a catalog/usage update, not a request.
	c.SelectionMoved(4)
	s.Equal(shown.CalculationRevision, c.State().CalculationRevision)
	s.Equal("0.125", c.State().CopyAnswer)
	s.Equal(ControllerStats{}, c.Stats())
	c.RefreshCurrency(1) // Ordinary dynamic expressions do not depend on rates.
	s.Equal(ControllerStats{}, c.Stats())
	s.Equal("0.125", c.State().CopyAnswer)

	c.Refresh()
	s.Empty(c.State().CopyAnswer)
	refreshed := s.call()
	refreshed.result <- eligible(refreshed.input, "0.875")
	s.callback()()
	s.Equal("0.875", c.State().CopyAnswer)

	c.Submit(5, "rand()+1")
	edited := s.call()
	edited.result <- eligible(edited.input, "1.25")
	s.callback()()
	s.Equal("1.25", c.State().CopyAnswer)

	c.SetActive(false)
	s.Empty(c.State().CopyAnswer)
	c.SetActive(true)
	resumed := s.call()
	resumed.result <- eligible(resumed.input, "1.75")
	s.callback()()
	s.Equal("1.75", c.State().CopyAnswer)
}

func (s *controllerSuite) TestCloseJoinsCancellation() {
	c := s.controller
	c.Submit(1, "expensive")
	active := s.call()
	released := make(chan struct{})
	go func() {
		<-active.ctx.Done()
		active.result <- eligible(active.input, "obsolete")
		close(released)
	}()
	c.Close()
	<-released
	s.Equal(ControllerStats{}, c.Stats())
	s.Empty(c.State().CopyAnswer)
	s.Len(s.updates, 1)
	c.Submit(3, "after close")
	c.Refresh()
	c.RefreshCurrency(1)
	c.SetActive(true)
	s.Equal(ControllerStats{}, c.Stats())
}

func (s *controllerSuite) TestCloseMakesQueuedDeliveryInert() {
	c := s.controller
	c.Submit(1, "1+1")
	call := s.call()
	call.result <- eligible(call.input, "2")
	queued := s.callback()
	c.Close()
	queued()
	s.Len(s.updates, 1)
	s.Equal(QueryInactive, c.State().Status)
	s.Empty(c.State().CopyAnswer)
}
