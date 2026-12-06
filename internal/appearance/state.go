package appearance

import (
	"encoding/json"
	"fmt"
	"sync"

	"runix/internal/datadb"
	"runix/internal/theme"
	"runix/internal/usage"
	"runix/internal/userthemes"
)

type Mode string

const (
	System Mode = "system"
	Light  Mode = "light"
	Dark   Mode = "dark"
)

type Scheme string

const (
	UnknownScheme Scheme = "unknown"
	LightScheme   Scheme = "light"
	DarkScheme    Scheme = "dark"
)

type BackgroundMode string

const (
	SimulatedBackground BackgroundMode = "simulated"
	DesktopBackground   BackgroundMode = "desktop"
)

type Preferences struct {
	Mode              Mode           `json:"mode"`
	LightID           string         `json:"light_id"`
	DarkID            string         `json:"dark_id"`
	ImproveContrast   bool           `json:"improve_contrast"`
	BackgroundMode    BackgroundMode `json:"background_mode"`
	BackgroundOpacity int            `json:"background_opacity"`
}
type Snapshot struct {
	Preferences    Preferences
	Scheme         Scheme
	ActiveID       string
	Name           string
	Appearance     theme.Appearance
	FallbackReason string
	LightStatus    string
	DarkStatus     string
	Error          string
	Roles          theme.Roles
}
type State struct {
	mu          sync.Mutex
	root        string
	catalog     *theme.Catalog
	baseCatalog *theme.Catalog
	userCatalog *theme.Catalog
	prefs       Preferences
	scheme      Scheme
	err         string
	snapshot    Snapshot

	data           *datadb.Store
	history        *usage.Store
	watcher        *userthemes.Watcher
	changes        chan struct{}
	problems       []Problem
	cache          map[theme.Appearance]theme.Entry
	activeOriginal string
	closed         bool
	ownsData       bool
}

func defaults() Preferences {
	return Preferences{
		Mode: System, LightID: theme.DefaultLightID, DarkID: theme.DefaultDarkID,
		BackgroundMode: SimulatedBackground, BackgroundOpacity: 100,
	}
}

// Themes returns catalog entries matching the declared appearance.
func (s *State) Themes(appearance theme.Appearance) []theme.Entry {
	s.mu.Lock()
	catalog := s.catalog
	s.mu.Unlock()
	if catalog == nil {
		return nil
	}
	return catalog.List(appearance)
}

func validMode(m Mode) bool { return m == System || m == Light || m == Dark }

func validBackgroundMode(mode BackgroundMode) bool {
	return mode == SimulatedBackground || mode == DesktopBackground
}

func decodePreferences(raw json.RawMessage) (Preferences, error) {
	var values map[string]json.RawMessage
	if err := json.Unmarshal(raw, &values); err != nil || values == nil {
		return Preferences{}, fmt.Errorf("appearance preferences must be a JSON object")
	}
	p := defaults()
	for key, target := range map[string]any{
		"mode": &p.Mode, "light_id": &p.LightID, "dark_id": &p.DarkID,
		"improve_contrast": &p.ImproveContrast,
	} {
		if value, ok := values[key]; ok {
			if string(value) == "null" {
				return Preferences{}, fmt.Errorf("invalid %s appearance preference", key)
			}
			if err := json.Unmarshal(value, target); err != nil {
				return Preferences{}, fmt.Errorf("decode %s appearance preference: %w", key, err)
			}
		}
	}
	_, hasMode := values["background_mode"]
	_, hasOpacity := values["background_opacity"]
	if value, ok := values["background_opacity"]; ok {
		if string(value) == "null" || json.Unmarshal(value, &p.BackgroundOpacity) != nil {
			return Preferences{}, fmt.Errorf("invalid background_opacity appearance preference")
		}
	}
	if p.BackgroundOpacity < 0 || p.BackgroundOpacity > 100 {
		return Preferences{}, fmt.Errorf("background opacity must be between 0 and 100")
	}
	if value, ok := values["background_mode"]; ok {
		if string(value) == "null" || json.Unmarshal(value, &p.BackgroundMode) != nil {
			return Preferences{}, fmt.Errorf("invalid background_mode appearance preference")
		}
	}
	if p.BackgroundMode == "opaque" {
		p.BackgroundMode, p.BackgroundOpacity = SimulatedBackground, 100
	} else if !hasMode && hasOpacity {
		p.BackgroundMode = SimulatedBackground
	} else if !hasMode && !hasOpacity {
		p.BackgroundMode, p.BackgroundOpacity = SimulatedBackground, 100
	} else if hasMode && !hasOpacity &&
		(p.BackgroundMode == DesktopBackground || p.BackgroundMode == SimulatedBackground) {
		p.BackgroundOpacity = 80
	}
	if !validMode(p.Mode) {
		return Preferences{}, fmt.Errorf("unsupported appearance mode %q", p.Mode)
	}
	if !validBackgroundMode(p.BackgroundMode) {
		return Preferences{}, fmt.Errorf("unsupported background mode %q", p.BackgroundMode)
	}
	return p, nil
}

