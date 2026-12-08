// Package tray owns the native Qt tray icon and its menu on the GUI thread.
package tray

import (
	"fmt"
	"os"

	"runix/internal/ui/branding"

	qt "github.com/mappu/miqt/qt6"
)

// Install retains one registration, even without a host so Qt can register later.
// Request must submit launcher work without blocking the GUI thread.
// Call the returned cleanup on the GUI thread before destroying the application.
func Install(request func(string) bool) func() {
	return register(request, "runix UI lab", "toggle", []menuAction{
		{"Show", "show"}, {"Hide", "hide"}, {"Show / Hide", "toggle"},
	}, "#65D8BF").Close
}

// Registration owns a native tray entry and its menu on the GUI thread.
type Registration struct {
	entry *qt.QSystemTrayIcon
	menu  *qt.QMenu
	color string
}

// NewProduct installs the product tray with its persisted fixed icon color.
func NewProduct(request func(string) bool, color string) *Registration {
	return register(request, "runix", "show", []menuAction{{"Show", "show"}}, color)
}

// SetColor updates the existing tray registration without replacing its menu.
func (r *Registration) SetColor(color string) {
	if r.entry == nil || r.color == color {
		return
	}
	icon := branding.NewIcon(color)
	r.entry.SetIcon(icon)
	icon.Delete()
	r.color = color
}

// Close unregisters the tray. Repeated calls are harmless.
func (r *Registration) Close() {
	if r.entry == nil {
		return
	}
	r.entry.Hide()
	r.entry.Delete()
	r.menu.Delete()
	r.entry = nil
}

type menuAction struct{ label, command string }

func register(request func(string) bool, tooltip, clickCommand string, actions []menuAction,
	color string,
) *Registration {
	// Headless QPA plugins have no native tray and cannot register a host later.
	switch qt.QGuiApplication_PlatformName() {
	case "offscreen", "minimal":
		return &Registration{}
	}
	icon := branding.NewIcon(color)
	entry := qt.NewQSystemTrayIcon2(icon)
	icon.Delete()
	menu := qt.NewQMenu2()
	for _, action := range actions {
		menu.AddActionWithText(action.label).OnTriggered(func() {
			if !request(action.command) {
				fmt.Fprintln(os.Stderr, "The launcher is busy or stopping.")
			}
		})
	}
	menu.AddSeparator()
	menu.AddActionWithText("Quit").OnTriggered(qt.QCoreApplication_Quit)
	entry.SetContextMenu(menu)
	entry.SetToolTip(tooltip)
	entry.OnActivated(func(reason qt.QSystemTrayIcon__ActivationReason) {
		if reason == qt.QSystemTrayIcon__Trigger {
			if !request(clickCommand) {
				fmt.Fprintln(os.Stderr, "The launcher is busy or stopping.")
			}
		}
	})
	if !qt.QSystemTrayIcon_IsSystemTrayAvailable() {
		fmt.Fprintln(os.Stderr, "The system tray is not available. Use the activation socket to show the window.")
	}
	entry.Show()
	return &Registration{entry: entry, menu: menu, color: color}
}
