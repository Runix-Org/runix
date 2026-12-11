package hotkeysettings

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"

	"runix/internal/waylandhotkey"
)

// A lease invalidates already-posted GUI work without reading owner-thread maps.
type activationLease struct{ valid atomic.Bool }

func newActivationLease() *activationLease {
	lease := &activationLease{}
	lease.valid.Store(true)
	return lease
}

func (c *Controller) terminate(a Assignment, runtime *targetRuntime) {
	if runtime.lease != nil {
		runtime.lease.valid.Store(false)
		runtime.lease = nil
	}
	if held, ok := c.held[a.ID]; ok {
		delete(c.held, a.ID)
		held.Phase, held.Opaque = "released", nil
		if c.dispatch != nil {
			c.dispatch(a, held, func() bool { return false })
		}
	}
}

func (c *Controller) retire(a Assignment, runtime *targetRuntime) {
	c.terminate(a, runtime)
	if runtime.binding != nil {
		runtime.binding.Close()
		runtime.binding = nil
	}
	runtime.effective, runtime.description = nil, ""
	runtime.state = ResultUnassigned
	runtime.registration = ResultUnassigned
}

func (c *Controller) closeBindings() {
	for _, a := range c.assignments {
		runtime := c.state(a)
		state := runtime.state
		c.retire(a, runtime)
		if runtime.retry || runtime.revoked || state == ResultPending || state == ResultUnavailable {
			runtime.state = state
		}
	}
}

func (c *Controller) Close() {
	if c.closed {
		return
	}
	c.discardPreview()
	c.cancelPending(nil, true)
	c.closed = true
	c.generation++
	close(c.done)
	c.closeBindings()
}

func (c *Controller) cancelPending(target *Assignment, consent bool) {
	for id, request := range c.pending {
		if target != nil && !sameTarget(request.a, *target) && !request.system {
			continue
		}
		if !request.reconfigure && !request.compensation {
			delete(c.pending, id)
		}
		request.cancel()
		if consent && request.system && request.action != "configure" {
			c.gateSet(request, ResultCancelled)
		}
		runtime := c.state(request.a)
		runtime.lastResult = ResultCancelled
		if runtime.binding == nil && runtime.lease == nil {
			runtime.state = ResultCancelled
		}
	}
}

