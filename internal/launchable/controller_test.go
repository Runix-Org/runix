package launchable

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"
	"runix/internal/querykey"
)

type (
	LaunchControllerSuite struct{ suite.Suite }
	controllerHarness     struct {
		callbacks chan func()
		outcomes  []LaunchOutcome
	}
)

func (h *controllerHarness) post(fn func())                { h.callbacks <- fn }
func (h *controllerHarness) changed(outcome LaunchOutcome) { h.outcomes = append(h.outcomes, outcome) }

func (h *controllerHarness) deliver(s *LaunchControllerSuite) {
	s.T().Helper()
	select {
	case callback := <-h.callbacks:
		callback()
	case <-time.After(time.Second):
		s.FailNow("timed out waiting for completion callback")
	}
}

func controllerCatalog(generation uint64, ids ...string) *Catalog {
	items := make([]Item, len(ids))
	for i, id := range ids {
		items[i] = Item{ID: id, Title: id}
	}
	snapshot, _ := NewSnapshot(generation, items, nil)
	return buildCatalog(map[string]*Snapshot{"desktop": snapshot}, nil)
}
func controllerID(local string) string       { return (Identity{"desktop", local}).String() }
func TestLaunchControllerSuite(t *testing.T) { suite.Run(t, new(LaunchControllerSuite)) }

func (s *LaunchControllerSuite) newHarness() *controllerHarness {
	return &controllerHarness{callbacks: make(chan func(), 8)}
}

func (s *LaunchControllerSuite) waitStarted(ch <-chan struct{}) {
	s.T().Helper()
	select {
	case <-ch:
	case <-time.After(time.Second):
		s.FailNow("handoff did not start")
	}
}

func (s *LaunchControllerSuite) TestDuplicateSubmissionAndSuccessReset() {
	h := s.newHarness()
	started, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	c := NewLaunchController(func(ctx context.Context, _ Target) (ExecutionResult, error) {
		close(started)
		select {
		case <-release:
			return ExecutionResult{}, nil
		case <-ctx.Done():
			return ExecutionResult{}, ctx.Err()
		}
	}, h.post, h.changed)
	defer c.Stop()
	defer once.Do(func() { close(release) })
	c.SetCatalog(controllerCatalog(2, "app.desktop"))
	c.VisibilityChanged(true)
	s.True(c.Submit(controllerID("app.desktop"), 2, QueryContext{}))
	s.waitStarted(started)
	s.False(c.Submit(controllerID("app.desktop"), 2, QueryContext{}), "busy submissions must be rejected")
	once.Do(func() { close(release) })
	h.deliver(s)
	s.True(h.outcomes[len(h.outcomes)-1].Hide)
	s.True(c.BeforeShow())
	s.False(c.BeforeShow())
}

func (s *LaunchControllerSuite) TestFailureRetryAndSuccessReset() {
	h := s.newHarness()
	calls := 0
	started := make(chan struct{}, 2)
	release := make(chan struct{})
	var once sync.Once
	c := NewLaunchController(func(ctx context.Context, _ Target) (ExecutionResult, error) {
		calls++
		started <- struct{}{}
		if calls == 1 {
			return ExecutionResult{}, errors.New("first failure")
		}
		select {
		case <-release:
			return ExecutionResult{}, nil
		case <-ctx.Done():
			return ExecutionResult{}, ctx.Err()
		}
	}, h.post, h.changed)
	defer c.Stop()
	defer once.Do(func() { close(release) })
	c.SetCatalog(controllerCatalog(2, "app.desktop"))
	c.VisibilityChanged(true)
	s.True(c.Submit(controllerID("app.desktop"), 2, QueryContext{}))
	s.waitStarted(started)
	h.deliver(s)
	s.Equal("failed", c.state.Phase)
	s.Equal("first failure", c.state.Error)
	s.False(c.BeforeShow())
	s.True(c.Submit(controllerID("app.desktop"), 2, QueryContext{}))
	s.waitStarted(started)
	once.Do(func() { close(release) })
	h.deliver(s)
	s.Equal("succeeded", c.state.Phase)
	s.True(h.outcomes[len(h.outcomes)-1].Hide)
	s.True(c.BeforeShow())
}

