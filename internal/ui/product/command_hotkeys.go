package product

import (
	"runix/internal/hotkeysettings"
	"runix/internal/launchable"
	"runix/internal/ui/launcher"
)

// requestCommandHotkey reserves the shared lifecycle before showing, then submits
// the captured catalog target through ordinary acknowledged command activation.
func (a *launchAdapter) requestCommandHotkey(
	lifecycle *launcher.Adapter, registry *launchable.Registry,
	assignment hotkeysettings.Assignment, current func() bool, activate func(string, func() bool),
) bool {
	if a.stopped || a.value.Busy || assignment.Action != "command" || assignment.ValidateTarget() != nil {
		return false
	}
	id := (launchable.Identity{ProviderID: assignment.ProviderID, ItemID: assignment.ItemID}).String()
	_, captured, ok := registry.Catalog().Lookup(id)
	if !ok {
		return false
	}
	valid := func() bool {
		if a.stopped || !current() {
			return false
		}
		_, target, found := registry.Catalog().Lookup(id)
		return found && target == captured
	}
	return lifecycle.RequestNavigation(valid, func() bool {
		if a.value.Busy {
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
