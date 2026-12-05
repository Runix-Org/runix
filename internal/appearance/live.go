package appearance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"runix/internal/datadb"
	"runix/internal/preferences"
	"runix/internal/theme"
	"runix/internal/usage"
	"runix/internal/userthemes"
)

// Environment contains the XDG homes used by appearance persistence.
type Environment struct {
	ConfigHome string
	DataHome   string
	StateHome  string
	Home       string
}

// Problem describes one theme file or catalog failure.
type Problem struct {
	Path    string
	Message string
}

// NewWithEnvironment opens standalone DATA and STATE owners. Product code should use NewWithData.
func NewWithEnvironment(env Environment, catalog *theme.Catalog) (*State, error) {
	data, err := datadb.Open(context.Background(), datadb.Environment{DataHome: env.DataHome, Home: env.Home})
	if err != nil {
		return nil, err
	}
	state, err := NewWithData(env, catalog, data)
	if err != nil {
		_ = data.Close(context.Background())
		return nil, err
	}
	state.ownsData = true
	return state, nil
}

// NewWithData borrows the shared DATA owner and owns its appearance STATE connection.
func NewWithData(env Environment, catalog *theme.Catalog, data *datadb.Store) (*State, error) {
	if data == nil {
		return nil, errors.New("appearance needs an open DATA store")
	}
	history, historyErr := usage.Open(context.Background(), usage.Environment{StateHome: env.StateHome, Home: env.Home})
	state := &State{
		data: data, history: history, catalog: catalog, prefs: defaults(), scheme: UnknownScheme,
		changes: make(chan struct{}, 1), cache: make(map[theme.Appearance]theme.Entry),
		root: themesDirectory(env), baseCatalog: catalog,
	}
	if historyErr != nil {
		state.err = fmt.Sprintf("STATE theme snapshots are unavailable: %v", historyErr)
	}
	if directoryErr := state.EnsureDirectory(); directoryErr != nil {
		state.err = fmt.Sprintf("Theme directory is unavailable: %v", directoryErr)
	}
	configHome := env.ConfigHome
	if !filepath.IsAbs(configHome) {
		configHome = filepath.Join(env.Home, ".config")
	}
	mappings, migrationErr := migrateLegacyImports(configHome, state.root)
	state.legacyIDs = mappings
	if migrationErr != nil {
		state.err = migrationErr.Error()
	}
	if err := state.loadPreferences(env); err != nil {
		if history != nil {
			_ = history.Close(context.Background())
		}
		return nil, err
	}
	if history != nil {
		if err := state.loadSnapshots(); err != nil {
			state.err = fmt.Sprintf("STATE theme snapshots are unavailable: %v", err)
			_ = history.Close(context.Background())
			state.history = nil
		}
	}
	initial := userthemes.Load(state.root)
	state.problems = convertProblems(initial.Problems)
	state.mergeCatalog(initial.Catalog)
	state.refreshSelectedSnapshots()
	state.recompute()
	state.watcher = userthemes.Watch(state.root, state.publishUserCatalog)
	return state, nil
}

func themesDirectory(env Environment) string {
	base := env.DataHome
	if !filepath.IsAbs(base) {
		base = filepath.Join(env.Home, ".local", "share")
	}
	return filepath.Join(base, "runix", "themes")
}

func (s *State) loadPreferences(env Environment) error {
	text, found, err := s.data.LoadAppearancePreference(context.Background())
	if err != nil {
		return fmt.Errorf("load appearance preferences: %w", err)
	}
	if found {
		p, migrated, changed, decodeErr := remapPreferences(json.RawMessage(text), s.legacyIDs)
		if decodeErr != nil {
			return fmt.Errorf("load appearance preferences: %w", decodeErr)
		}
		if changed {
			if saveErr := s.data.SaveAppearancePreference(context.Background(), string(migrated)); saveErr != nil {
				return fmt.Errorf("migrate saved theme identities: %w", saveErr)
			}
		}
		s.prefs = p
		return nil
	}
	configHome := env.ConfigHome
	if !filepath.IsAbs(configHome) {
		configHome = filepath.Join(env.Home, ".config")
	}
	legacy := preferences.New(configHome)
	values, err := legacy.Read()
	if err != nil {
		return fmt.Errorf("read old appearance preferences: %w", err)
	}
	raw, ok := values["appearance"]
	if !ok {
		return nil
	}
	p, migrated, _, err := remapPreferences(raw, s.legacyIDs)
	if err != nil {
		return fmt.Errorf("read old appearance preferences: %w", err)
	}
	if err := s.data.SaveAppearancePreference(context.Background(), string(migrated)); err != nil {
		return fmt.Errorf("migrate appearance preferences to DATA: %w", err)
	}
	// Remove only the migrated key after DATA commits. Other and unknown CONFIG keys survive.
	if err := legacy.Update(func(values map[string]json.RawMessage) error {
		delete(values, "appearance")
		return nil
	}); err != nil {
		s.err = fmt.Sprintf(
			"appearance settings were saved, but old settings could not be removed from CONFIG: %v", err)
	}
	s.prefs = p
	return nil
}

