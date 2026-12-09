package product

import (
	"context"

	"runix/internal/hotkeysettings"
)

func isHotkeyDialogAction(action string) bool {
	switch action {
	case "assign", "configure", "check", "retry-all", "enable", "record-apply":
		return true
	default:
		return false
	}
}

// The native export and input lease belong to the GUI thread, not the serial worker.
func (a *shortcutAdapter) startExternalDialog(command hotkeysettings.UICommand) bool {
	a.operationContext, a.operationCancel = context.WithCancel(a.lifetimeContext)
	a.externalDialog, a.busy = true, true
	a.draining = len(a.held) != 0
	a.value.Completed = false
	a.recorderError = ""
	a.dialogCommand = &command
	a.publish()
	if len(a.held) == 0 {
		a.startPendingDialog()
	}
	return true
}

func (a *shortcutAdapter) startPendingDialog() {
	if a.dialogCommand == nil || a.dialogCancel != nil || a.stopped {
		return
	}
	a.draining = false
	command := *a.dialogCommand
	a.dialogCancel = beginHotkeyDialog(func(parent, token string, release func()) {
		if a.stopped || !a.externalDialog || a.operationContext.Err() != nil {
			release()
			return
		}
		a.dialogCommand = nil
		a.dialogRelease = release
		a.dialogParentMissing = parent == ""
		a.operationContext = hotkeysettings.WithDialogContext(a.operationContext, hotkeysettings.DialogContext{
			ParentWindow: parent, ActivationToken: token,
		})
		generation := a.recordSourceGeneration
		if a.recoverySource != "" {
			generation = a.recoverySourceGeneration
		}
		a.commands <- shortcutCommand{
			command: command, ctx: a.operationContext,
			sourceGeneration: generation,
			recovery:         a.recoverySource != "",
		}
		a.publish()
	})
}

func (a *shortcutAdapter) cancelExternalDialog() {
	if !a.externalDialog {
		return
	}
	if a.operationCancel != nil {
		a.operationCancel()
	}
	// Wake deferred startup discovery without blocking the GUI behind a queued command.
	select {
	case a.catalogUpdates <- struct{}{}:
	default:
	}
	if a.dialogCommand != nil || a.stopped {
		a.finishExternalDialog()
		a.busy = false
		a.publish()
		a.drainPending()
	}
}

func (a *shortcutAdapter) finishExternalDialog() {
	if a.dialogCancel != nil {
		a.dialogCancel()
		a.dialogCancel = nil
	}
	if a.dialogRelease != nil {
		a.dialogRelease()
		a.dialogRelease = nil
	}
	if a.operationCancel != nil {
		a.operationCancel()
		a.operationCancel = nil
	}
	a.operationContext = nil
	a.dialogCommand = nil
	a.externalDialog = false
	a.resumePending = a.value.Suspended
}
