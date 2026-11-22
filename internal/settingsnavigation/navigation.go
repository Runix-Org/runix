// Package settingsnavigation owns Qt-free settings route metadata and navigation history.
package settingsnavigation

import (
	"errors"
	"fmt"
)

// Page identifies a canonical settings category.
type Page string

const (
	General    Page = "general"
	Appearance Page = "appearance"
	Shortcut   Page = "shortcut"
	Browser    Page = "browser"
	Network    Page = "network"
	Calculator Page = "calculator"
)

// Route identifies a page and, optionally, a nested object and setting anchor.
type Route struct {
	Page   Page   `json:"page"`
	Object string `json:"object,omitempty"`
	Anchor string `json:"anchor,omitempty"`
}

type Setting struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description"`
	Route       Route  `json:"route"`
}
type PageInfo struct {
	ID    Page   `json:"id"`
	Label string `json:"label"`
	Icon  string `json:"icon"`
}

var pages = []PageInfo{
	{General, "General", "settings"},
	{Appearance, "Appearance", "appearance"},
	{Shortcut, "Keyboard shortcut", "keyboard"},
	{Browser, "Browser", "browser"},
	{Network, "Network", "network"},
	{Calculator, "Calculator", "calculator"},
}

// Pages returns canonical page metadata in deterministic sidebar order.
func Pages() []PageInfo { return append([]PageInfo(nil), pages...) }

// Settings returns stable metadata for current real setting targets.
func Settings() []Setting {
	return []Setting{
		{
			ID: "login", Label: "Start at login", Description: "Open runix when you sign in",
			Route: Route{Page: General, Anchor: "login"},
		},
		{
			ID: "launcher-layout", Label: "Launcher layout", Description: "Reset the launcher layout",
			Route: Route{Page: General, Anchor: "launcher-layout"},
		},
		{
			ID: "interface-scale", Label: "Interface scale", Description: "Change interface size",
			Route: Route{Page: Appearance, Anchor: "interface-scale"},
		},
		{
			ID: "appearance-mode", Label: "Appearance mode", Description: "Use System, Light or Dark appearance",
			Route: Route{Page: Appearance, Anchor: "appearance-mode"},
		},
		{
			ID: "light-theme", Label: "Light theme", Description: "Choose the saved light theme",
			Route: Route{Page: Appearance, Anchor: "light-theme"},
		},
		{
			ID: "dark-theme", Label: "Dark theme", Description: "Choose the saved dark theme",
			Route: Route{Page: Appearance, Anchor: "dark-theme"},
		},
		{
			ID: "improve-contrast", Label: "Improve contrast", Description: "Adjust text without changing backgrounds",
			Route: Route{Page: Appearance, Anchor: "improve-contrast"},
		},
		{
			ID: "import-theme", Label: "Import theme", Description: "Add original theme JSON to the theme library",
			Route: Route{Page: Appearance, Anchor: "import-theme"},
		},
		{
			ID: "import-source", Label: "Import source", Description: "Choose original JSON or a local JSON file",
			Route: Route{Page: Appearance, Object: "import", Anchor: "import-source"},
		},
		{
			ID: "import-json", Label: "Original JSON", Description: "Paste original theme JSON",
			Route: Route{Page: Appearance, Object: "import", Anchor: "import-json"},
		},
		{
			ID: "import-file", Label: "Local JSON file", Description: "Import a theme from an absolute local path",
			Route: Route{Page: Appearance, Object: "import", Anchor: "import-file"},
		},
		{
			ID: "toggle-shortcut", Label: "Keyboard shortcut",
			Description: "Record and confirm the runix toggle shortcut",
			Route:       Route{Page: Shortcut, Anchor: "toggle-shortcut"},
		},
		{
			ID: "default-browser", Label: "Default browser", Description: "Choose the default browser",
			Route: Route{Page: Browser, Anchor: "default-browser"},
		},
		{
			ID: "proxy-mode", Label: "Proxy mode", Description: "Choose how network traffic uses a proxy",
			Route: Route{Page: Network, Anchor: "proxy-mode"},
		},
		{
			ID: "proxy-configure", Label: "Custom proxy", Description: "Configure the saved custom proxy profile",
			Route: Route{Page: Network, Anchor: "proxy-configure"},
		},
		{
			ID: "proxy-status", Label: "Proxy status", Description: "View proxy save and connection status",
			Route: Route{Page: Network, Anchor: "proxy-status"},
		},
		{
			ID: "rate-updates", Label: "Automatic rate updates", Description: "Set how often rates are refreshed",
			Route: Route{Page: Calculator, Anchor: "rate-updates"},
		},
		{
			ID: "calculator-runtime", Label: "Calculator runtime",
			Description: "Check calculator availability and view runtime setup guidance",
			Route:       Route{Page: Calculator, Anchor: "calculator-runtime"},
		},
		{
			ID: "refresh-rates", Label: "Update exchange rates",
			Description: "Download rates now without changing automatic updates",
			Route:       Route{Page: Calculator, Anchor: "refresh-rates"},
		},
	}
}

var (
	ErrUnknownPage   = errors.New("unknown settings page")
	ErrUnknownTarget = errors.New("unknown settings target")
)

// Resolve accepts canonical routes and the public legacy settings alias.
func Resolve(route Route) (Route, error) {
	if route.Page == "settings" {
		route.Page = General
	}
	known := false
	for _, p := range pages {
		if p.ID == route.Page {
			known = true
			break
		}
	}
	if !known {
		return Route{}, fmt.Errorf("%w: %q", ErrUnknownPage, route.Page)
	}
	if route.Object != "" && (route.Page != Appearance || route.Object != "import") {
		return Route{}, fmt.Errorf("%w: object %q", ErrUnknownTarget, route.Object)
	}
	if route.Anchor != "" {
		for _, setting := range Settings() {
			if setting.Route == route {
				return route, nil
			}
		}
		return Route{}, fmt.Errorf("%w: anchor %q", ErrUnknownTarget, route.Anchor)
	}
	return route, nil
}

type View struct {
	Scroll  float64 `json:"scroll"`
	FocusID string  `json:"focusId,omitempty"`
}
type Entry struct {
	Route Route `json:"route"`
	View  View  `json:"view"`
}

// History stores distinct route entries and per-entry view state.
type History struct {
	entries []Entry
	index   int
}

func NewHistory(initial Route) (*History, error) {
	r, err := Resolve(initial)
	if err != nil {
		return nil, err
	}
	return &History{entries: []Entry{{Route: r}}, index: 0}, nil
}
func (h *History) Entries() []Entry { return append([]Entry(nil), h.entries...) }
func (h *History) Current() Entry   { return h.entries[h.index] }
func (h *History) CanBack() bool    { return h.index > 0 }
func (h *History) CanForward() bool { return h.index+1 < len(h.entries) }
func (h *History) Navigate(route Route) (bool, error) {
	r, err := Resolve(route)
	if err != nil {
		return false, err
	}
	if h.entries[h.index].Route == r {
		return false, nil
	}
	h.entries = append(h.entries[:h.index+1], Entry{Route: r})
	h.index = len(h.entries) - 1
	return true, nil
}
func (h *History) SaveView(view View) { h.entries[h.index].View = view }
func (h *History) Back() bool {
	if !h.CanBack() {
		return false
	}
	h.index--
	return true
}

func (h *History) Forward() bool {
	if !h.CanForward() {
		return false
	}
	h.index++
	return true
}