// Calls serialize outside the owner. Cancellation remains observable even when a
// backend is slow to return; any late binding is closed by the delivery owner.
func (c *Controller) begin(ctx context.Context, a Assignment, action string,
	proposed []Assignment, old Assignment, found bool,
) {
	if c.closed || c.backend == nil {
		c.fail("Global shortcuts are unavailable.")
		return
	}
	system := c.Capabilities().Ownership == SystemManaged
	if system {
		c.cancelPending(nil, false)
	} else {
		c.cancelPending(&a, false)
	}
	c.nextRequest++
	id := c.nextRequest
	requestCtx, cancel := context.WithCancel(ctx)
	runtime := c.state(a)
	reconfigurable, canReconfigure := runtime.binding.(ReconfigurableBinding)
	reconfigure := !system && action == "apply" && c.Capabilities().AtomicRebind &&
		canReconfigure && runtime.binding.Valid()
	request := pendingRequest{
		ctx: requestCtx, cancel: cancel, a: a, action: action,
		proposed: proposed, old: old, found: found, revision: runtime.revision,
		generation: c.generation, collection: c.revision, system: system,
		baseError: c.snapshot.Error, reconfigure: reconfigure, rebind: reconfigurable,
		oldEffective: runtime.effective, previewToken: c.previewToken,
	}
	if reconfigure {
		c.terminate(a, runtime)
	}
	var desired []Assignment
	if system && action != "configure" {
		source := proposed
		if source == nil {
			source = c.assignments
		}
		desired = make([]Assignment, 0, len(source))
		for _, candidate := range source {
			runtime := c.state(candidate)
			authorized := action == "apply" && (sameTarget(candidate, a) || !runtime.revoked)
			if candidate.Enabled && c.assignmentState(candidate) == "" &&
				(authorized || !runtime.revoked && !runtime.retry) {
				desired = append(desired, candidate)
			}
		}
		// Reconciliation may replace the whole session. Stop local dispatch before it.
		c.closeBindings()
	}
	previous, next := c.tail, make(chan struct{})
	c.tail = next
	request.release = next
	c.pending[id] = request
	backend := c.backend
	done, completions := c.done, c.completions
	var once sync.Once
	deliver := func(completion Completion) {
		sent := false
		once.Do(func() {
			select {
			case completions <- completion:
				sent = true
			case <-done:
			}
		})
		if !sent && completion.Binding != nil {
			completion.Binding.Close()
		}
	}
	if !reconfigure {
		go func() {
			select {
			case <-requestCtx.Done():
				deliver(Completion{RequestID: id, Err: requestCtx.Err()})
			case <-done:
			}
		}()
	}
	go func() {
		if !reconfigure {
			defer close(next)
		}
		if reconfigure {
			select {
			case <-previous:
			case <-done:
				return
			}
			if requestCtx.Err() != nil {
				deliver(Completion{RequestID: id, Err: requestCtx.Err()})
				return
			}
		} else {
			select {
			case <-previous:
			case <-requestCtx.Done():
				return
			case <-done:
				return
			}
			if requestCtx.Err() != nil {
				return
			}
		}
		completion := Completion{RequestID: id}
		if system {
			manager, ok := backend.(SystemBackend)
			if !ok {
				completion.Err = &OperationError{
					Result: ResultUnsupported, Message: "System shortcut management is unavailable.",
				}
			} else if action == "configure" {
				completion.Err = manager.Configure(requestCtx)
			} else {
				completion.Results, completion.Err = manager.Reconcile(requestCtx, desired)
			}
		} else {
			manager, ok := backend.(ApplicationBackend)
			if !ok {
				completion.Err = &OperationError{
					Result: ResultUnsupported, Message: "Application shortcut management is unavailable.",
				}
			} else if reconfigure {
				completion.Reconfigured = true
				completion.Err = reconfigurable.Reconfigure(requestCtx, a)
			} else {
				completion.Binding, completion.Err = manager.Request(requestCtx, a)
			}
		}
		deliver(completion)
	}()
}

func (c *Controller) eligible(assignments []Assignment) []Assignment {
	result := make([]Assignment, 0, len(assignments))
	for _, a := range assignments {
		runtime := c.state(a)
		if a.Enabled && c.assignmentState(a) == "" && !runtime.revoked && !runtime.retry {
			result = append(result, a)
		}
	}
	return result
}

func resultFor(err error) OperationResult {
	if errors.Is(err, context.Canceled) {
		return ResultCancelled
	}
	var operation *OperationError
	if errors.As(err, &operation) {
		return operation.Result
	}
	var unsupported *waylandhotkey.UnsupportedError
	if errors.As(err, &unsupported) {
		return ResultUnsupported
	}
	return ResultError
}

func (c *Controller) failed(request pendingRequest, err error) {
	result := resultFor(err)
	runtime := c.state(request.a)
	runtime.lastResult, runtime.err = result, err.Error()
	active := runtime.binding != nil && runtime.binding.Valid() || runtime.lease != nil && runtime.lease.valid.Load()
	if !active && runtime.registration != ResultRegistered && runtime.registration != ResultActive {
		runtime.state = result
	}
	if request.action == "apply" {
		c.snapshot.CandidateStatus, c.snapshot.CandidateError = string(result), err.Error()
	} else if request.action != "configure" {
		runtime.retry = true
	}
	interactive := request.system
	var operation *OperationError
	if errors.As(err, &operation) {
		interactive = interactive || operation.Interactive
	}
	if interactive && request.action != "configure" &&
		(result == ResultCancelled || result == ResultDenied || result == ResultRevoked) {
		c.gateSet(request, result)
	}
	message := err.Error()
	if request.action == "restore" && request.baseError != "" {
		message = request.baseError + " Could not restore the saved shortcut: " + message
	}
	if result == ResultCancelled {
		return
	}
	c.fail(message)
}