func (s *LaunchControllerSuite) TestStaleMissingRemovedAndNilCatalogsDoNotHandoff() {
	h := s.newHarness()
	calls := 0
	c := NewLaunchController(func(context.Context, Target) (ExecutionResult, error) {
		calls++
		return ExecutionResult{}, nil
	}, h.post, h.changed)
	defer c.Stop()
	id := controllerID("app.desktop")
	s.Run("stale generation", func() {
		c.SetCatalog(controllerCatalog(3, "app.desktop"))
		s.False(c.Submit(id, 2, QueryContext{}))
	})
	s.Run("missing item", func() {
		c.SetCatalog(controllerCatalog(3, "other.desktop"))
		s.False(c.Submit(id, 3, QueryContext{}))
	})
	s.Run("removed catalog", func() {
		c.SetCatalog(controllerCatalog(4))
		s.False(c.Submit(id, 4, QueryContext{}))
	})
	s.Run("nil catalog", func() {
		c.SetCatalog(nil)
		s.False(c.Submit(id, 4, QueryContext{}))
	})
	s.Zero(calls)
}

func (s *LaunchControllerSuite) TestSelectionClearsOnlyWhenSelectionChanges() {
	h := s.newHarness()
	c := NewLaunchController(func(context.Context, Target) (ExecutionResult, error) {
		return ExecutionResult{}, nil
	}, h.post, h.changed)
	defer c.Stop()
	c.SetCatalog(controllerCatalog(2, "app.desktop"))
	id := controllerID("app.desktop")
	s.False(c.Submit(id, 1, QueryContext{}))
	s.NotEmpty(c.state.Error)
	c.Select(id)
	s.NotEmpty(c.state.Error, "reselecting the same ID must not clear the error")
	c.Select("other")
	s.Empty(c.state.Error)
}

func (s *LaunchControllerSuite) TestHiddenFailureDoesNotRequestHideOrReset() {
	h := s.newHarness()
	started, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	c := NewLaunchController(func(ctx context.Context, _ Target) (ExecutionResult, error) {
		close(started)
		select {
		case <-release:
			return ExecutionResult{}, errors.New("failed while hidden")
		case <-ctx.Done():
			return ExecutionResult{}, ctx.Err()
		}
	}, h.post, h.changed)
	defer c.Stop()
	defer once.Do(func() { close(release) })
	c.SetCatalog(controllerCatalog(1, "app.desktop"))
	c.VisibilityChanged(true)
	s.True(c.Submit(controllerID("app.desktop"), 1, QueryContext{}))
	s.waitStarted(started)
	c.VisibilityChanged(false)
	once.Do(func() { close(release) })
	h.deliver(s)
	s.Equal("failed", c.state.Phase)
	s.False(h.outcomes[len(h.outcomes)-1].Hide)
	s.False(c.BeforeShow())
}

func (s *LaunchControllerSuite) TestVisibilityRevisionSuppressesHideButKeepsReset() {
	h := s.newHarness()
	started, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	c := NewLaunchController(func(ctx context.Context, _ Target) (ExecutionResult, error) {
		close(started)
		select {
		case <-release:
			return ExecutionResult{}, nil
		case <-ctx.Done():
			return ExecutionResult{}, ctx.Err()
		}
	}, h.post, h.changed)
	defer c.Stop()
	defer once.Do(func() { close(release) })
	c.SetCatalog(controllerCatalog(1, "app.desktop"))
	c.VisibilityChanged(true)
	s.True(c.Submit(controllerID("app.desktop"), 1, QueryContext{}))
	s.waitStarted(started)
	c.SetCatalog(controllerCatalog(2, "app.desktop"))
	c.VisibilityChanged(false)
	c.VisibilityChanged(true)
	once.Do(func() { close(release) })
	h.deliver(s)
	s.False(h.outcomes[len(h.outcomes)-1].Hide)
	s.True(c.BeforeShow(), "visibility revision must not consume success reset")
}

