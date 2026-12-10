package hotkeysettings

import (
	"context"
	"errors"

	"runix/internal/waylandhotkey"
)

// A preview owns a real registration, but never a dispatch lease or durable intent.
func (c *Controller) discardPreview() {
	if c.preview != nil {
		c.preview.cancel()
		c.preview.binding.Close()
		c.preview = nil
	}
	for id, request := range c.pending {
		if request.action == "preview" {
			delete(c.pending, id)
			request.cancel()
		}
	}
	c.previewToken, c.snapshot.PreviewToken = 0, 0
	c.snapshot.CanSave = false
	if c.snapshot.CandidateStatus == "pending" || c.snapshot.CandidateStatus == "ready" {
		c.snapshot.CandidateStatus = "recorded"
	}
}

func (c *Controller) previewFailed(err error) {
	c.snapshot.CanSave = false
	c.snapshot.CandidateStatus = string(resultFor(err))
	c.snapshot.CandidateError = err.Error()
	c.fail(err.Error())
}

func (c *Controller) previewRequest(ctx context.Context, combination waylandhotkey.Combination, token uint64) {
	c.record(combination)
	c.previewToken, c.snapshot.PreviewToken = token, token
	if !c.snapshot.CanSave {
		return
	}
	c.snapshot.CanSave = false
	if token == 0 {
		c.previewFailed(&OperationError{
			Result: ResultError, Message: "Choose a shortcut again before confirming it.",
		})
		return
	}
	if c.Capabilities().Ownership != ApplicationManaged || c.backend == nil || !c.available {
		c.previewFailed(&OperationError{Result: ResultUnavailable, Message: "Global shortcuts are unavailable."})
		return
	}
	if err := ctx.Err(); err != nil {
		c.previewFailed(err)
		return
	}
	if !c.unchangedStore() {
		c.previewFailed(errors.New(c.snapshot.Error))
		return
	}
	if c.assignmentState(c.selectedTarget) != "" {
		c.previewFailed(&OperationError{
			Result: ResultUnavailable, Message: "This item is unavailable. Cancel and select it again.",
		})
		return
	}
	c.snapshot.Error, c.snapshot.ErrorEvent = "", false
	trigger := waylandhotkey.Trigger{Kind: waylandhotkey.TriggerKeyboard, Keyboard: combination}
	desired := c.selectedTarget
	desired.ID, desired.Preferred, desired.Enabled, desired.Activation = desired.BindingID(), &trigger, true, "press"
	if err := validateAssignments(c.withAssignment(desired)); err != nil {
		c.previewFailed(err)
		return
	}
	c.snapshot.CandidateStatus = "pending"
	c.begin(ctx, desired, "preview", nil, Assignment{}, false)
}

func (c *Controller) completePreview(request pendingRequest, completion Completion) UISnapshot {
	current := request.previewToken == c.previewToken && sameTarget(request.a, c.selectedTarget)
	if !current {
		request.cancel()
		if completion.Binding != nil {
			completion.Binding.Close()
		}
		return c.view()
	}
	err := completion.Err
	switch {
	case request.ctx.Err() != nil:
		err = request.ctx.Err()
	case request.generation != c.generation || request.revision != c.state(request.a).revision ||
		request.collection != c.revision:
		err = &OperationError{
			Result: ResultError, Message: "This shortcut changed. Choose the combination again.",
		}
	case !c.available || c.invalid:
		err = &OperationError{Result: ResultUnavailable, Message: "Global shortcuts are unavailable."}
	case c.assignmentState(request.a) != "":
		err = &OperationError{
			Result: ResultUnavailable, Message: "This item is unavailable. Cancel and select it again.",
		}
	case err == nil && (completion.Binding == nil || !completion.Binding.Valid()):
		err = &OperationError{
			Result: ResultError, Message: "The system did not confirm the shortcut. Choose another combination.",
		}
	}
	effective := completion.Effective
	if effective == nil {
		effective = request.a.Preferred
	}
	if err == nil {
		err = registrationError(request.a.Preferred, effective)
	}
	if err == nil && !c.unchangedStore() {
		err = errors.New(c.snapshot.Error)
	}
	if err != nil {
		request.cancel()
		if completion.Binding != nil {
			completion.Binding.Close()
		}
		c.previewFailed(err)
		return c.view()
	}
	c.preview = &provisionalBinding{
		a: request.a, binding: completion.Binding, effective: effective, description: completion.Description,
		ctx: request.ctx, cancel: request.cancel, revision: request.revision,
		generation: request.generation, collection: request.collection,
	}
	c.snapshot.CandidateStatus, c.snapshot.CandidateError, c.snapshot.CanSave = "ready", "", true
	return c.view()
}

