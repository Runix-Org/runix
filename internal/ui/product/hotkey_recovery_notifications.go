package product

import (
	"fmt"

	"runix/internal/hotkeysettings"
	"runix/internal/notifications"
)

const hotkeyRecoveryRoute = "hotkey-recovery"

// hotkeyRecoveryNotifications publishes one startup summary; live review is always
// resolved by the product route rather than notification-owned state.
type hotkeyRecoveryNotifications struct {
	publisher notifications.Publisher
	notified  bool
}

func (n *hotkeyRecoveryNotifications) observe(snapshot hotkeysettings.UISnapshot) bool {
	if n.notified || !snapshot.StartupComplete {
		return false
	}
	n.notified = true
	if len(snapshot.Problems) == 0 && !snapshot.RepairRequired {
		return false
	}
	message := "Review shortcuts to see the affected assignments and available actions."
	title := "Some shortcuts could not be registered"
	if snapshot.RepairRequired && len(snapshot.Problems) == 0 {
		title = "Shortcut status could not be loaded"
		message = "Check DATA storage, then restart runix. Open Review shortcuts to inspect status."
	} else if len(snapshot.Problems) == 1 {
		message = "Review shortcuts to see the affected assignment and available actions."
	}
	if n.publisher == nil {
		return true
	}
	text := message
	if count := len(snapshot.Problems); count > 0 {
		assignmentLabel := "assignments"
		if count == 1 {
			assignmentLabel = "assignment"
		}
		text = fmt.Sprintf("%d saved shortcut %s need attention. %s", count, assignmentLabel, message)
		if snapshot.RepairRequired {
			text += " Some saved shortcut data also needs repair."
		}
	}
	n.publisher.Create(notifications.Message{
		Source: "hotkeys", Severity: notifications.Warning,
		Title: title, Message: text, Group: "registration-recovery",
		Actions: []notifications.Action{{
			ID: "review-shortcuts", Label: "Review Global Hotkeys", Kind: "route",
			Section: hotkeyRecoveryRoute, Enabled: true,
		}},
	})
	return true
}