func remapPreferences(raw json.RawMessage, mappings map[string]string) (Preferences, []byte, bool, error) {
	p, err := decodePreferences(raw)
	if err != nil {
		return Preferences{}, nil, false, err
	}
	var values map[string]json.RawMessage
	if unmarshalErr := json.Unmarshal(raw, &values); unmarshalErr != nil || values == nil {
		return Preferences{}, nil, false, errors.New("appearance preferences must be a JSON object")
	}
	changed := false
	for _, slot := range []*string{&p.LightID, &p.DarkID} {
		if mapped, ok := mappings[*slot]; ok {
			*slot = mapped
			changed = true
		}
	}
	if changed {
		values["light_id"], _ = json.Marshal(p.LightID)
		values["dark_id"], _ = json.Marshal(p.DarkID)
	}
	encoded, err := json.Marshal(values)
	return p, encoded, changed, err
}

func decodePreferenceBytes(data []byte) (Preferences, error) {
	var raw json.RawMessage = data
	return decodePreferences(raw)
}

func (s *State) loadSnapshots() error {
	values, err := s.history.LoadAppearanceSnapshots(context.Background())
	if err != nil {
		return fmt.Errorf("load appearance snapshots: %w", err)
	}
	for _, appearance := range []theme.Appearance{theme.Light, theme.Dark} {
		id := selectedID(s.prefs, appearance)
		snapshot := values[string(appearance)]
		if snapshot.ThemeID != id || snapshot.OriginalJSON == "" {
			continue
		}
		parsed, parseErr := theme.Parse([]byte(snapshot.OriginalJSON))
		if parseErr == nil && parsed.Appearance == appearance {
			s.cache[appearance] = theme.Entry{ID: id, Theme: parsed}
		}
	}
	return nil
}

func selectedID(p Preferences, appearance theme.Appearance) string {
	if appearance == theme.Light {
		return p.LightID
	}
	return p.DarkID
}

func (s *State) mergeCatalog(user *theme.Catalog) {
	if user != nil {
		s.userCatalog = user
	}
	sources := make(map[string][]byte)
	if s.baseCatalog != nil {
		for _, entry := range s.baseCatalog.List("") {
			sources[entry.ID] = []byte(entry.Original)
		}
	}
	if s.userCatalog != nil {
		for _, entry := range s.userCatalog.List("") {
			sources[entry.ID] = []byte(entry.Original)
		}
	}
	if merged, err := theme.NewCatalog(sources); err == nil {
		s.catalog = merged
	} else {
		s.err = fmt.Sprintf("load theme catalog: %v", err)
	}
}

func convertProblems(problems []userthemes.Problem) []Problem {
	out := make([]Problem, 0, len(problems))
	for _, problem := range problems {
		out = append(out, Problem{Path: problem.Path, Message: problem.Err.Error()})
	}
	return out
}

func (s *State) publishUserCatalog(snapshot userthemes.Snapshot) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.problems = convertProblems(snapshot.Problems)
	s.mergeCatalog(snapshot.Catalog)
	s.refreshSelectedSnapshots()
	s.recompute()
	select {
	case s.changes <- struct{}{}:
	default:
	}
}

func (s *State) refreshSelectedSnapshots() {
	changed := make(map[string]usage.AppearanceSnapshot)
	for _, appearance := range []theme.Appearance{theme.Light, theme.Dark} {
		id := selectedID(s.prefs, appearance)
		if s.catalog == nil {
			continue
		}
		entry, ok := s.catalog.Lookup(id)
		if !ok || entry.Appearance != appearance {
			continue
		}
		cached := s.cache[appearance]
		if cached.ID != id || cached.Original != entry.Original {
			s.cache[appearance] = entry
			changed[string(appearance)] = usage.AppearanceSnapshot{ThemeID: id, OriginalJSON: entry.Original}
		}
	}
	if len(changed) != 0 && s.history != nil {
		if err := s.history.SaveAppearanceSnapshots(context.Background(), changed); err != nil {
			s.err = fmt.Sprintf("save appearance snapshot: %v", err)
		}
	}
}