func (s *LaunchControllerSuite) TestStopCancelsWorkerAndInvalidatesQueuedCallback() {
	synctest.Test(s.T(), func(t *testing.T) {
		h := s.newHarness()
		var handoffErr error
		c := NewLaunchController(func(ctx context.Context, _ Target) (ExecutionResult, error) {
			<-ctx.Done()
			handoffErr = ctx.Err()
			return ExecutionResult{}, handoffErr
		}, h.post, h.changed)
		defer c.Stop()
		c.SetCatalog(controllerCatalog(1, "app.desktop"))
		require.True(t, c.Submit(controllerID("app.desktop"), 1, QueryContext{}))
		synctest.Wait()
		require.Empty(t, h.callbacks, "callback queued before worker cancellation")
		before := len(h.outcomes)
		c.Stop()
		require.ErrorIs(t, handoffErr, context.Canceled)
		require.Len(t, h.callbacks, 1, "Stop returned before completion was posted")
		callback := <-h.callbacks
		callback()
		require.Len(t, h.outcomes, before)
		require.Equal(t, "submitting", c.state.Phase)
		require.True(t, c.state.Busy)
	})
}

func (s *LaunchControllerSuite) TestHandoffReceivesFiveSecondDeadline() {
	synctest.Test(s.T(), func(t *testing.T) {
		h := s.newHarness()
		var deadline time.Time
		c := NewLaunchController(func(ctx context.Context, _ Target) (ExecutionResult, error) {
			deadline, _ = ctx.Deadline()
			<-ctx.Done()
			return ExecutionResult{}, ctx.Err()
		}, h.post, h.changed)
		defer c.Stop()
		c.SetCatalog(controllerCatalog(4, "app.desktop"))
		start := time.Now()
		require.True(t, c.Submit(controllerID("app.desktop"), 4, QueryContext{}))
		synctest.Wait()
		require.Equal(t, start.Add(5*time.Second), deadline)
		// Blocking advances virtual time to the actual handoff deadline.
		callback := <-h.callbacks
		callback()
		require.Equal(t, deadline, time.Now())
		require.Equal(t, "failed", c.state.Phase)
		require.False(t, c.state.Busy)
	})
}

func (s *LaunchControllerSuite) TestAccountingSurvivesCatalogVisibilityAndQueuedDelivery() {
	h := s.newHarness()
	release := make(chan struct{})
	counted := make(chan Activation, 2)
	key, eligible := querykey.Prepare("c")
	s.Require().True(eligible)
	query := QueryContext{Key: key, QueryRevision: 7, ProjectionRevision: 9, EventRevision: 1, RelevanceClass: 4}
	captured := query
	c := NewLaunchController(func(context.Context, Target) (ExecutionResult, error) {
		<-release
		return ExecutionResult{}, nil
	}, h.post, h.changed)
	defer c.Stop()
	c.SetSuccessHandler(func(event Activation) { counted <- event })
	c.SetCatalog(controllerCatalog(1, "app.desktop"))
	c.VisibilityChanged(true)
	s.True(c.Submit(controllerID("app.desktop"), 1, query))
	s.False(c.Submit(controllerID("app.desktop"), 1, query))
	query.Key, _ = querykey.Prepare("ca")
	query.QueryRevision++
	c.SetCatalog(controllerCatalog(2, "other.desktop"))
	c.Select(controllerID("other.desktop"))
	c.VisibilityChanged(false)
	c.VisibilityChanged(true)
	close(release)
	select {
	case event := <-counted:
		s.Equal(Target{Identity: Identity{"desktop", "app.desktop"}, Generation: 1}, event.Target)
		s.Equal(captured, event.Query, "late success retains the accepted query and projection")
	case <-time.After(time.Second):
		s.FailNow("successful handoff was not accounted before GUI delivery")
	}
	c.Stop()
	h.deliver(s)
	s.Equal("submitting", c.state.Phase, "stopped GUI delivery must not undo accounting")
	s.Empty(counted)
}

