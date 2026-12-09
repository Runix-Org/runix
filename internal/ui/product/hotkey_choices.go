package product

import (
	"runix/internal/hotkeysettings"
	"runix/internal/launchable"
)

// hotkeyChoice projects catalog targets and saved intent without owning eligibility.
type hotkeyChoice struct {
	ID               string                         `json:"id"`
	Identity         string                         `json:"identity"`
	Title            string                         `json:"title"`
	Target           hotkeysettings.Assignment      `json:"target"`
	SourceGeneration uint64                         `json:"source_generation"`
	Available        bool                           `json:"available"`
	SavedLabel       string                         `json:"saved_label"`
	Status           string                         `json:"status"`
	Error            string                         `json:"error"`
	CheckAgain       bool                           `json:"check_again"`
	State            hotkeysettings.OperationResult `json:"state"`
	EffectiveLabel   string                         `json:"effective_label"`
	Description      string                         `json:"description"`
	Assigned         bool                           `json:"assigned"`
}

func (a *shortcutAdapter) sourceGeneration(target hotkeysettings.Assignment) (uint64, bool) {
	if a.catalog == nil || target.Action == "toggle" {
		return 0, false
	}
	identity := launchable.Identity{ProviderID: target.ProviderID, ItemID: target.ItemID}
	executable, found := a.catalog().ExecutableTarget(identity)
	return executable.Generation, found
}

func (a *shortcutAdapter) sourceCurrent(target hotkeysettings.Assignment, generation uint64, allowMissing bool) bool {
	if target.Action == "toggle" {
		return true
	}
	current, found := a.sourceGeneration(target)
	if generation == 0 {
		return allowMissing && !found
	}
	return found && current == generation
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
	if _, found := catalog.ExecutableTarget(id); found {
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
			return "Loading item: " + target.ItemID
		}
	}
	return "Unavailable item: " + target.ItemID
}

func (a *shortcutAdapter) choices() []hotkeyChoice {
	var catalog *launchable.Catalog
	if a.catalog != nil {
		catalog = a.catalog()
	}
	choices := []hotkeyChoice{{
		ID: "toggle", Title: "Show or hide runix", Target: hotkeysettings.Assignment{Action: "toggle"},
		Available: true, Status: "unassigned",
	}}
	seen := make(map[launchable.Identity]bool)
	for _, record := range catalog.Records() {
		identity := launchable.Identity{ProviderID: record.ProviderID, ItemID: record.DisplayID}
		if _, eligible := catalog.ExecutableTarget(identity); !eligible {
			continue
		}
		target := hotkeysettings.Assignment{
			Action: "command", ProviderID: identity.ProviderID, ItemID: identity.ItemID,
		}
		id := identity.String()
		if identity.ProviderID == "runix" {
			id = identity.ItemID
		}
		generation := uint64(0)
		if executable, found := catalog.ExecutableTarget(identity); found {
			generation = executable.Generation
		}
		choices = append(choices, hotkeyChoice{
			ID: id, Identity: identity.String(), Title: record.Title, Target: target,
			SourceGeneration: generation,
			Available:        true, Status: "unassigned",
		})
		seen[identity] = true
	}
	for _, saved := range a.value.Assignments {
		identity := launchable.Identity{ProviderID: saved.ProviderID, ItemID: saved.ItemID}
		if saved.Action == "toggle" || seen[identity] {
			continue
		}
		id := identity.String()
		if identity.ProviderID == "runix" {
			id = identity.ItemID
		}
		choices = append(choices, hotkeyChoice{
			ID: id, Identity: identity.String(), Title: a.targetTitle(saved), Target: saved,
			Status: "unassigned",
		})
	}
	for i := range choices {
		choice := &choices[i]
		target := choice.Target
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
				choice.Error = "This item is unavailable. Its saved shortcut is kept; you can change or remove it."
			}
		}
	}
	return choices
}
