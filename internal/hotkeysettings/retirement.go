package hotkeysettings

import (
	"context"
	"database/sql"
	"errors"

	"runix/internal/launchable"
)

// Retire removes one command's assignment in a caller-owned DATA transaction.
// The caller must invoke this on the controller's serial owner.
func (c *Controller) Retire(ctx context.Context, identity launchable.Identity,
	commit func(func(context.Context, *sql.Tx) error) error,
) (bool, error) {
	if !identity.Valid() || commit == nil {
		return false, errors.New("retire shortcut needs a valid identity and DATA commit")
	}
	target := Assignment{Action: "command", ProviderID: identity.ProviderID, ItemID: identity.ItemID}
	key := targetKey(target)
	if c.retired[key] {
		return false, errors.New("shortcut command retirement is already in progress")
	}
	c.retired[key] = true
	var saved Assignment
	found := false
	for _, assignment := range c.assignments {
		if sameTarget(assignment, target) {
			saved, found = assignment, true
			break
		}
	}
	c.cancelPending(&target, false)
	if runtime := c.states[key]; runtime != nil {
		c.terminate(target, runtime)
	}
	if sameTarget(c.selectedTarget, target) {
		c.discardPreview()
		c.targetRevision++
		c.snapshot.Candidate, c.snapshot.CandidateLabel = nil, ""
		c.snapshot.CanSave = false
	}
	committed := false
	err := commit(func(hookCtx context.Context, tx *sql.Tx) error {
		return RetireAssignmentTx(hookCtx, tx, identity)
	})
	if err != nil {
		delete(c.retired, key)
		if runtime := c.states[key]; runtime != nil {
			if found && saved.Enabled {
				c.bindSaved(ctx, saved)
			}
		}
		return false, err
	}
	committed = true
	remaining := make([]Assignment, 0, len(c.assignments))
	for _, assignment := range c.assignments {
		if !sameTarget(assignment, target) {
			remaining = append(remaining, assignment)
		}
	}
	if sameTarget(c.selectedTarget, target) {
		c.selectedTarget = Assignment{Action: "toggle"}
	}
	c.assignments = remaining
	if runtime := c.states[key]; runtime != nil {
		c.retire(saved, runtime)
	}
	c.revision++
	c.targetRevision++
	c.snapshot.Error, c.snapshot.ErrorEvent = "", false
	if updated, token, readErr := c.store.readAll(); readErr != nil {
		c.invalid = true
		c.fail("The command was deleted, but shortcut assignments could not be refreshed: " + readErr.Error())
		return committed, readErr
	} else {
		c.assignments, c.storeToken, c.invalid = updated, token, false
	}
	if c.Capabilities().Ownership == SystemManaged && found {
		c.begin(ctx, saved, "retire", c.assignments, saved, true)
	}
	return committed, nil
}

func (c *Controller) isRetired(target Assignment) bool {
	return c.retired[targetKey(target)]
}