func (s *LaunchControllerSuite) TestRejectedAndFailedAttemptsDoNotCount() {
	for _, failure := range []error{errors.New("failed"), context.DeadlineExceeded, context.Canceled} {
		s.Run(failure.Error(), func() {
			h := s.newHarness()
			counted := make(chan Identity, 1)
			c := NewLaunchController(func(context.Context, Target) (ExecutionResult, error) {
				return ExecutionResult{}, failure
			}, h.post, h.changed)
			defer c.Stop()
			c.SetSuccessHandler(func(event Activation) { counted <- event.Target.Identity })
			c.SetCatalog(controllerCatalog(2, "app.desktop"))
			s.False(c.Submit(controllerID("app.desktop"), 1, QueryContext{}))
			s.True(c.Submit(controllerID("app.desktop"), 2, QueryContext{}))
			h.deliver(s)
			s.Empty(counted)
		})
	}
}

func (s *LaunchControllerSuite) TestNavigationCountsOnlyAfterOpeningAndNeverHides() {
	h := s.newHarness()
	c := NewLaunchController(func(context.Context, Target) (ExecutionResult, error) {
		return ExecutionResult{Navigation: "settings"}, nil
	}, h.post, h.changed)
	defer c.Stop()
	snapshot, err := NewSnapshot(1, []Item{{ID: "settings", Title: "Settings"}}, nil)
	s.Require().NoError(err)
	c.SetCatalog(buildCatalog(map[string]*Snapshot{"runix": snapshot}, nil))
	c.VisibilityChanged(true)
	id := Identity{"runix", "settings"}
	key, eligible := querykey.Prepare("settings")
	s.Require().True(eligible)
	query := QueryContext{Key: key, QueryRevision: 1, ProjectionRevision: 2, EventRevision: 3, RelevanceClass: 3}
	opened, counted := 0, 0
	c.SetNavigationHandler(func(destination string, intent NavigationIntent, valid func() bool, complete func(bool)) {
		s.Equal("settings", destination)
		s.Equal(NavigationChild, intent)
		s.Zero(counted, "a request is not a successful opening")
		s.True(valid())
		opened++
		complete(true)
	})
	c.SetSuccessHandler(func(actual Activation) {
		s.Equal(id, actual.Target.Identity)
		s.Equal(query, actual.Query)
		s.Equal(1, opened)
		counted++
	})
	s.True(c.Submit(id.String(), 1, query))
	s.False(c.Submit(id.String(), 1, query))
	var callback func()
	select {
	case callback = <-h.callbacks:
	case <-time.After(time.Second):
		s.FailNow("navigation completion was not queued")
	}
	s.Zero(opened)
	s.Zero(counted)
	callback()
	callback()
	s.Equal(1, counted)
	s.Equal(1, opened)
	s.False(h.outcomes[len(h.outcomes)-1].Hide)
	s.False(c.BeforeShow())
	c.SetNavigationHandler(func(_ string, _ NavigationIntent, valid func() bool, complete func(bool)) {
		complete(valid() && false)
	})
	s.True(c.Submit(id.String(), 1, QueryContext{}))
	h.deliver(s)
	s.Equal(1, counted, "revisiting an open form must not count")
	s.Equal("failed", c.state.Phase)
}

func (s *LaunchControllerSuite) TestObsoleteNavigationDoesNotOpenOrCount() {
	for _, change := range []string{
		"hide", "new interaction", "selection", "source changed", "removed", "deadline", "stop",
	} {
		s.Run(change, func() {
			h := s.newHarness()
			c := NewLaunchController(func(context.Context, Target) (ExecutionResult, error) {
				return ExecutionResult{Navigation: "settings"}, nil
			}, h.post, h.changed)
			defer c.Stop()
			c.SetCatalog(controllerCatalog(1, "settings"))
			c.VisibilityChanged(true)
			opened, counted := 0, 0
			var validate func() bool
			var acknowledge func(bool)
			c.SetNavigationHandler(func(_ string, _ NavigationIntent, valid func() bool, complete func(bool)) {
				validate, acknowledge = valid, complete
			})
			s.True(c.Submit(controllerID("settings"), 1, QueryContext{}))
			var callback func()
			select {
			case callback = <-h.callbacks:
			case <-time.After(time.Second):
				s.FailNow("navigation completion was not queued")
			}
			callback()
			switch change {
			case "hide":
				c.VisibilityChanged(false)
			case "new interaction":
				c.VisibilityChanged(false)
				c.VisibilityChanged(true)
			case "selection":
				c.Select(controllerID("another"))
			case "source changed":
				c.SetCatalog(controllerCatalog(2, "settings"))
			case "removed":
				c.SetCatalog(controllerCatalog(2))
			case "deadline":
				expired, cancel := context.WithDeadline(context.Background(), time.Unix(0, 0))
				defer cancel()
				c.attempt.ctx = expired
			case "stop":
				c.Stop()
			}
			if change == "stop" {
				s.Zero(counted)
				s.False(c.BeforeShow())
				return
			}
			s.False(validate())
			acknowledge(true)
			s.Zero(opened)
			s.Zero(counted)
			s.False(c.BeforeShow())
			s.False(h.outcomes[len(h.outcomes)-1].Hide)
		})
	}
}

