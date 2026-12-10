package hotkeysettings

import (
	"context"
	"errors"

	"runix/internal/waylandhotkey"
)

func (s *controllerSuite) TestSuspendedPreviewPromotesSameBindingAndResumesWithoutRegistration() {
	c, backend := newTestController(s.T())
	old, candidate := &testBinding{id: 1, valid: true}, &testBinding{id: 2, valid: true}
	backend.results = append(backend.results, requestResult{binding: old}, requestResult{binding: candidate})
	s.Require().True(saveCandidate(c, context.Background(), 'p').Completed)
	before := rawAssignments(s.T(), c.preferences)
	c.Run(context.Background(), UICommand{Action: "suspend"})
	backend.atomicRebind = true
	ready := runComplete(c, context.Background(), UICommand{
		Action: "preview", Combination: combo('q'), PreviewToken: 41,
	})
	s.Require().True(ready.CanSave)
	s.Equal(uint64(41), ready.PreviewToken)
	s.Equal(before, rawAssignments(s.T(), c.preferences))
	s.Zero(candidate.activated)
	confirmed := c.Run(context.Background(), UICommand{Action: "confirm-preview", PreviewToken: 41})
	s.True(confirmed.Completed)
	s.NotEqual(before, rawAssignments(s.T(), c.preferences))
	s.Same(candidate, c.state(Assignment{Action: "toggle"}).binding)
	s.Zero(candidate.activated, "capture still owns input until its closing key release")
	resumed := runComplete(c, context.Background(), UICommand{Action: "resume"})
	s.Equal(ResultActive, resumed.State)
	s.Equal(1, candidate.activated)
	s.Len(backend.requests, 2, "Confirm and resume must not register the candidate again")
	s.Empty(old.reconfigures)
	s.Empty(candidate.reconfigures)
}

func (s *controllerSuite) TestPreviewSupersessionAndStaleDiscardDoNotSaveOrDispatch() {
	c, backend := newTestController(s.T())
	c.available = true
	first, second := &testBinding{id: 1, valid: true}, &testBinding{id: 2, valid: true}
	backend.results = append(backend.results, requestResult{binding: first}, requestResult{binding: second})
	ctx := context.Background()
	runComplete(c, ctx, UICommand{Action: "preview", Combination: combo('p'), PreviewToken: 10})
	ready := runComplete(c, ctx, UICommand{Action: "preview", Combination: combo('q'), PreviewToken: 11})
	s.Require().True(ready.CanSave)
	s.Equal(uint64(11), ready.PreviewToken)
	s.Equal(1, first.closed)
	dispatched := 0
	c.SetDispatcher(func(Assignment, ActivationContext, func() bool) { dispatched++ })
	c.Observe(ctx, Event{Kind: "activation", BindingID: "runix:toggle", Binding: second, Phase: "pressed"})
	s.Zero(dispatched)
	unchanged := c.Run(ctx, UICommand{Action: "discard-preview", PreviewToken: 10})
	s.True(unchanged.CanSave, "a late discard belongs to the old candidate")
	s.Zero(second.closed)
	staleConfirm := c.Run(ctx, UICommand{Action: "confirm-preview", PreviewToken: 10})
	s.False(staleConfirm.Completed)
	s.True(staleConfirm.CanSave, "a stale confirmation cannot invalidate the newer preview")
	cancelled := c.Run(ctx, UICommand{Action: "discard-preview", PreviewToken: 11, ExpectedRevision: 999})
	s.False(cancelled.CanSave, "cleanup ignores stale view guards")
	s.Equal(1, second.closed)
	s.Zero(second.activated)
	s.Empty(rawAssignments(s.T(), c.preferences))
}

func (s *controllerSuite) TestDiscardedPendingPreviewClosesLateRegistration() {
	c, backend := applicationController(s.T())
	c.available = true
	ctx := context.Background()
	pending := c.Run(ctx, UICommand{Action: "preview", Combination: combo('p'), PreviewToken: 8})
	s.True(pending.Pending)
	call := <-backend.calls
	defer close(call.reply)
	cancelled := c.Run(ctx, UICommand{Action: "discard-preview", PreviewToken: 8})
	late := &testBinding{id: 5, valid: true}
	call.reply <- late
	actual := completePending(c, cancelled)
	s.False(actual.CanSave)
	s.Equal(1, late.closed)
	s.Zero(late.activated)
	s.Empty(rawAssignments(s.T(), c.preferences))
}

func (s *controllerSuite) TestPreviewFailureShowsInlineErrorAndReleasesBinding() {
	for _, mismatch := range []bool{false, true} {
		name := "denied"
		if mismatch {
			name = "mismatched evidence"
		}
		s.Run(name, func() {
			c, backend := newTestController(s.T())
			c.available = true
			binding := &testBinding{id: 9, valid: true}
			err := error(&OperationError{Result: ResultConflict, Message: "This shortcut is already in use."})
			if mismatch {
				err = nil
			}
			backend.results = append(backend.results, requestResult{binding: binding, err: err})
			c.Run(context.Background(), UICommand{Action: "preview", Combination: combo('p'), PreviewToken: 3})
			completion := <-c.Completions()
			if mismatch {
				completion.Effective = trigger(combo('q'))
			}
			failed := completePending(c, c.Complete(completion))
			s.False(failed.CanSave)
			s.NotEmpty(failed.CandidateError)
			s.NotEqual("pending", failed.CandidateStatus)
			s.Equal(uint64(3), failed.PreviewToken)
			s.Equal(1, binding.closed)
			s.Zero(binding.activated)
			s.Empty(rawAssignments(s.T(), c.preferences))
		})
	}
}