func (c *Controller) completeReconfigured(request pendingRequest, completion Completion, stale bool) UISnapshot {
	runtime := c.state(request.a)
	binding := request.rebind
	if binding == nil {
		close(request.release)
		return c.view()
	}
	defer request.cancel()
	asyncRelease := false
	defer func() {
		if !asyncRelease {
			close(request.release)
		}
	}()
	compensate := func(message string) {
		if runtime.binding == binding {
			c.terminate(request.a, runtime)
			runtime.effective = nil
			runtime.state, runtime.lastResult = ResultError, ResultError
			runtime.err = message
		}
		c.fail(message + " The saved assignment remains unchanged until the binding is restored.")
		if request.found && request.old.Preferred != nil && binding.Valid() {
			asyncRelease = true
			c.nextRequest++
			compensationID := c.nextRequest
			c.pending[compensationID] = pendingRequest{
				ctx: context.Background(), cancel: func() {}, a: request.a,
				old: request.old, generation: request.generation, revision: request.revision,
				rebind: binding, release: request.release, compensation: true,
				oldEffective: request.oldEffective,
			}
			completions, done := c.completions, c.done
			go func() {
				err := binding.Reconfigure(context.Background(), request.old)
				compensationCompletion := Completion{RequestID: compensationID, Compensation: true, Err: err}
				select {
				case completions <- compensationCompletion:
				case <-done:
					binding.Close()
					close(request.release)
				}
			}()
		} else {
			binding.Close()
		}
	}
	if completion.Err != nil {
		c.failed(request, completion.Err)
		if !stale && !c.suspended && !runtime.revoked && runtime.binding == binding && binding.Valid() {
			runtime.effective = request.oldEffective
			runtime.lease = newActivationLease()
			binding.Activate()
		}
		return c.view()
	}
	if !completion.Reconfigured || !binding.Valid() {
		c.retire(request.a, runtime)
		runtime.retry, runtime.state, runtime.lastResult = true, ResultRevoked, ResultRevoked
		c.fail("The shortcut binding was lost while changing its trigger.")
		return c.view()
	}
	if completion.Effective != nil {
		if evidenceErr := registrationError(request.a.Preferred, completion.Effective); evidenceErr != nil {
			c.failed(request, evidenceErr)
			compensate(evidenceErr.Error())
			return c.view()
		}
	}
	if stale || request.ctx.Err() != nil || c.suspended || !c.unchangedStore() {
		compensate("The shortcut changed, but its saved assignment is no longer current.")
		return c.view()
	}
	proposed := c.withAssignment(request.a)
	if owner, conflict := c.ownerFor(request.a); conflict {
		compensate("The shortcut conflicts with " + targetName(owner) + ".")
		return c.view()
	}
	committed, err := c.save(proposed)
	if !committed {
		if c.invalid {
			c.fail("Could not confirm saved shortcut assignments. The active binding was disabled: " + err.Error())
			return c.view()
		}
		if err == nil {
			err = errors.New("assignment was not committed")
		}
		compensate("Could not save shortcut; restoring the previous trigger: " + err.Error())
		return c.view()
	}
	if c.invalid {
		c.fail("Could not confirm saved shortcut assignments. The active binding was disabled.")
		return c.view()
	}
	runtime.effective = request.a.Preferred
	runtime.state, runtime.lastResult, runtime.err = ResultActive, ResultActive, ""
	runtime.registration = ResultActive
	runtime.lease = newActivationLease()
	if !c.suspended {
		binding.Activate()
	}
	c.snapshot.Completed, c.snapshot.CandidateStatus = err == nil, "active"
	c.snapshot.Onboarding, c.snapshot.CanSave = false, false
	if err != nil {
		c.fail("Shortcut was saved, but durability could not be confirmed: " + err.Error())
		runtime.lastResult, runtime.err = ResultError, c.snapshot.Error
		c.snapshot.CandidateStatus, c.snapshot.CandidateError = string(ResultError), c.snapshot.Error
	}
	return c.view()
}

