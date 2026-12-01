package hotkeysettings

import (
	"context"
	"errors"
)

func (s *controllerSuite) TestToggleChangesAndRemovalPreserveCommands() {
	c, backend := newTestController(s.T())
	toggle := Assignment{Action: "toggle", Combination: combo('p')}
	command := Assignment{Action: "command", ProviderID: "runix", ItemID: "translate", Combination: combo('t')}
	_, err := c.store.saveAll([]Assignment{toggle, command})
	s.Require().NoError(err)
	c.observedFile = false
	first, translation, replacement := &testBinding{id: 1, valid: true}, &testBinding{id: 2, valid: true},
		&testBinding{id: 3, valid: true}
	backend.results = []requestResult{{binding: first}, {binding: translation}, {binding: replacement}}
	started := c.Run(context.Background(), UICommand{Action: "startup", Hidden: true})
	s.Require().Len(started.Targets, 2)
	s.Equal("active", started.Targets[0].Status)
	s.Equal("active", started.Targets[1].Status)
	s.True(saveCandidate(c, context.Background(), 'q').Completed)
	s.Zero(translation.closed)
	s.Equal(1, replacement.activated)
	removed := c.Run(context.Background(), UICommand{Action: "remove"})
	s.True(removed.Completed)
	s.Nil(removed.Saved)
	s.Equal([]Assignment{command}, removed.Assignments)
	s.Zero(translation.closed)
	s.Equal(1, replacement.closed)
	late := c.Observe(context.Background(), Event{Kind: "revoked", Binding: first, Reason: 1})
	s.Equal("active", late.Targets[0].Status)
	s.False(late.Targets[0].CheckAgain)
	persisted, _, err := c.store.readAll()
	s.Require().NoError(err)
	s.Equal([]Assignment{command}, persisted)
}

func (s *controllerSuite) TestRecorderRestoresOnlyActiveIntentAndCheckTargetsOneAssignment() {
	c, backend := newTestController(s.T())
	toggle := Assignment{Action: "toggle", Combination: combo('p')}
	command := Assignment{Action: "command", ProviderID: "runix", ItemID: "translate", Combination: combo('t')}
	_, err := c.store.saveAll([]Assignment{toggle, command})
	s.Require().NoError(err)
	c.observedFile = false
	first, restored, recovered := &testBinding{id: 1, valid: true}, &testBinding{id: 2, valid: true},
		&testBinding{id: 3, valid: true}
	backend.results = []requestResult{
		{binding: first},
		{err: errors.New("command denied")},
		{binding: restored},
		{binding: recovered},
	}
	started := c.Run(context.Background(), UICommand{Action: "startup", Hidden: true})
	s.Require().Len(started.Targets, 2)
	s.Equal("active", started.Targets[0].Status)
	s.Equal("inactive", started.Targets[1].Status)
	s.True(started.Targets[1].CheckAgain)
	c.Run(context.Background(), UICommand{Action: "suspend"})
	resumed := c.Run(context.Background(), UICommand{Action: "resume"})
	s.Len(backend.requests, 3, "recorder does not automatically retry denied assignments")
	s.Contains(resumed.Targets[1].Error, "command denied")
	checked := c.Run(context.Background(), UICommand{Action: "check", Target: command})
	s.Equal("active", checked.Status)
	s.Len(backend.requests, 4)
	s.Equal(command, backend.requestAssignments[3])
	s.Zero(restored.closed)
	s.Equal(1, recovered.activated)
}

func (s *controllerSuite) TestSavedCandidateStaysUnselectedUntilRecordingEnds() {
	c, backend := newTestController(s.T())
	first, candidate, restored := &testBinding{id: 1, valid: true}, &testBinding{id: 2, valid: true},
		&testBinding{id: 3, valid: true}
	backend.results = []requestResult{{binding: first}, {binding: candidate}, {binding: restored}}
	s.Require().True(saveCandidate(c, context.Background(), 'p').Completed)
	c.Run(context.Background(), UICommand{Action: "suspend"})
	target := Assignment{Action: "command", ProviderID: "runix", ItemID: "translate"}
	c.Run(context.Background(), UICommand{Action: "candidate", Target: target, Combination: combo('t')})
	saved := c.Run(context.Background(), UICommand{Action: "apply", Target: target})
	s.True(saved.Completed)
	s.True(saved.Suspended)
	s.Zero(candidate.activated, "committed candidate cannot activate during recording")
	resumed := c.Run(context.Background(), UICommand{Action: "resume"})
	s.False(resumed.Suspended)
	s.Equal(1, candidate.activated)
	s.Equal(1, restored.activated)
	s.Len(backend.requests, 3)
}

