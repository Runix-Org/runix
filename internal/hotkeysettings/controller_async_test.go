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
	c.Run(context.Background(), UICommand{Action: "check"})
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

func (s *controllerSuite) TestCancelledSystemSetupPersistsGateAcrossRestart() {
	c, backend := systemController(s.T())
	assignment := assigned("toggle", "", "", 'p')
	seedAssignments(s.T(), c, []Assignment{assignment})
	c.observedStore = false
	c.refresh()
	c.Run(context.Background(), UICommand{Action: "startup", Hidden: true})
	c.Run(context.Background(), UICommand{Action: "check"})
	<-backend.calls
	actual := c.Run(context.Background(), UICommand{Action: "cancel"})
	completePending(c, actual)
	saved, _, err := c.store.readAll()
	s.Require().NoError(err)
	s.Equal(string(ResultCancelled), saved[0].RetryReason)
	replacement := &controlledSystem{calls: make(chan systemCall, 8), events: make(chan Event)}
	restarted := NewController(replacement, c.preferences)
	s.T().Cleanup(restarted.Close)
	actual = restarted.Run(context.Background(), UICommand{Action: "startup", Hidden: true})
	s.False(actual.Pending)
	s.True(actual.CheckAgain)
	s.Empty(replacement.calls)
	restarted.Run(context.Background(), UICommand{Action: "check"})
	retry := <-replacement.calls
	s.Len(retry.assignments, 1)
	retry.reply <- systemReply{results: []BindingResult{{ID: assignment.ID, Status: ResultRegistered, Generation: 2}}}
	actual = completePending(restarted, restarted.view())
	s.True(actual.CheckAgain)
	saved, _, err = restarted.store.readAll()
	s.Require().NoError(err)
	s.Empty(saved[0].RetryReason)
	s.Equal(assignment.Preferred, saved[0].Preferred)
}

func (s *controllerSuite) TestFailedConsentGateWriteSuppressesAutomaticRetryInProcess() {
	c, backend := systemController(s.T())
	assignment := assigned("toggle", "", "", 'p')
	seedAssignments(s.T(), c, []Assignment{assignment})
	c.observedStore = false
	c.refresh()
	c.Run(context.Background(), UICommand{Action: "startup", Hidden: true})
	c.Run(context.Background(), UICommand{Action: "check"})
	<-backend.calls
	c.store.values = updateFault{Values: c.store.values, err: errors.New("disk full")}
	actual := c.Run(context.Background(), UICommand{Action: "cancel"})
	completePending(c, actual)
	s.Contains(actual.Error, "retry requirement")
	c.Run(context.Background(), UICommand{Action: "refresh"})
	c.Run(context.Background(), UICommand{Action: "suspend"})
	actual = c.Run(context.Background(), UICommand{Action: "resume"})
	s.False(actual.Pending)
	s.True(actual.CheckAgain)
	s.Empty(backend.calls)
	saved, _, err := c.store.readAll()
	s.Require().NoError(err)
	s.Empty(saved[0].RetryReason, "failed persistence must not claim a durable gate")
}

func (s *controllerSuite) TestSystemSetupRevocationPersistsExplicitRetryGate() {
	c, backend := systemController(s.T())
	assignment := assigned("toggle", "", "", 'p')
	seedAssignments(s.T(), c, []Assignment{assignment})
	c.observedStore = false
	c.Run(context.Background(), UICommand{Action: "startup", Hidden: true})
	c.Run(context.Background(), UICommand{Action: "check"})
	call := <-backend.calls
	call.reply <- systemReply{err: &OperationError{
		Result: ResultRevoked, Interactive: true, Message: "The system closed the shortcut session.",
	}}
	actual := completePending(c, c.view())
	s.True(actual.CheckAgain)
	s.Equal(ResultRevoked, actual.State)
	saved, _, err := c.store.readAll()
	s.Require().NoError(err)
	s.Require().Len(saved, 1)
	s.Equal(string(ResultRevoked), saved[0].RetryReason)
	restarted := NewController(backend, c.preferences)
	s.T().Cleanup(restarted.Close)
	s.False(restarted.Run(context.Background(), UICommand{Action: "startup", Hidden: true}).Pending)
	s.Empty(backend.calls)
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