func (c *Controller) completeCompensation(request pendingRequest, completion Completion) UISnapshot {
	binding := request.rebind
	runtime := c.state(request.a)
	if completion.Err != nil || binding == nil || !binding.Valid() {
		if binding != nil {
			binding.Close()
		}
		if runtime.binding == binding && runtime.revision == request.revision &&
			request.generation == c.generation && !runtime.revoked {
			runtime.binding = nil
			runtime.effective, runtime.description, runtime.lease = nil, "", nil
			runtime.retry, runtime.state, runtime.lastResult = true, ResultError, ResultError
			runtime.registration = ResultUnassigned
			runtime.err = "The saved shortcut could not be restored; the active binding was disabled."
		}
		reason := "the binding was not restored"
		if completion.Err != nil {
			reason = completion.Err.Error()
		}
		c.fail("The saved shortcut remains unchanged, but its active trigger could not be restored. " +
			"The binding was disabled: " + reason)
		close(request.release)
		return c.view()
	}
	if request.generation != c.generation || request.revision != runtime.revision ||
		runtime.revoked || runtime.retry || c.suspended || runtime.binding != binding {
		c.fail("The previous trigger was restored, but activation remains gated by the current shortcut state.")
		close(request.release)
		return c.view()
	}
	runtime.effective = request.oldEffective
	if runtime.effective == nil {
		runtime.effective = request.old.Preferred
	}
	runtime.state, runtime.registration = ResultActive, ResultActive
	runtime.lease = newActivationLease()
	binding.Activate()
	c.fail("The saved shortcut was not changed. The previous trigger was restored.")
	close(request.release)
	return c.view()
}

func (c *Controller) Complete(completion Completion) UISnapshot {
	request, ok := c.pending[completion.RequestID]
	if !ok {
		if completion.Binding != nil {
			completion.Binding.Close()
		}
		return c.view()
	}
	delete(c.pending, completion.RequestID)
	if request.compensation {
		return c.completeCompensation(request, completion)
	}
	if request.action == "preview" {
		return c.completePreview(request, completion)
	}
	defer request.cancel()
	stale := c.isRetired(request.a) || request.generation != c.generation ||
		request.revision != c.state(request.a).revision ||
		request.system && request.collection != c.revision ||
		request.action == "apply" && !sameTarget(request.a, c.selectedTarget)
	if request.reconfigure {
		return c.completeReconfigured(request, completion, stale)
	}
	if stale {
		if completion.Binding != nil {
			completion.Binding.Close()
		}
		return c.view()
	}
	if err := request.ctx.Err(); err != nil {
		if completion.Binding != nil {
			completion.Binding.Close()
		}
		c.failed(request, err)
		return c.view()
	}
	if completion.Err != nil {
		if completion.Binding != nil {
			completion.Binding.Close()
		}
		c.failed(request, completion.Err)
		return c.view()
	}
	if request.system {
		c.completeSystem(request, completion)
		return c.view()
	}
	binding := completion.Binding
	if binding == nil || !binding.Valid() {
		if binding != nil {
			binding.Close()
		}
		c.failed(request, errors.New("the backend did not confirm an active shortcut"))
		return c.view()
	}
	effective := completion.Effective
	if effective == nil {
		// Application backends confirm the requested trigger with their bound acknowledgement.
		effective = request.a.Preferred
	}
	if evidenceErr := registrationError(request.a.Preferred, effective); evidenceErr != nil {
		binding.Close()
		c.failed(request, evidenceErr)
		return c.view()
	}
	if !c.unchangedStore() {
		binding.Close()
		return c.view()
	}
	if request.action == "apply" {
		// Rebase this target on current intent; independent targets may have completed.
		proposed := c.withAssignment(request.a)
		if owner, conflict := c.ownerFor(request.a); conflict {
			binding.Close()
			c.conflict(request.a, owner)
			return c.view()
		}
		if !request.found || !assignmentsEqual(request.old, request.a) {
			committed, err := c.save(proposed)
			if !committed {
				binding.Close()
				c.fail("Could not save shortcut: " + err.Error())
				c.state(request.a).lastResult = ResultError
				c.state(request.a).err = c.snapshot.Error
				return c.view()
			}
			if err != nil {
				c.fail("Shortcut was saved, but durability could not be confirmed: " + err.Error())
			}
			if c.invalid {
				binding.Close()
				return c.view()
			}
		}
	}
	runtime := c.state(request.a)
	previousResult, previousError := runtime.lastResult, runtime.err
	c.retire(request.a, runtime)
	runtime.binding, runtime.err, runtime.retry, runtime.revoked = binding, "", false, false
	runtime.state, runtime.lastResult = ResultActive, ResultActive
	runtime.registration = ResultActive
	runtime.effective, runtime.description = effective, completion.Description
	if request.action == "restore" && previousError != "" {
		runtime.lastResult, runtime.err = previousResult, previousError
	}
	runtime.restore = c.suspended
	c.available = true
	if !binding.Valid() {
		c.retire(request.a, runtime)
		runtime.retry, runtime.state, runtime.lastResult = true, ResultRevoked, ResultRevoked
		c.gate(request.a, ResultRevoked)
		c.fail("The shortcut was saved, but the binding was revoked before activation.")
		return c.view()
	}
	runtime.lease = newActivationLease()
	if !c.suspended {
		binding.Activate()
	}
	if request.action == "apply" {
		c.snapshot.Completed, c.snapshot.CandidateStatus = c.snapshot.Error == "", "active"
		c.snapshot.Onboarding, c.snapshot.CanSave = false, false
		if c.snapshot.Error != "" {
			runtime.lastResult, runtime.err = ResultError, c.snapshot.Error
			c.snapshot.CandidateStatus, c.snapshot.CandidateError = string(ResultError), c.snapshot.Error
		}
	}
	return c.view()
}

