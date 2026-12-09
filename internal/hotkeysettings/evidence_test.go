package hotkeysettings

import (
	"context"
	"errors"

	"runix/internal/waylandhotkey"
)

func (s *controllerSuite) TestSystemReplacementRequiresChosenEvidenceBeforeSaving() {
	for _, tc := range []struct {
		name      string
		effective *waylandhotkey.Trigger
		result    OperationResult
	}{
		{name: "equal", effective: trigger(combo('Q')), result: ResultActive},
		{name: "different", effective: trigger(combo('r')), result: ResultMismatch},
		{name: "opaque", result: ResultUnconfirmed},
	} {
		s.Run(tc.name, func() {
			c, backend := systemController(s.T())
			old := assigned("toggle", "", "", 'p')
			seedAssignments(s.T(), c, []Assignment{old})
			c.observedStore = false
			c.refresh()
			before := rawAssignments(s.T(), c.preferences)
			c.Run(context.Background(), UICommand{Action: "candidate", Combination: combo('q')})
			c.Run(context.Background(), UICommand{Action: "apply"})
			call := <-backend.calls
			call.reply <- systemReply{results: []BindingResult{{
				ID: old.ID, Status: ResultRegistered, Effective: tc.effective,
				Description: "Super+Q", Generation: 7,
			}}}
			actual := completePending(c, c.view())
			if tc.result == ResultActive {
				s.True(actual.Completed)
				s.Equal(uint32('q'), actual.Saved.Preferred.Keyboard.Keysym)
				s.Equal(ResultActive, actual.Targets[0].State)
			} else {
				s.False(actual.Completed)
				s.Equal(string(tc.result), actual.CandidateStatus)
				s.Equal(before, rawAssignments(s.T(), c.preferences))
				s.Zero(actual.ActiveCount)
			}
		})
	}
}

func (s *controllerSuite) TestChangedEvidenceInvalidatesQueuedActivationAndRejectsStaleRepair() {
	c, backend := systemController(s.T())
	old := assigned("toggle", "", "", 'p')
	seedAssignments(s.T(), c, []Assignment{old})
	c.observedStore = false
	c.refresh()
	c.Run(context.Background(), UICommand{Action: "startup", Hidden: true})
	call := <-backend.calls
	call.reply <- systemReply{results: []BindingResult{{
		ID: old.ID, Status: ResultRegistered, Effective: old.Preferred, Generation: 7,
	}}}
	actual := completePending(c, c.view())
	s.Equal(ResultActive, actual.State)
	pressed := 0
	var lease func() bool
	c.SetDispatcher(func(_ Assignment, activation ActivationContext, valid func() bool) {
		if activation.Phase == "pressed" {
			pressed++
			lease = valid
		}
	})
	event := Event{Kind: "activation", BindingID: old.ID, Phase: "pressed", Generation: 7}
	c.Observe(context.Background(), event)
	s.Require().NotNil(lease)
	s.True(lease())
	actual = c.Observe(context.Background(), Event{Kind: "changed", Results: []BindingResult{{
		ID: old.ID, Status: ResultRegistered, Effective: trigger(combo('q')), Generation: 7,
	}}})
	s.Equal(ResultMismatch, actual.State)
	s.False(lease())
	c.Observe(context.Background(), event)
	s.Equal(1, pressed)
	actual = c.Observe(context.Background(), Event{Kind: "changed", Results: []BindingResult{{
		ID: old.ID, Status: ResultRegistered, Effective: old.Preferred, Generation: 6,
	}}})
	s.Equal(ResultMismatch, actual.State)
	actual = c.Observe(context.Background(), Event{Kind: "changed", Results: []BindingResult{{
		ID: old.ID, Status: ResultRegistered, Description: "Super+P", Generation: 7,
	}}})
	s.Equal(ResultUnconfirmed, actual.State)
	c.Observe(context.Background(), event)
	s.Equal(1, pressed)
	actual = c.Observe(context.Background(), Event{Kind: "changed", Results: []BindingResult{{
		ID: old.ID, Status: ResultRegistered, Effective: old.Preferred, Generation: 7,
	}}})
	s.Equal(ResultActive, actual.State)
	c.Observe(context.Background(), event)
	s.Equal(2, pressed)
}