func (s *controllerSuite) TestSelectTargetClearsCandidateWithoutWritingOrRegistering() {
	c, backend := newTestController(s.T())
	saved := Assignment{Action: "toggle", Combination: combo('p')}
	_, err := c.store.saveAll([]Assignment{saved})
	s.Require().NoError(err)
	c.observedFile = false
	backend.results = []requestResult{{binding: &testBinding{id: 1, valid: true}}}
	c.Run(context.Background(), UICommand{Action: "startup", Hidden: true})
	c.Run(context.Background(), UICommand{Action: "candidate", Combination: combo('q')})
	target := Assignment{Action: "command", ProviderID: "runix", ItemID: "translate"}
	selected := c.Run(context.Background(), UICommand{Action: "select", Target: target})
	s.Equal(target, selected.SelectedTarget)
	s.Nil(selected.Candidate)
	s.False(selected.CanSave)
	s.Empty(selected.CandidateStatus)
	s.Empty(selected.CandidateError)
	s.Len(backend.requests, 1, "select must not request a native binding")
	persisted, _, err := c.store.readAll()
	s.Require().NoError(err)
	s.Equal([]Assignment{saved}, persisted)
	s.Equal([]Assignment{saved}, selected.Assignments)
}

func (s *controllerSuite) TestDuplicateCandidateNamesOwnerAndApplyDoesNotRequest() {
	c, backend := newTestController(s.T())
	owner := Assignment{Action: "command", ProviderID: "runix", ItemID: "translate", Combination: combo('t')}
	_, err := c.store.saveAll([]Assignment{owner})
	s.Require().NoError(err)
	c.observedFile = false
	backend.results = []requestResult{{binding: &testBinding{id: 1, valid: true}}}
	c.Run(context.Background(), UICommand{Action: "startup", Hidden: true})
	target := Assignment{Action: "toggle"}
	conflict := c.Run(context.Background(), UICommand{Action: "candidate", Target: target, Combination: combo('t')})
	s.False(conflict.CanSave)
	s.Equal("invalid", conflict.CandidateStatus)
	s.Contains(conflict.CandidateError, "This shortcut is assigned to Translate.")
	s.Len(backend.requests, 1)
	candidate := combo('t')
	c.snapshot.Candidate = &candidate
	applied := c.Run(context.Background(), UICommand{Action: "apply", Target: target})
	s.False(applied.Completed)
	s.Contains(applied.Error, "This shortcut is assigned to Translate.")
	s.Len(backend.requests, 1, "authoritative conflict must be rejected before native request")
	persisted, _, err := c.store.readAll()
	s.Require().NoError(err)
	s.Equal([]Assignment{owner}, persisted)
}

func (s *controllerSuite) TestRevocationAtCommitRetainsIntentWithoutClaimingActive() {
	c, backend := newTestController(s.T())
	candidate := &testBinding{id: 1, valid: true}
	backend.results = []requestResult{{binding: candidate}}
	write := c.store.write
	c.store.write = func(path string, data []byte) (bool, error) {
		committed, err := write(path, data)
		candidate.valid = false
		return committed, err
	}
	actual := saveCandidate(c, context.Background(), 'p')
	s.False(actual.Completed)
	s.Equal("inactive", actual.Status)
	s.Require().NotNil(actual.Saved)
	s.Equal(uint32('p'), actual.Saved.Keysym)
	s.Contains(actual.Error, "saved")
	s.Zero(candidate.activated)
	persisted, _, err := c.store.readAll()
	s.Require().NoError(err)
	s.Equal([]Assignment{*actual.Saved}, persisted)
}