func (c *Controller) confirmPreview(ctx context.Context, token uint64) {
	p := c.preview
	if token != 0 && c.previewToken != 0 && token != c.previewToken {
		return
	}
	if p == nil || token == 0 || token != c.previewToken {
		c.previewFailed(&OperationError{
			Result: ResultError, Message: "Choose a shortcut and wait for the check before confirming it.",
		})
		return
	}
	if ctx.Err() != nil || p.ctx.Err() != nil || !p.binding.Valid() || !c.available || c.invalid ||
		p.generation != c.generation || p.collection != c.revision || p.revision != c.state(p.a).revision ||
		!sameTarget(p.a, c.selectedTarget) || c.assignmentState(p.a) != "" {
		c.discardPreview()
		c.previewFailed(&OperationError{
			Result: ResultError, Message: "This shortcut check is no longer valid. Choose the combination again.",
		})
		return
	}
	if !c.unchangedStore() {
		message := c.snapshot.Error
		c.discardPreview()
		c.previewFailed(errors.New(message))
		return
	}
	if owner, conflict := c.ownerFor(p.a); conflict {
		c.discardPreview()
		c.conflict(p.a, owner)
		return
	}
	if err := registrationError(p.a.Preferred, p.effective); err != nil {
		c.discardPreview()
		c.previewFailed(err)
		return
	}
	c.snapshot.Error, c.snapshot.ErrorEvent = "", false
	var writeErr error
	old, found := c.assignmentFor(p.a)
	if !found || !assignmentsEqual(old, p.a) {
		committed, err := c.save(c.withAssignment(p.a))
		if !committed || c.invalid {
			c.discardPreview()
			c.previewFailed(errors.New("Could not save shortcut: " + err.Error()))
			return
		}
		writeErr = err
	}
	// save may publish committed-but-uncertain intent; never report it as rolled back.
	c.preview = nil
	p.cancel()
	runtime := c.state(p.a)
	c.retire(p.a, runtime)
	runtime.binding, runtime.effective, runtime.description = p.binding, p.effective, p.description
	runtime.state, runtime.lastResult, runtime.registration = ResultActive, ResultActive, ResultActive
	runtime.revoked, runtime.retry, runtime.skipped, runtime.err = false, false, false, ""
	runtime.conflictOwner, runtime.restore = "", c.suspended
	if !p.binding.Valid() {
		c.retire(p.a, runtime)
		c.gate(p.a, ResultRevoked)
		c.previewFailed(&OperationError{
			Result: ResultError, Message: "The shortcut was saved, but its registration was revoked. Use Retry.",
		})
		return
	}
	runtime.lease = newActivationLease()
	if !c.suspended {
		p.binding.Activate()
	}
	c.snapshot.Completed, c.snapshot.CandidateStatus, c.snapshot.CanSave = true, "active", false
	c.snapshot.Onboarding = false
	if writeErr != nil {
		c.snapshot.Completed = false
		c.previewFailed(errors.New("Shortcut was saved, but durability could not be confirmed: " + writeErr.Error()))
		runtime.lastResult, runtime.err = ResultError, c.snapshot.Error
	}
}
