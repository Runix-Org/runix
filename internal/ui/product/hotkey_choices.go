package product

import (
	"runix/internal/hotkeysettings"
	"runix/internal/launchable"
)

// hotkeyChoice projects the existing supported targets, not a second command catalog.
type hotkeyChoice struct {
	ID             string                         `json:"id"`
	Identity       string                         `json:"identity"`
	Title          string                         `json:"title"`
	Target         hotkeysettings.Assignment      `json:"target"`
	Available      bool                           `json:"available"`
	SavedLabel     string                         `json:"saved_label"`
	Status         string                         `json:"status"`
	Error          string                         `json:"error"`
	CheckAgain     bool                           `json:"check_again"`
	State          hotkeysettings.OperationResult `json:"state"`
	EffectiveLabel string                         `json:"effective_label"`
	Description    string                         `json:"description"`
	Assigned       bool                           `json:"assigned"`
}

func sameHotkeyTarget(a, b hotkeysettings.Assignment) bool {
	return a.Action == b.Action && a.ProviderID == b.ProviderID && a.ItemID == b.ItemID
}

func (a *shortcutAdapter) targetAvailable(target hotkeysettings.Assignment) bool {
	if target.Action == "toggle" || target.Action == "" {
		return true
	}
	return a.targetReadiness(target) == ""
}

func (a *shortcutAdapter) targetReadiness(target hotkeysettings.Assignment) hotkeysettings.OperationResult {
	if target.Action == "toggle" || target.Action == "" {
		return ""
	}
	if a.catalog == nil || target.ValidateTarget() != nil {
		return hotkeysettings.ResultUnavailable
	}
	catalog := a.catalog()
	id := launchable.Identity{ProviderID: target.ProviderID, ItemID: target.ItemID}
	if _, current, found := catalog.Lookup(id.String()); found && current.Identity == id {
		return ""
	}
	if catalog.Loading() {
		return hotkeysettings.ResultPending
	}
	return hotkeysettings.ResultUnavailable
}

func (a *shortcutAdapter) targetTitle(target hotkeysettings.Assignment) string {
	if target.Action == "toggle" {
		return "Show or hide runix"
	}
	id := launchable.Identity{ProviderID: target.ProviderID, ItemID: target.ItemID}
	if a.catalog != nil {
		if record, _, found := a.catalog().Lookup(id.String()); found {
			return record.Title
		}
		if a.catalog().Loading() {
			return "Loading command: " + target.ItemID
		}
	}
	return "Unavailable command: " + target.ItemID
}

func (a *shortcutAdapter) choices() []hotkeyChoice {
	choices := make([]hotkeyChoice, 0, 8)
	for _, id := range [...]string{
		"toggle", "settings", "create-shortcut", "notifications-history", "translate",
		"notes-search", "notes-create", "notes-open-last",
	} {
		target := hotkeysettings.Assignment{Action: "toggle"}
		identity := ""
		if id != "toggle" {
			target = hotkeysettings.Assignment{Action: "command", ProviderID: "runix", ItemID: id}
			identity = (launchable.Identity{ProviderID: "runix", ItemID: id}).String()
		}
		choice := hotkeyChoice{
			ID: id, Identity: identity, Title: a.targetTitle(target), Target: target,
			Available: a.targetAvailable(target), Status: "unassigned",
		}
		for _, saved := range a.value.Assignments {
			if sameHotkeyTarget(saved, target) {
				choice.Target, choice.SavedLabel, choice.Status = saved, saved.Label(), "inactive"
				choice.Assigned = true
				break
			}
		}
		for _, status := range a.value.Targets {
			if sameHotkeyTarget(status.Target, target) {
				choice.Status, choice.Error = status.Status, status.Error
				choice.CheckAgain = status.CheckAgain && choice.Available
				choice.State, choice.Description = status.State, status.Description
				if status.State == hotkeysettings.ResultActive && status.Preferred != nil &&
					status.Effective != nil && status.Preferred.Equal(*status.Effective) {
					choice.EffectiveLabel = status.Effective.Label()
				}
				break
			}
		}
		if !choice.Available {
			if a.targetReadiness(target) == hotkeysettings.ResultPending {
				choice.Status, choice.Error = "pending", ""
			} else {
				choice.Status = "unavailable"
				choice.Error = "This command is unavailable. Its saved shortcut is kept; you can remove it."
			}
		}
		choices = append(choices, choice)
	}
	return choices
}