func (c *Controller) completeSystem(request pendingRequest, completion Completion) {
	if request.action == "configure" {
		c.snapshot.Completed = true
		c.state(request.a).lastResult = ResultRegistered
		return
	}
	if !c.unchangedStore() {
		return
	}
	var operationErr error
	savedChanged := false
	if request.action == "apply" {
		chosen := BindingResult{Status: ResultUnassigned}
		for _, result := range completion.Results {
			if result.ID == request.a.ID {
				chosen = result
				break
			}
		}
		operationErr = systemRegistrationError(request.a, chosen)
		if operationErr == nil {
			committed, saveErr := c.save(request.proposed)
			savedChanged = committed
			if saveErr != nil {
				operationErr = saveErr
			}
			if !committed && operationErr == nil {
				operationErr = errors.New("the shortcut assignment was not saved")
			}
			if c.invalid {
				c.failed(request, operationErr)
				return
			}
			if committed {
				runtime := c.state(request.a)
				runtime.revoked, runtime.retry = false, false
			}
		}
	}
	// Missing IDs are distinct from registered IDs with no description.
	for _, a := range c.assignments {
		if !a.Enabled || c.assignmentState(a) != "" {
			continue
		}
		runtime := c.state(a)
		if runtime.skipped || runtime.revoked {
			continue
		}
		runtime.state, runtime.lastResult = ResultUnassigned, ResultUnassigned
		runtime.effective, runtime.description = nil, ""
		runtime.retry = true
	}
	for _, result := range completion.Results {
		c.applySystemResult(result, false)
	}
	for _, a := range c.assignments {
		runtime := c.state(a)
		if runtime.state == ResultDenied || runtime.state == ResultCancelled || runtime.state == ResultRevoked {
			c.gate(a, runtime.state)
		}
	}
	c.available = true
	c.snapshot.Completed = request.action == "apply" && operationErr == nil
	if operationErr != nil {
		c.failed(request, operationErr)
		if request.found && !savedChanged {
			c.fail(c.snapshot.Error + " The saved assignment was retained. " +
				"System session replacement may interrupt its registration; retry it explicitly.")
		}
		return
	}
	c.snapshot.Onboarding, c.snapshot.CanSave = false, false
}

func (c *Controller) applySystemResult(result BindingResult, changed bool) {
	for _, a := range c.assignments {
		if a.ID != result.ID || !a.Enabled || c.assignmentState(a) != "" {
			continue
		}
		runtime := c.state(a)
		if runtime.skipped {
			return
		}
		if runtime.revoked || changed && (result.Generation == 0 || result.Generation != runtime.eventGeneration) {
			return
		}
		c.retire(a, runtime)
		state := result.Status
		if state == "" {
			state = ResultRegistered
		}
		runtime.registration = state
		runtime.effective, runtime.description, runtime.eventGeneration =
			result.Effective, result.Description, result.Generation
		if state == ResultRegistered || state == ResultActive {
			if evidenceErr := systemRegistrationError(a, result); evidenceErr != nil {
				state = resultFor(evidenceErr)
				result.Error = evidenceErr
			} else {
				state = ResultActive
			}
		}
		runtime.state, runtime.lastResult = state, state
		runtime.retry = state != ResultActive
		runtime.err = ""
		runtime.conflictOwner = result.ConflictOwner
		if result.Error != nil {
			runtime.err = result.Error.Error()
			runtime.lastResult = resultFor(result.Error)
		}
		if state == ResultActive && result.Error == nil {
			runtime.lease = newActivationLease()
		}
		return
	}
}