func (s *controllerSuite) TestPreviewInvalidationCannotBeConfirmed() {
	for _, reason := range []string{"revoked", "backend loss", "source loss", "cancelled context", "external write"} {
		s.Run(reason, func() {
			c, backend := newTestController(s.T())
			c.available = true
			target := Assignment{Action: "command", ProviderID: "runix", ItemID: "translate"}
			state := OperationResult("")
			c.SetTargetResolver(func(Assignment) OperationResult { return state })
			binding := &testBinding{id: 4, valid: true}
			backend.results = append(backend.results, requestResult{binding: binding})
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			ready := runComplete(c, ctx, UICommand{
				Action: "preview", Target: target, Combination: combo('p'), PreviewToken: 12,
			})
			s.Require().True(ready.CanSave)
			switch reason {
			case "revoked":
				c.Observe(ctx, Event{Kind: "revoked", Binding: binding, BindingID: target.BindingID()})
			case "backend loss":
				c.Observe(ctx, Event{Kind: "available", Available: false})
			case "source loss":
				state = ResultUnavailable
				c.TargetsChanged()
			case "cancelled context":
				cancel()
			case "external write":
				seedAssignments(s.T(), c, []Assignment{assigned("toggle", "", "", 'q')})
			}
			failed := c.Run(context.Background(), UICommand{
				Action: "confirm-preview", Target: target, PreviewToken: 12,
			})
			s.False(failed.Completed)
			s.False(failed.CanSave)
			s.NotEmpty(failed.CandidateError)
			s.Equal(1, binding.closed)
			s.Zero(binding.activated)
			s.Empty(c.assignments, "an invalid preview never becomes saved runtime intent")
		})
	}
}

func (s *controllerSuite) TestPreviewSaveFailureKeepsOldAssignmentAndRegistration() {
	c, backend := newTestController(s.T())
	old, candidate := &testBinding{id: 1, valid: true}, &testBinding{id: 2, valid: true}
	backend.results = append(backend.results, requestResult{binding: old}, requestResult{binding: candidate})
	s.Require().True(saveCandidate(c, context.Background(), 'p').Completed)
	before := rawAssignments(s.T(), c.preferences)
	runComplete(c, context.Background(), UICommand{Action: "preview", Combination: combo('q'), PreviewToken: 15})
	c.store.values = updateFault{Values: c.store.values, err: errors.New("disk full")}
	failed := c.Run(context.Background(), UICommand{Action: "confirm-preview", PreviewToken: 15})
	s.False(failed.Completed)
	s.False(failed.CanSave)
	s.Contains(failed.CandidateError, "disk full")
	s.Equal(before, rawAssignments(s.T(), c.preferences))
	s.Same(old, c.state(Assignment{Action: "toggle"}).binding)
	s.Zero(old.closed)
	s.Equal(1, candidate.closed)
	s.Zero(candidate.activated)
}

func (s *controllerSuite) TestUnchangedPreviewAvoidsWriteAndCancelledPreviewRestoresSavedChord() {
	for _, confirm := range []bool{false, true} {
		name := "cancel restores saved chord"
		if confirm {
			name = "confirm adopts without write"
		}
		s.Run(name, func() {
			c, backend := newTestController(s.T())
			old, candidate, restored := &testBinding{id: 1, valid: true},
				&testBinding{id: 2, valid: true}, &testBinding{id: 3, valid: true}
			backend.results = append(backend.results, requestResult{binding: old}, requestResult{binding: candidate})
			s.Require().True(saveCandidate(c, context.Background(), 'p').Completed)
			before := rawAssignments(s.T(), c.preferences)
			c.Run(context.Background(), UICommand{Action: "suspend"})
			ready := runComplete(c, context.Background(), UICommand{
				Action: "preview", Combination: combo('p'), PreviewToken: 9,
			})
			s.Require().True(ready.CanSave)
			c.store.values = updateFault{Values: c.store.values, err: errors.New("must not write unchanged intent")}
			if confirm {
				actual := c.Run(context.Background(), UICommand{Action: "confirm-preview", PreviewToken: 9})
				s.True(actual.Completed)
			} else {
				c.Run(context.Background(), UICommand{Action: "cancel"})
				backend.results = append(backend.results, requestResult{binding: restored})
			}
			actual := runComplete(c, context.Background(), UICommand{Action: "resume"})
			s.Equal(ResultActive, actual.State)
			s.Equal(before, rawAssignments(s.T(), c.preferences))
			if confirm {
				s.Equal(1, candidate.activated)
				s.Len(backend.requests, 2)
			} else {
				s.Equal(1, candidate.closed)
				s.Zero(candidate.activated)
				s.Equal(1, restored.activated)
				s.Equal(waylandhotkey.Combination{Keysym: 'p', Modifiers: waylandhotkey.Super}, backend.requests[2])
			}
		})
	}
}
