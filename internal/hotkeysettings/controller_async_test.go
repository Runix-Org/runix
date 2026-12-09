package hotkeysettings

import (
	"context"
	"errors"
	"testing"
)

type (
	systemReply struct {
		results []BindingResult
		err     error
	}
	systemCall struct {
		assignments []Assignment
		reply       chan systemReply
	}
	controlledSystem struct {
		calls  chan systemCall
		events chan Event
	}
)

func (b *controlledSystem) Capabilities() Capabilities {
	return Capabilities{Ownership: SystemManaged, Keyboard: true}
}
func (b *controlledSystem) Events() <-chan Event            { return b.events }
func (b *controlledSystem) Configure(context.Context) error { return nil }
func (b *controlledSystem) Reconcile(ctx context.Context, assignments []Assignment) ([]BindingResult, error) {
	call := systemCall{assignments: assignments, reply: make(chan systemReply, 1)}
	select {
	case b.calls <- call:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	select {
	case result := <-call.reply:
		return result.results, result.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func systemController(t *testing.T) (*Controller, *controlledSystem) {
	t.Helper()
	values := testValues(t)
	backend := &controlledSystem{calls: make(chan systemCall, 8), events: make(chan Event)}
	controller := NewController(backend, values)
	t.Cleanup(controller.Close)
	controller.refresh()
	return controller, backend
}

func (s *controllerSuite) TestSystemPartialResultsPreserveIntentAndRequireActivationEvidence() {
	c, backend := systemController(s.T())
	toggle := assigned("toggle", "", "", 'p')
	command := assigned("command", "runix", "translate", 't')
	seedAssignments(s.T(), c, []Assignment{toggle, command})
	c.observedStore = false
	c.refresh()
	c.Run(context.Background(), UICommand{Action: "startup", Hidden: true})
	call := <-backend.calls
	s.Equal([]Assignment{toggle, command}, call.assignments)
	effective := trigger(combo('q'))
	call.reply <- systemReply{results: []BindingResult{
		{ID: toggle.ID, Status: ResultRegistered, Generation: 1},
		{ID: command.ID, Status: ResultActive, Effective: effective, Description: "System shortcut", Generation: 1},
	}}
	actual := completePending(c, c.view())
	s.Equal(ResultUnconfirmed, actual.Targets[0].State)
	s.Equal(ResultRegistered, actual.Targets[0].Registration)
	s.Equal(ResultMismatch, actual.Targets[1].State)
	s.Nil(actual.Targets[0].Effective)
	s.Equal(effective, actual.Targets[1].Effective)
	saved, _, err := c.store.readAll()
	s.Require().NoError(err)
	s.Equal([]Assignment{toggle, command}, saved)
	var pressed int
	c.SetDispatcher(func(_ Assignment, activation ActivationContext, valid func() bool) {
		if activation.Phase == "pressed" && valid() {
			pressed++
		}
	})
	event := Event{Kind: "activation", BindingID: toggle.ID, Phase: "pressed", Generation: 2}
	c.Observe(context.Background(), event)
	s.Zero(pressed)
	event.Generation = 1
	c.Observe(context.Background(), event)
	c.Observe(context.Background(), event)
	s.Zero(pressed)
	s.Equal(ResultUnconfirmed, c.state(toggle).state)
	event.Phase = "released"
	c.Observe(context.Background(), event)
	event.Phase = "pressed"
	c.Observe(context.Background(), event)
	s.Zero(pressed)
}

func (s *controllerSuite) TestSystemRefusalIsSessionOnlyAndRestartRestoresEnabledSet() {
	for _, reason := range []OperationResult{ResultCancelled, ResultDenied, ResultRevoked} {
		s.Run(string(reason), func() {
			c, backend := systemController(s.T())
			toggle := assigned("toggle", "", "", 'p')
			command := assigned("command", "runix", "translate", 't')
			disabled := assigned("command", "runix", "settings", 's')
			disabled.Enabled = false
			seedAssignments(s.T(), c, []Assignment{toggle, command, disabled})
			c.observedStore = false
			before := rawAssignments(s.T(), c.preferences)
			c.Run(context.Background(), UICommand{Action: "startup", Hidden: true})
			call := <-backend.calls
			s.Equal([]Assignment{toggle, command}, call.assignments)
			call.reply <- systemReply{err: &OperationError{Result: reason, Message: "System setup stopped."}}
			actual := completePending(c, c.view())
			s.True(actual.CheckAgain)
			s.Equal(reason, actual.State)
			s.Equal(before, rawAssignments(s.T(), c.preferences))
			present := true
			c.SetTargetResolver(func(Assignment) OperationResult {
				if !present {
					return ResultUnavailable
				}
				return ""
			})
			present = false
			actual = c.TargetsChanged()
			s.Equal(ResultUnavailable, actual.Targets[1].State)
			present = true
			actual = c.TargetsChanged()
			s.Equal(ResultUnavailable, actual.Targets[1].State)
			s.True(actual.Targets[1].CheckAgain)
			s.Empty(backend.calls, "source reappearance must not clear refusal suppression")
			c.Run(context.Background(), UICommand{Action: "startup"})
			c.Run(context.Background(), UICommand{Action: "refresh"})
			c.Run(context.Background(), UICommand{Action: "suspend"})
			c.Run(context.Background(), UICommand{Action: "resume"})
			c.Observe(context.Background(), Event{Kind: "available", Available: true})
			s.Empty(backend.calls)
			replacement := &controlledSystem{calls: make(chan systemCall, 8), events: make(chan Event)}
			c.SetBackend(replacement)
			c.Observe(context.Background(), Event{Kind: "available", Available: true})
			s.Empty(replacement.calls)
			restarted := NewController(replacement, c.preferences)
			s.T().Cleanup(restarted.Close)
			actual = restarted.Run(context.Background(), UICommand{Action: "startup", Hidden: true})
			s.True(actual.Pending)
			retry := <-replacement.calls
			s.Equal([]Assignment{toggle, command}, retry.assignments)
			retry.reply <- systemReply{results: []BindingResult{
				{ID: toggle.ID, Status: ResultRegistered, Effective: toggle.Preferred, Generation: 2},
				{ID: command.ID, Status: ResultDenied, Generation: 2},
			}}
			actual = completePending(restarted, restarted.view())
			s.Equal(ResultActive, actual.Targets[0].State)
			s.Equal(ResultDenied, actual.Targets[1].State)
			s.Equal(ResultDisabled, actual.Targets[2].State)
			s.Equal(before, rawAssignments(s.T(), c.preferences))
			s.Empty(replacement.calls)
			// An explicit retry authorizes one new whole-set reconciliation in this process.
			restarted.Run(context.Background(), UICommand{Action: "check", Target: command})
			retry = <-replacement.calls
			s.Equal([]Assignment{toggle, command}, retry.assignments)
			retry.reply <- systemReply{}
			completePending(restarted, restarted.view())
			s.Equal(before, rawAssignments(s.T(), c.preferences))
		})
	}
}

func (s *controllerSuite) TestSessionSkipDoesNotWriteOrRetryThroughRecorder() {
	c, backend := newTestController(s.T())
	assignment := assigned("toggle", "", "", 'p')
	seedAssignments(s.T(), c, []Assignment{assignment})
	c.observedStore = false
	backend.results = []requestResult{{binding: &testBinding{id: 1, valid: true}}}
	runComplete(c, context.Background(), UICommand{Action: "startup", Hidden: true})
	before := rawAssignments(s.T(), c.preferences)
	c.store.values = updateFault{Values: c.store.values, err: errors.New("disk full")}
	actual := c.Run(context.Background(), UICommand{Action: "skip-session"})
	s.Equal(ResultCancelled, actual.State)
	s.Empty(actual.Error)
	c.Run(context.Background(), UICommand{Action: "suspend"})
	actual = c.Run(context.Background(), UICommand{Action: "resume"})
	s.False(actual.Pending)
	s.Len(backend.requests, 1)
	s.Equal(before, rawAssignments(s.T(), c.preferences))
}

type (
	applicationCall struct {
		assignment Assignment
		reply      chan Binding
	}
	controlledApplication struct {
		calls  chan applicationCall
		events chan Event
	}
)

func (b *controlledApplication) Capabilities() Capabilities {
	return Capabilities{Ownership: ApplicationManaged, Keyboard: true, RecorderSuspends: true}
}
func (b *controlledApplication) Events() <-chan Event { return b.events }
func (b *controlledApplication) Request(ctx context.Context, assignment Assignment) (Binding, error) {
	call := applicationCall{assignment: assignment, reply: make(chan Binding, 1)}
	select {
	case b.calls <- call:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	// Deliberately model a backend that returns a binding after cancellation.
	return <-call.reply, nil
}

func applicationController(t *testing.T) (*Controller, *controlledApplication) {
	t.Helper()
	values := testValues(t)
	backend := &controlledApplication{calls: make(chan applicationCall, 8), events: make(chan Event)}
	controller := NewController(backend, values)
	t.Cleanup(controller.Close)
	controller.refresh()
	return controller, backend
}

func (s *controllerSuite) TestRecoveryProjectionPendingSkipAndExplicitRetry() {
	c, backend := applicationController(s.T())
	assignment := assigned("toggle", "", "", 'p')
	seedAssignments(s.T(), c, []Assignment{assignment})
	c.observedStore = false
	c.refresh()
	pending := c.Run(context.Background(), UICommand{Action: "startup", Hidden: true})
	s.False(pending.StartupComplete)
	s.Empty(pending.Problems)
	failedCall := <-backend.calls
	failedCall.reply <- nil
	failed := completePending(c, pending)
	s.True(failed.StartupComplete)
	s.Require().Len(failed.Problems, 1)
	s.Equal(assignment, failed.Problems[0].Target)
	s.True(failed.Problems[0].CanRetry)
	s.Contains(failed.Problems[0].Reason, "confirm")
	skipped := c.Run(context.Background(), UICommand{Action: "skip-session", Target: assignment})
	s.Require().Len(skipped.Problems, 1)
	s.True(skipped.Problems[0].Skipped)
	s.True(skipped.Problems[0].CanRetry)
	retrying := c.Run(context.Background(), UICommand{Action: "check", Target: assignment})
	s.Empty(retrying.Problems)
	retryCall := <-backend.calls
	retryCall.reply <- &testBinding{id: 73, valid: true}
	recovered := completePending(c, retrying)
	s.Empty(recovered.Problems)
	s.True(recovered.StartupComplete)
}

func (s *controllerSuite) TestRetryAllPreservesActiveTargetAndRetriesOnlyEligibleFailures() {
	c, backend := applicationController(s.T())
	active := assigned("toggle", "", "", 'p')
	failed := assigned("command", "runix", "settings", 's')
	seedAssignments(s.T(), c, []Assignment{active, failed})
	c.observedStore = false
	c.refresh()
	activeRuntime := c.state(active)
	binding := &testBinding{id: 91, valid: true}
	activeRuntime.binding, activeRuntime.lease = binding, newActivationLease()
	activeRuntime.state, activeRuntime.registration = ResultActive, ResultActive
	failedRuntime := c.state(failed)
	failedRuntime.state, failedRuntime.lastResult, failedRuntime.err = ResultError, ResultError, "registration failed"
	failedRuntime.retry = true
	actual := c.Run(context.Background(), UICommand{Action: "retry-all"})
	s.Same(binding, activeRuntime.binding)
	s.True(binding.Valid())
	call := <-backend.calls
	s.Equal(failed.ID, call.assignment.ID)
	call.reply <- &testBinding{id: 92, valid: true}
	actual = completePending(c, actual)
	s.True(actual.Targets[0].State == ResultActive || actual.Targets[0].Status == "active")
	s.Empty(actual.Problems)
}

func (s *controllerSuite) TestPendingDiscoveryBecomesTerminalUnavailableProblem() {
	c, _ := applicationController(s.T())
	assignment := assigned("command", "runix", "settings", 's')
	seedAssignments(s.T(), c, []Assignment{assignment})
	c.observedStore = false
	c.refresh()
	state := ResultPending
	c.SetTargetResolver(func(Assignment) OperationResult { return state })
	pending := c.Run(context.Background(), UICommand{Action: "startup", Hidden: true})
	s.False(pending.StartupComplete)
	s.Empty(pending.Problems)
	state = ResultUnavailable
	terminal := c.TargetsChanged()
	s.True(terminal.StartupComplete)
	s.Require().Len(terminal.Problems, 1)
	s.Equal(ResultUnavailable, terminal.Problems[0].State)
	s.False(terminal.Problems[0].CanRetry)

	state = ""
	c.backend, c.available = nil, false
	unavailable := c.view()
	s.Require().Len(unavailable.Problems, 1)
	s.Equal(ResultUnavailable, unavailable.Problems[0].State)
	s.NotEqual(terminal.Problems[0].Reason, unavailable.Problems[0].Reason,
		"a missing saved item and an unavailable backend require different recovery guidance")
	s.False(unavailable.Problems[0].CanRetry)
}

func (s *controllerSuite) TestRetryAllExplicitlyRetriesSkippedAssignment() {
	c, backend := applicationController(s.T())
	assignment := assigned("toggle", "", "", 'p')
	seedAssignments(s.T(), c, []Assignment{assignment})
	c.observedStore = false
	c.refresh()
	runtime := c.state(assignment)
	runtime.state, runtime.lastResult, runtime.retry = ResultDenied, ResultDenied, true
	c.Run(context.Background(), UICommand{Action: "skip-session", Target: assignment})
	actual := c.Run(context.Background(), UICommand{Action: "retry-all"})
	s.False(c.state(assignment).skipped)
	s.Empty(actual.Problems)
	call := <-backend.calls
	call.reply <- &testBinding{id: 93, valid: true}
	actual = completePending(c, actual)
	s.Empty(actual.Problems)
}

func (s *controllerSuite) TestDisableWhileRequestPendingClosesLateBinding() {
	c, backend := applicationController(s.T())
	assignment := assigned("toggle", "", "", 'p')
	seedAssignments(s.T(), c, []Assignment{assignment})
	c.observedStore = false
	c.refresh()
	c.Run(context.Background(), UICommand{Action: "startup", Hidden: true})
	call := <-backend.calls
	defer close(call.reply)
	actual := c.Run(context.Background(), UICommand{Action: "disable"})
	s.False(actual.Pending)
	s.False(actual.Saved.Enabled)
	late := &testBinding{id: 41, valid: true}
	call.reply <- late
	completePending(c, actual)
	s.Equal(1, late.closed)
	s.Zero(late.activated)
	s.Nil(c.state(assignment).binding)
}

func (s *controllerSuite) TestIndependentTargetCompletionSurvivesConcurrentIntentChange() {
	c, backend := applicationController(s.T())
	toggle := assigned("toggle", "", "", 'p')
	seedAssignments(s.T(), c, []Assignment{toggle})
	c.observedStore = false
	c.refresh()
	c.Run(context.Background(), UICommand{Action: "startup", Hidden: true})
	first := <-backend.calls
	defer close(first.reply)
	command := Assignment{Action: "command", ProviderID: "runix", ItemID: "translate"}
	c.Run(context.Background(), UICommand{Action: "candidate", Target: command, Combination: combo('t')})
	c.Run(context.Background(), UICommand{Action: "apply", Target: command})
	original := &testBinding{id: 1, valid: true}
	first.reply <- original
	c.Complete(<-c.Completions())
	second := <-backend.calls
	defer close(second.reply)
	replacement := &testBinding{id: 2, valid: true}
	second.reply <- replacement
	actual := completePending(c, c.view())
	s.True(actual.Completed)
	s.Len(actual.Assignments, 2)
	s.Equal(1, original.activated)
	s.Equal(1, replacement.activated)
	s.Zero(original.closed)
}

func (s *controllerSuite) TestBackendLossRejectsLateGeneration() {
	c, backend := applicationController(s.T())
	c.Run(context.Background(), UICommand{Action: "candidate", Combination: combo('p')})
	c.Run(context.Background(), UICommand{Action: "apply"})
	call := <-backend.calls
	defer close(call.reply)
	c.Observe(context.Background(), Event{Kind: "available", Available: false})
	late := &testBinding{id: 5, valid: true}
	call.reply <- late
	actual := completePending(c, c.view())
	s.False(actual.Completed)
	s.Empty(actual.Assignments)
	s.Equal(1, late.closed)
	s.Zero(late.activated)
}

func (s *controllerSuite) TestDisableTerminatesHeldActivationAndInvalidatesQueuedDispatch() {
	c, backend := newTestController(s.T())
	binding := &testBinding{id: 1, valid: true}
	backend.results = []requestResult{{binding: binding}}
	s.Require().True(saveCandidate(c, context.Background(), 'p').Completed)
	var phases []string
	var guards []func() bool
	c.SetDispatcher(func(_ Assignment, activation ActivationContext, valid func() bool) {
		phases = append(phases, activation.Phase)
		guards = append(guards, valid)
	})
	event := Event{Kind: "activation", BindingID: c.assignments[0].ID, Binding: binding, Phase: "pressed"}
	c.Observe(context.Background(), event)
	c.Observe(context.Background(), event)
	s.Equal([]string{"pressed"}, phases)
	s.True(guards[0]())
	c.Run(context.Background(), UICommand{Action: "disable"})
	s.Equal([]string{"pressed", "released"}, phases)
	s.False(guards[0]())
	s.False(guards[1]())
	c.Observe(context.Background(), event)
	s.Len(phases, 2)
}