func (s *LaunchControllerSuite) TestPendingRootNavigationIgnoresSearchSelectionAndAcknowledgesOnce() {
	h := s.newHarness()
	c := NewLaunchController(func(context.Context, Target) (ExecutionResult, error) {
		return ExecutionResult{Navigation: "history"}, nil
	}, h.post, h.changed)
	defer c.Stop()
	c.SetCatalog(controllerCatalog(1, "history"))
	var validate func() bool
	var acknowledge func(bool)
	counted := 0
	c.SetNavigationHandler(func(destination string, intent NavigationIntent, valid func() bool, complete func(bool)) {
		s.Equal("history", destination)
		s.Equal(NavigationRoot, intent)
		validate, acknowledge = valid, complete
	})
	c.SetSuccessHandler(func(Activation) { counted++ })
	query := QueryContext{Navigation: NavigationRoot}
	s.True(c.Submit(controllerID("history"), 1, query))
	h.deliver(s)
	s.True(validate(), "direct-root opening is valid before installation while hidden")
	c.Select(controllerID("search-result")) // Lifecycle refresh can replace Search selection.
	s.True(validate(), "root validity belongs to the captured target, not Search selection")
	acknowledge(true) // The screen installation may itself change selection/visibility.
	acknowledge(true)
	s.Equal(1, counted, "duplicate acknowledgements must not double-account")
	s.Equal("succeeded", c.state.Phase)
}

func (s *LaunchControllerSuite) TestAcceptanceRevisionSurvivesDelayedExternalAndInternalSuccess() {
	for _, navigation := range []string{"", "settings"} {
		s.Run(map[bool]string{true: "internal", false: "external"}[navigation != ""], func() {
			h := s.newHarness()
			started, release := make(chan struct{}), make(chan struct{})
			c := NewLaunchController(func(ctx context.Context, _ Target) (ExecutionResult, error) {
				close(started)
				select {
				case <-release:
					return ExecutionResult{Navigation: navigation}, nil
				case <-ctx.Done():
					return ExecutionResult{}, ctx.Err()
				}
			}, h.post, h.changed)
			defer c.Stop()
			c.SetCatalog(controllerCatalog(2, "app.desktop"))
			c.VisibilityChanged(true)
			var revision uint64 = 10
			c.SetAcceptanceRevision(func() uint64 { revision++; return revision })
			c.SetNavigationHandler(func(value string, _ NavigationIntent, valid func() bool, complete func(bool)) {
				if valid() {
					complete(value == "settings")
				}
			})
			accepted := make(chan Activation, 1)
			c.SetSuccessHandler(func(value Activation) { accepted <- value })
			s.Require().True(c.Submit(controllerID("app.desktop"), 2, QueryContext{}))
			s.waitStarted(started)
			revision++ // A reset may advance the same clock while handoff is pending.
			close(release)
			h.deliver(s)
			select {
			case activation := <-accepted:
				s.Equal(uint64(11), activation.Query.EventRevision)
				s.False(activation.Query.Key.Valid(), "home/direct success still carries its acceptance barrier")
			case <-time.After(time.Second):
				s.FailNow("successful activation was not counted")
			}
		})
	}
}
