package hotkeysettings

import "context"

func (s *controllerSuite) TestPortalStartupWaitsForCatalogThenReconcilesOneEligibleSet() {
	c, backend := systemController(s.T())
	toggle := assigned("toggle", "", "", 'p')
	command := assigned("command", "runix", "translate", 't')
	missing := assigned("command", "runix", "settings", 's')
	seedAssignments(s.T(), c, []Assignment{toggle, command, missing})
	c.observedStore = false
	ready := false
	missingAvailable := false
	c.SetTargetResolver(func(a Assignment) OperationResult {
		if !ready {
			return ResultPending
		}
		if sameTarget(a, missing) && !missingAvailable {
			return ResultUnavailable
		}
		return ""
	})
	before := rawAssignments(s.T(), c.preferences)
	actual := c.Run(context.Background(), UICommand{Action: "startup", Hidden: true})
	s.True(actual.Pending)
	s.Equal(ResultPending, actual.Targets[1].State)
	s.Zero(actual.ErrorCount)
	s.Empty(backend.calls)
	c.TargetsChanged()
	s.Empty(backend.calls)
	ready = true
	c.TargetsChanged()
	call := <-backend.calls
	s.Equal([]Assignment{toggle, command}, call.assignments)
	call.reply <- systemReply{results: []BindingResult{
		{ID: toggle.ID, Status: ResultRegistered, Effective: toggle.Preferred, Generation: 1},
		{ID: command.ID, Status: ResultRegistered, Effective: command.Preferred, Generation: 1},
	}}
	actual = completePending(c, c.view())
	s.Equal(2, actual.ActiveCount)
	s.Equal(ResultUnavailable, actual.Targets[2].State)
	s.Equal(before, rawAssignments(s.T(), c.preferences))
	missingAvailable = true
	actual = c.TargetsChanged()
	s.Equal(ResultUnavailable, actual.Targets[2].State)
	s.True(actual.Targets[2].CheckAgain, "later portal consent requires an explicit retry")
	s.False(actual.Pending)
	s.Empty(backend.calls)
	c.Run(context.Background(), UICommand{Action: "check", Target: missing})
	call = <-backend.calls
	s.Equal([]Assignment{toggle, command, missing}, call.assignments)
	call.reply <- systemReply{results: []BindingResult{
		{ID: toggle.ID, Status: ResultRegistered, Effective: toggle.Preferred, Generation: 2},
		{ID: command.ID, Status: ResultRegistered, Effective: command.Preferred, Generation: 2},
		{ID: missing.ID, Status: ResultRegistered, Effective: missing.Preferred, Generation: 2},
	}}
	actual = completePending(c, c.view())
	s.Equal(3, actual.ActiveCount)
	s.Equal(before, rawAssignments(s.T(), c.preferences))
	c.Run(context.Background(), UICommand{Action: "startup"})
	s.Empty(backend.calls)
}

func (s *controllerSuite) TestApplicationStartupResumesDelayedCommandWithoutRebindingToggle() {
	c, backend := newTestController(s.T())
	toggle := assigned("toggle", "", "", 'p')
	command := assigned("command", "runix", "translate", 't')
	seedAssignments(s.T(), c, []Assignment{toggle, command})
	c.observedStore = false
	ready := false
	c.SetTargetResolver(func(Assignment) OperationResult {
		if !ready {
			return ResultPending
		}
		return ""
	})
	backend.results = []requestResult{
		{binding: &testBinding{id: 1, valid: true}},
		{binding: &testBinding{id: 2, valid: true}},
	}
	c.Run(context.Background(), UICommand{Action: "startup", Hidden: true})
	actual := c.Complete(<-c.Completions())
	s.Equal(ResultActive, actual.Targets[0].State)
	s.Equal(ResultPending, actual.Targets[1].State)
	s.True(actual.Pending)
	ready = true
	actual = completePending(c, c.TargetsChanged())
	s.Equal(2, actual.ActiveCount)
	s.Equal([]Assignment{toggle, command}, backend.requestAssignments)
	c.TargetsChanged()
	s.Len(backend.requests, 2)
}

func (s *controllerSuite) TestCancelledDiscoveryNeverStartsDeferredPortalDialog() {
	c, backend := systemController(s.T())
	command := assigned("command", "runix", "translate", 't')
	seedAssignments(s.T(), c, []Assignment{command})
	c.observedStore = false
	c.SetTargetResolver(func(Assignment) OperationResult { return ResultPending })
	ctx, cancel := context.WithCancel(context.Background())
	c.Run(ctx, UICommand{Action: "startup", Hidden: true})
	cancel()
	actual := c.TargetsChanged()
	s.False(actual.Pending)
	s.Equal(ResultCancelled, actual.Targets[0].State)
	present := true
	c.SetTargetResolver(func(Assignment) OperationResult {
		if !present {
			return ResultUnavailable
		}
		return ""
	})
	present = false
	actual = c.TargetsChanged()
	s.Equal(ResultUnavailable, actual.Targets[0].State)
	present = true
	actual = c.TargetsChanged()
	s.Equal(ResultUnavailable, actual.Targets[0].State)
	s.True(actual.Targets[0].CheckAgain)
	s.Empty(backend.calls, "a reappearing source must not clear cancellation suppression")
}

func (s *controllerSuite) TestApplicationSourceReappearanceRebinds() {
	c, backend := newTestController(s.T())
	command := assigned("command", "runix", "translate", 't')
	seedAssignments(s.T(), c, []Assignment{command})
	available := false
	c.observedStore = false
	c.SetTargetResolver(func(Assignment) OperationResult {
		if !available {
			return ResultUnavailable
		}
		return ""
	})
	actual := c.Run(context.Background(), UICommand{Action: "startup", Hidden: true})
	s.Equal(ResultUnavailable, actual.Targets[0].State)
	s.False(actual.Targets[0].CheckAgain, "missing source does not create a retry barrier")
	s.Empty(backend.requestAssignments)
	available = true
	backend.results = []requestResult{{binding: &testBinding{id: 1, valid: true}}}
	c.TargetsChanged()
	actual = c.Complete(<-c.Completions())
	s.Equal(ResultActive, actual.Targets[0].State)
	s.Equal([]Assignment{command}, backend.requestAssignments)
	available = false
	actual = c.TargetsChanged()
	s.Equal(ResultUnavailable, actual.Targets[0].State)
	s.False(actual.Targets[0].Status == "active", "removed source retires its live binding")
	available = true
	backend.results = []requestResult{{binding: &testBinding{id: 2, valid: true}}}
	c.TargetsChanged()
	actual = c.Complete(<-c.Completions())
	s.Equal(ResultActive, actual.Targets[0].State)
	s.Len(backend.requestAssignments, 2)
}