func (c *Controller) gateSet(request pendingRequest, reason OperationResult) {
	if request.system && request.action != "configure" {
		source := request.proposed
		if source == nil {
			source = c.assignments
		}
		// Only previously committed intent can be retried after restart.
		for _, a := range source {
			if saved, found := c.assignmentFor(a); found && saved.Enabled {
				c.gate(saved, reason)
			}
		}
	} else if saved, found := c.assignmentFor(request.a); found {
		c.gate(saved, reason)
	}
}

func (c *Controller) gate(a Assignment, reason OperationResult) {
	runtime := c.state(a)
	c.retire(a, runtime)
	runtime.revoked, runtime.retry, runtime.restore = true, true, false
	runtime.state, runtime.lastResult = reason, reason
	runtime.revision++
	c.cancelPending(&a, false)
}

func (c *Controller) bindSaved(ctx context.Context, a Assignment) {
	runtime := c.state(a)
	if c.closed || c.invalid || runtime.revoked || runtime.retry || runtime.skipped ||
		c.suspended || !a.Enabled {
		return
	}
	if state := c.assignmentState(a); state != "" {
		if c.backend == nil || c.Capabilities().Ownership == 0 {
			state = ResultUnavailable
		}
		runtime.state = state
		runtime.retry = state != ResultPending
		return
	}
	if c.backend == nil || c.Capabilities().Ownership == 0 {
		runtime.state, runtime.retry = ResultUnavailable, true
		return
	}
	if c.Capabilities().Ownership == SystemManaged {
		c.begin(ctx, a, "reconcile", c.assignments, Assignment{}, false)
		return
	}
	if a.Preferred == nil {
		runtime.state = ResultUnassigned
		return
	}
	if runtime.binding != nil && runtime.binding.Valid() {
		runtime.binding.Activate()
		runtime.restore = false
		return
	}
	for _, request := range c.pending {
		if sameTarget(request.a, a) {
			return
		}
	}
	if runtime.binding != nil {
		c.retire(a, runtime)
	}
	action := "bind"
	if c.startupContext != nil {
		action = "startup"
	}
	c.begin(ctx, a, action, nil, Assignment{}, false)
}

func (c *Controller) reconcile(ctx context.Context, action string) {
	if c.closed || c.invalid {
		return
	}
	c.begin(ctx, c.selectedTarget, action, c.assignments, Assignment{}, false)
}