func (s *State) Snapshot() Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	snapshot := s.snapshot
	snapshot.Roles.Foregrounds = append([]theme.Foreground(nil), snapshot.Roles.Foregrounds...)
	for i := range snapshot.Roles.Foregrounds {
		snapshot.Roles.Foregrounds[i].Contexts = append([]theme.Context(nil), snapshot.Roles.Foregrounds[i].Contexts...)
	}
	return snapshot
}

func (s *State) SetPreferences(p Preferences) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !validMode(p.Mode) {
		err := fmt.Errorf("unsupported appearance mode %q", p.Mode)
		s.err = err.Error()
		s.recompute()
		return err
	}
	if !validBackgroundMode(p.BackgroundMode) {
		return fmt.Errorf("unsupported background mode %q", p.BackgroundMode)
	}
	if p.BackgroundOpacity < 0 || p.BackgroundOpacity > 100 {
		return fmt.Errorf("background opacity must be between 0 and 100")
	}
	if s.data == nil {
		return fmt.Errorf("appearance DATA storage is unavailable")
	}
	if err := s.savePreferences(p); err != nil {
		s.err = err.Error()
		s.recompute()
		return err
	}
	s.recompute()
	return nil
}

func (s *State) SetScheme(scheme Scheme) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if scheme != LightScheme && scheme != DarkScheme {
		scheme = UnknownScheme
	}
	s.scheme = scheme
	s.recompute()
}

func (s *State) recompute() {
	s.snapshot, s.activeOriginal = s.derive(s.prefs, s.snapshot, s.activeOriginal)
}

// Preview derives an unsaved appearance without changing committed preferences or storage.
func (s *State) Preview(p Preferences) Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	snapshot, _ := s.derive(p, s.snapshot, s.activeOriginal)
	snapshot.Roles.Foregrounds = append([]theme.Foreground(nil), snapshot.Roles.Foregrounds...)
	for i := range snapshot.Roles.Foregrounds {
		snapshot.Roles.Foregrounds[i].Contexts = append([]theme.Context(nil), snapshot.Roles.Foregrounds[i].Contexts...)
	}
	return snapshot
}

func (s *State) derive(p Preferences, previous Snapshot, previousOriginal string) (Snapshot, string) {
	appearance := theme.Dark
	if p.Mode == Light || p.Mode == System && s.scheme == LightScheme {
		appearance = theme.Light
	}
	id := p.DarkID
	if appearance == theme.Light {
		id = p.LightID
	}
	lightStatus, darkStatus := s.selectionStatusFor(p, theme.Light), s.selectionStatusFor(p, theme.Dark)
	reason := darkStatus
	if appearance == theme.Light {
		reason = lightStatus
	}
	entry, ok := s.selectedFor(p, appearance)
	if !ok {
		id = theme.DefaultDarkID
		if appearance == theme.Light {
			id = theme.DefaultLightID
		}
		if s.catalog != nil {
			entry, ok = s.catalog.Lookup(id)
		}
	}
	if p.Mode == System && s.scheme == UnknownScheme {
		if reason != "" {
			reason += "; "
		}
		reason += "system appearance is unknown; using selected dark theme"
	}
	original := ""
	if ok {
		original = entry.Original
	}
	roles := previous.Roles
	if previous.ActiveID != id || previousOriginal != original || roles.ImproveContrast != p.ImproveContrast ||
		roles.Surfaces.SimulatedTransparency != (p.BackgroundMode == SimulatedBackground) ||
		previous.Preferences.BackgroundOpacity != p.BackgroundOpacity {
		roles = theme.Roles{}
		if ok {
			roles = theme.Derive(entry.Colors, entry.Appearance, p.ImproveContrast,
				p.BackgroundMode == SimulatedBackground, p.BackgroundOpacity)
		}
	}
	name := ""
	if ok {
		name = entry.Name
	} else {
		reason = "default theme is unavailable"
	}
	return Snapshot{
		Preferences: p, Scheme: s.scheme, ActiveID: id, Name: name, Appearance: appearance,
		FallbackReason: reason, LightStatus: lightStatus, DarkStatus: darkStatus, Error: s.err, Roles: roles,
	}, original
}
