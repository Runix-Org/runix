package hotkeysettings

import "context"

// TargetsChanged reconciles source readiness and resumes initial discovery, but never
// authorizes a refused registration.
// The resolver and this method run on the controller's serial owner.
func (c *Controller) TargetsChanged() UISnapshot {
	if c.previewToken != 0 && c.assignmentState(c.selectedTarget) != "" {
		c.discardPreview()
		c.previewFailed(&OperationError{
			Result: ResultUnavailable, Message: "This item is unavailable. Cancel and select it again.",
		})
	}
	c.reconcileTargetReadiness()
	c.restoreStartup()
	return c.view()
}

func (c *Controller) reconcileTargetReadiness() {
	if c.closed || c.invalid || c.suspended {
		return
	}
	for _, a := range c.assignments {
		if !a.Enabled || a.Action == "toggle" {
			continue
		}
		runtime := c.state(a)
		state := c.assignmentState(a)
		if state != "" {
			if state == ResultPending {
				continue
			}
			if runtime.state != ResultUnavailable {
				suppressed := runtime.retry
				runtime.revision++
				c.cancelPending(&a, false)
				c.retire(a, runtime)
				runtime.retry = suppressed
			}
			runtime.state, runtime.registration = ResultUnavailable, ResultUnavailable
			runtime.lastResult = ResultUnavailable
			continue
		}
		if runtime.state != ResultUnavailable || runtime.retry || runtime.revoked {
			continue
		}
		if c.startupWaiting || c.Capabilities().Ownership == SystemManaged {
			// Later portal registration requires an explicit user retry; the first
			// startup pass is the only automatically authorized system reconciliation.
			runtime.retry = !c.startupWaiting
			continue
		}
		runtime.state, runtime.registration = ResultUnassigned, ResultUnassigned
		c.begin(context.Background(), a, "restore", nil, Assignment{}, false)
	}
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
		if !a.Enabled || runtime.revoked || runtime.retry || runtime.skipped {
			continue
		}
		state := c.assignmentState(a)
		targetUnavailable := state == ResultUnavailable
		if c.backend == nil || c.Capabilities().Ownership == 0 {
			state = ResultUnavailable
			targetUnavailable = false
		}
		if state != "" {
			runtime.state = state
			if !targetUnavailable {
				runtime.retry = state != ResultPending
			}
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
