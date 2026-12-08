package product

import (
	"runix/internal/hotkeysettings"
	"runix/internal/launchable"
	"runix/internal/ui/launcher"
)

func (a *shortcutAdapter) dispatchActivation(
	lifecycle *launcher.Adapter, launches *launchAdapter, registry *launchable.Registry,
	assignment hotkeysettings.Assignment, activationContext hotkeysettings.ActivationContext, current func() bool,
) {
	if a.recording || a.draining || !current() {
		return
	}
	activation := a.native.PrepareActivation(activationContext, "runix")
	switch assignment.Action {
	case "command":
		activate := func(destination string, valid func() bool) {
			window := "runix-policy-window"
			if destination == "settings" {
				window = "runix-settings-window"
			}
			activation.ActivateWindow(window, valid)
		}
		if launches.requestItemHotkey(lifecycle, registry, assignment, current, activate) {
			return
		}
	case "toggle":
		if assignment.ValidateTarget() == nil && lifecycle.RequestGuarded("toggle", current, func(show bool) {
			if show {
				activation.ActivateWindow("runix-policy-window", current)
			} else {
				activation.Cancel()
			}
		}) {
			return
		}
	}
	activation.Cancel()
}

// requestItemHotkey reserves the shared lifecycle before showing, then submits
// the captured catalog target through ordinary primary-action activation.
func (a *launchAdapter) requestItemHotkey(
	lifecycle *launcher.Adapter, registry *launchable.Registry,
	assignment hotkeysettings.Assignment, current func() bool, activate func(string, func() bool),
) bool {
	if a.stopped || a.value.Busy || assignment.Action != "command" || assignment.ValidateTarget() != nil {
		return false
	}
	if a.itemAdmission != nil && !a.itemAdmission() {
		return false
	}
	id := (launchable.Identity{ProviderID: assignment.ProviderID, ItemID: assignment.ItemID}).String()
	captured, ok := registry.Catalog().ExecutableTarget(launchable.Identity{
		ProviderID: assignment.ProviderID, ItemID: assignment.ItemID,
	})
	if !ok || !current() {
		return false
	}
	valid := func() bool {
		if a.stopped || !current() {
			return false
		}
		target, found := registry.Catalog().ExecutableTarget(captured.Identity)
		return found && target == captured
	}
	return lifecycle.RequestNavigation(valid, func() bool {
		if a.value.Busy || a.itemAdmission != nil && !a.itemAdmission() {
			return false
		}
		a.controller.SetCatalog(registry.Catalog())
		a.commandGuard = valid
		if activate != nil {
			a.commandActivated = func(destination string) { activate(destination, valid) }
		}
		if !a.controller.Submit(id, captured.Generation, launchable.QueryContext{}) {
			a.commandGuard = nil
			a.commandActivated = nil
			return false
		}
		return true
	})
}

func (a *launchAdapter) setNavigationHandler(navigate func(string) bool) {
	a.controller.SetNavigationHandler(func(destination string) bool {
		if a.commandGuard != nil && !a.commandGuard() {
			return false
		}
		if !navigate(destination) {
			return false
		}
		if a.commandActivated != nil {
			a.commandActivated(destination)
		}
		return true
	})
}