func (s *controllerSuite) TestSystemSaveFailureRetainsOldIntentAndReportsInterruptedRegistration() {
	c, backend := systemController(s.T())
	old := assigned("toggle", "", "", 'p')
	seedAssignments(s.T(), c, []Assignment{old})
	c.observedStore = false
	c.refresh()
	before := rawAssignments(s.T(), c.preferences)
	c.store.values = updateFault{Values: c.store.values, err: errors.New("disk full")}
	c.Run(context.Background(), UICommand{Action: "candidate", Combination: combo('q')})
	c.Run(context.Background(), UICommand{Action: "apply"})
	call := <-backend.calls
	call.reply <- systemReply{results: []BindingResult{{
		ID: old.ID, Status: ResultRegistered, Effective: trigger(combo('q')), Generation: 7,
	}}}
	actual := completePending(c, c.view())
	s.False(actual.Completed)
	s.Equal(before, rawAssignments(s.T(), c.preferences))
	s.Equal(ResultMismatch, actual.State)
	s.Equal(ResultError, actual.LastResult)
	s.Contains(actual.Error, "disk full")
	s.Contains(actual.Error, "interrupt")
	s.Zero(actual.ActiveCount)
}

func (s *controllerSuite) TestRejectedReplacementCanRetainConfirmedPreviousRegistration() {
	c, backend := systemController(s.T())
	old := assigned("toggle", "", "", 'p')
	seedAssignments(s.T(), c, []Assignment{old})
	c.observedStore = false
	c.refresh()
	before := rawAssignments(s.T(), c.preferences)
	c.Run(context.Background(), UICommand{Action: "candidate", Combination: combo('q')})
	c.Run(context.Background(), UICommand{Action: "apply"})
	call := <-backend.calls
	call.reply <- systemReply{results: []BindingResult{{
		ID: old.ID, Status: ResultRegistered, Effective: old.Preferred, Generation: 7,
	}}}
	actual := completePending(c, c.view())
	s.False(actual.Completed)
	s.Equal(before, rawAssignments(s.T(), c.preferences))
	s.Equal(ResultActive, actual.State)
	s.Equal(ResultMismatch, actual.LastResult)
	s.Equal(old.Preferred, actual.Targets[0].Effective)
}

func (s *controllerSuite) TestUnchangedChordWhileSuspendedDoesNotRebindOrSave() {
	c, backend := newTestController(s.T())
	old := assigned("toggle", "", "", 'p')
	seedAssignments(s.T(), c, []Assignment{old})
	c.observedStore = false
	c.refresh()
	before := rawAssignments(s.T(), c.preferences)
	c.Run(context.Background(), UICommand{Action: "suspend"})
	completed := saveCandidate(c, context.Background(), 'p')
	s.True(completed.Completed)
	s.Empty(backend.requests)
	s.Equal(before, rawAssignments(s.T(), c.preferences))
}

func (s *controllerSuite) TestUnexpectedApplicationTriggerCannotReplaceWorkingAssignment() {
	c, backend := newTestController(s.T())
	old, candidate := &testBinding{id: 1, valid: true}, &testBinding{id: 2, valid: true}
	backend.results = []requestResult{{binding: old}, {binding: candidate}}
	s.Require().True(saveCandidate(c, context.Background(), 'p').Completed)
	before := rawAssignments(s.T(), c.preferences)
	c.Run(context.Background(), UICommand{Action: "candidate", Combination: combo('q')})
	c.Run(context.Background(), UICommand{Action: "apply"})
	completion := <-c.Completions()
	completion.Effective = trigger(combo('r'))
	actual := c.Complete(completion)
	s.False(actual.Completed)
	s.Equal(ResultMismatch, actual.LastResult)
	s.Equal(ResultActive, actual.State)
	s.Equal(before, rawAssignments(s.T(), c.preferences))
	s.Same(old, c.state(Assignment{Action: "toggle"}).binding)
	s.Zero(old.closed)
	s.Equal(1, candidate.closed)
	s.Zero(candidate.activated)
	pressed := 0
	c.SetDispatcher(func(_ Assignment, activation ActivationContext, valid func() bool) {
		if activation.Phase == "pressed" && valid() {
			pressed++
		}
	})
	c.Observe(context.Background(), Event{
		Kind: "activation", BindingID: actual.Saved.ID, Binding: candidate, Phase: "pressed",
	})
	s.Zero(pressed)
	c.Observe(context.Background(), Event{
		Kind: "activation", BindingID: actual.Saved.ID, Binding: old, Phase: "pressed",
	})
	s.Equal(1, pressed)
}