// Changes returns a coalesced signal after catalog or problem updates.
func (s *State) Changes() <-chan struct{} { return s.changes }

// Directory returns the user theme directory.
func (s *State) Directory() string { return s.root }

// EnsureDirectory restores the user theme directory without accepting a symlink in its place.
func (s *State) EnsureDirectory() error { return ensureRealDirectory(s.root) }

// Problems returns the current file diagnostics.
func (s *State) Problems() []Problem {
	s.mu.Lock()
	defer s.mu.Unlock()
	problems := append([]Problem(nil), s.problems...)
	for _, appearance := range []theme.Appearance{theme.Light, theme.Dark} {
		id := selectedID(s.prefs, appearance)
		status := s.selectionStatus(appearance)
		if !strings.HasPrefix(id, "user/") || status == "" {
			continue
		}
		path := strings.TrimPrefix(id, "user/")
		reported := false
		for _, problem := range problems {
			if problem.Path == path {
				reported = true
				break
			}
		}
		if !reported {
			problems = append(problems, Problem{Path: path, Message: status})
		}
	}
	return problems
}

// Selected returns the selected valid theme or its last-good STATE snapshot, without fallback substitution.
func (s *State) Selected(appearance theme.Appearance) (theme.Entry, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.selected(appearance)
}

func (s *State) selected(appearance theme.Appearance) (theme.Entry, bool) {
	return s.selectedFor(s.prefs, appearance)
}

func (s *State) selectedFor(p Preferences, appearance theme.Appearance) (theme.Entry, bool) {
	id := selectedID(p, appearance)
	if s.catalog != nil {
		if entry, ok := s.catalog.Lookup(id); ok && entry.Appearance == appearance {
			return entry, true
		}
	}
	cached := s.cache[appearance]
	return cached, cached.ID == id && cached.Appearance == appearance
}

func (s *State) selectionStatus(appearance theme.Appearance) string {
	return s.selectionStatusFor(s.prefs, appearance)
}

func (s *State) selectionStatusFor(p Preferences, appearance theme.Appearance) string {
	id := selectedID(p, appearance)
	entry, present := theme.Entry{}, false
	if s.catalog != nil {
		entry, present = s.catalog.Lookup(id)
	}
	if present && entry.Appearance == appearance {
		return ""
	}
	reason := fmt.Sprintf("Selected theme %q is unavailable", id)
	if present {
		reason = fmt.Sprintf("Selected theme %q now uses %s appearance", id, entry.Appearance)
	}
	if _, ok := s.selectedFor(p, appearance); ok {
		return reason + "; using its saved copy."
	}
	return reason + "; using a built-in theme."
}

// SelectedTheme returns the selected identity when it belongs to the requested slot.
func (s *State) SelectedTheme(slot theme.Appearance, id string) (theme.Entry, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.prefs
	switch slot {
	case theme.Light:
		p.LightID = id
	case theme.Dark:
		p.DarkID = id
	default:
		return theme.Entry{}, false
	}
	return s.selectedFor(p, slot)
}

// Close stops the watcher and closes owned STATE storage.
func (s *State) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	watcher := s.watcher
	history := s.history
	ownsData := s.ownsData
	data := s.data
	s.mu.Unlock()
	if watcher != nil {
		watcher.Close()
	}
	var errs []error
	if history != nil {
		errs = append(errs, history.Close(context.Background()))
	}
	if ownsData && data != nil {
		errs = append(errs, data.Close(context.Background()))
	}
	return errors.Join(errs...)
}

func (s *State) savePreferences(p Preferences) error {
	text, found, err := s.data.LoadAppearancePreference(context.Background())
	if err != nil {
		return err
	}
	values := make(map[string]json.RawMessage)
	if found {
		if _, decodeErr := decodePreferenceBytes([]byte(text)); decodeErr != nil {
			return decodeErr
		}
		if unmarshalErr := json.Unmarshal([]byte(text), &values); unmarshalErr != nil || values == nil {
			return errors.New("appearance preferences must be a JSON object")
		}
	}
	updated, err := json.Marshal(p)
	if err != nil {
		return err
	}
	var known map[string]json.RawMessage
	if unmarshalErr := json.Unmarshal(updated, &known); unmarshalErr != nil {
		return unmarshalErr
	}
	delete(values, "simulated_transparency")
	for key, value := range known {
		values[key] = value
	}
	encoded, err := json.Marshal(values)
	if err != nil {
		return err
	}
	if err := s.data.SaveAppearancePreference(context.Background(), string(encoded)); err != nil {
		return err
	}
	s.prefs = p
	s.mergeCatalog(s.userCatalog)
	s.refreshSelectedSnapshots()
	return nil
}