func (c *Controller) Observe(ctx context.Context, event Event) UISnapshot {
	if c.closed {
		return c.view()
	}
	switch event.Kind {
	case "activation":
		c.activation(event)
	case "changed":
		if c.Capabilities().Ownership == SystemManaged {
			for _, result := range event.Results {
				c.applySystemResult(result, true)
			}
		}
	case "xx_discovery":
		c.snapshot.XXAvailable = event.Available
	case "available":
		if event.Code == "xx_absent" || event.Code == "xx_seat_lost" || event.Code == "xx_available" ||
			event.Code == "xx_recovered" || event.Code == "xx_fallback" {
			c.snapshot.XXAvailable = event.Available
		}
		wasAvailable := c.available
		c.available = event.Available
		if !event.Available {
			c.discardPreview()
			c.snapshot.ConnectionStatus = "unavailable"
			c.snapshot.SessionStatus = event.Code
			c.recordRecoveryEvent(RecoveryEvent{Code: event.Code, Message: event.Message})
			c.generation++
			c.cancelPending(nil, false)
			c.closeBindings()
			for _, runtime := range c.states {
				if !runtime.revoked {
					runtime.state = ResultUnavailable
				}
				runtime.restore = false
			}
			message := event.Message
			if message == "" {
				message = "This session does not provide global shortcuts."
			}
			c.fail(message)
		} else {
			c.snapshot.ConnectionStatus = "connected"
			c.snapshot.SessionStatus = event.Code
			if !wasAvailable && event.Code != "" {
				c.recordRecoveryEvent(RecoveryEvent{Code: event.Code, Message: event.Message})
			}
			if event.Code == "xx_recovered" || event.Code == "portal_selected" ||
				event.Code == "portal_recovered" || event.Code == "xx_fallback" {
				c.snapshot.Error, c.snapshot.ErrorEvent = "", false
			}
			if !wasAvailable && c.loaded && !c.invalid && c.recoveryAllowed {
				if c.Capabilities().Ownership == SystemManaged {
					if len(c.eligible(c.assignments)) > 0 {
						c.reconcile(ctx, "reconcile")
					}
				} else {
					for _, a := range c.assignments {
						c.bindSaved(ctx, a)
					}
				}
			}
		}
	case "session_closed":
		c.discardPreview()
		c.snapshot.ConnectionStatus = "closed_by_policy"
		c.snapshot.SessionStatus = event.Code
		c.recordRecoveryEvent(RecoveryEvent{Code: event.Code, Message: event.Message})
		c.fail(event.Message)
	case "revoked":
		if c.preview != nil && event.Binding != nil && c.preview.binding == event.Binding {
			c.discardPreview()
			c.previewFailed(&OperationError{
				Result: ResultRevoked, Message: revocationMessage(event.Reason, event.Message),
			})
			return c.view()
		}
		for _, a := range c.assignments {
			if a.ID != event.BindingID {
				continue
			}
			runtime := c.state(a)
			if c.Capabilities().Ownership == SystemManaged {
				if event.Generation == 0 || event.Generation != runtime.eventGeneration ||
					(runtime.registration != ResultRegistered && runtime.registration != ResultActive) {
					break
				}
			} else if event.Binding == nil || runtime.binding != event.Binding {
				break
			}
			runtime.err = revocationMessage(event.Reason, event.Message)
			c.gate(a, ResultRevoked)
			if event.Code != "" {
				c.snapshot.SessionStatus = event.Code
				c.recordRecoveryEvent(RecoveryEvent{Code: event.Code, Message: event.Message})
			}
			c.fail(runtime.err)
			break
		}
	}
	return c.view()
}

func (c *Controller) recordRecoveryEvent(event RecoveryEvent) {
	c.snapshot.RecoveryEvents = append(c.snapshot.RecoveryEvents, event)
	if len(c.snapshot.RecoveryEvents) > 8 {
		c.snapshot.RecoveryEvents = append(
			[]RecoveryEvent(nil), c.snapshot.RecoveryEvents[len(c.snapshot.RecoveryEvents)-8:]...,
		)
	}
}

func (c *Controller) activation(event Event) {
	if event.Phase != "pressed" && event.Phase != "released" || c.suspended {
		return
	}
	for _, a := range c.assignments {
		if a.ID != event.BindingID {
			continue
		}
		if c.isRetired(a) {
			return
		}
		if !a.Enabled {
			continue
		}
		runtime := c.state(a)
		lease := runtime.lease
		if runtime.revoked || runtime.state != ResultActive || lease == nil || !lease.valid.Load() {
			return
		}
		binding := runtime.binding
		if c.Capabilities().Ownership == SystemManaged {
			if event.Generation == 0 || event.Generation != runtime.eventGeneration {
				return
			}
		} else if binding == nil || binding != event.Binding || !binding.Valid() {
			return
		}
		activation := event.Context
		activation.Phase, activation.Timestamp = event.Phase, event.Timestamp
		if event.Phase == "pressed" {
			if _, held := c.held[a.ID]; held {
				return
			}
			held := activation
			held.Opaque = nil
			c.held[a.ID] = held
			runtime.state = ResultActive
		} else {
			if _, held := c.held[a.ID]; !held {
				return
			}
			delete(c.held, a.ID)
		}
		if c.dispatch != nil {
			c.dispatch(a, activation, func() bool { return lease.valid.Load() && (binding == nil || binding.Valid()) })
		}
		return
	}
}
