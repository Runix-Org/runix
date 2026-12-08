package hotkeysettings

// TargetsChanged resumes only initial discovery, never a refused registration.
// The resolver and this method run on the controller's serial owner.
func (c *Controller) TargetsChanged() UISnapshot {
	c.restoreStartup()
	return c.view()
}

func (c *Controller) assignmentState(a Assignment) OperationResult {
	if c.targetState == nil || a.Action == "toggle" {
		return ""
	}
	return c.targetState(a)
}

func (c *Controller) restoreStartup() {
	if !c.startupWaiting || c.closed || c.invalid || c.suspended {
		return
	}
	ctx := c.startupContext
	if ctx.Err() != nil {
		c.startupWaiting, c.startupContext = false, nil
		for _, a := range c.assignments {
			if a.Enabled {
				c.gate(a, ResultCancelled)
			}
		}
		return
	}
	hasEligible := false
	waiting := false
	for _, a := range c.assignments {
		runtime := c.state(a)
		if !a.Enabled || runtime.revoked || runtime.retry {
			continue
		}
		state := c.assignmentState(a)
		if c.backend == nil || c.Capabilities().Ownership == 0 {
			state = ResultUnavailable
		}
		if state != "" {
			runtime.state = state
			runtime.retry = state != ResultPending
			waiting = waiting || state == ResultPending
		} else {
			hasEligible = true
			if c.Capabilities().Ownership == ApplicationManaged &&
				(runtime.state == ResultUnassigned || runtime.state == ResultPending) {
				c.bindSaved(ctx, a)
			}
		}
	}
	c.startupWaiting = waiting
	if waiting {
		return
	}
	c.startupContext = nil
	if c.Capabilities().Ownership == SystemManaged && hasEligible {
		c.reconcile(ctx, "startup")
	}
}
