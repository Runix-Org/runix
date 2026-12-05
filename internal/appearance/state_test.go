package appearance

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/suite"
	"runix/internal/datadb"
	"runix/internal/theme"
	"runix/internal/userthemes"
)

type liveStateSuite struct {
	suite.Suite
	root    string
	env     Environment
	data    *datadb.Store
	catalog *theme.Catalog
	state   *State
}

func TestLiveStateSuite(t *testing.T) { suite.Run(t, new(liveStateSuite)) }

func (s *liveStateSuite) SetupTest() {
	s.root = s.T().TempDir()
	s.env = Environment{
		ConfigHome: filepath.Join(s.root, "config"), DataHome: filepath.Join(s.root, "data"),
		StateHome: filepath.Join(s.root, "state"), Home: s.root,
	}
	var err error
	s.data, err = datadb.Open(context.Background(), datadb.Environment{DataHome: s.env.DataHome, Home: s.env.Home})
	s.Require().NoError(err)
	s.catalog, err = theme.Bundled()
	s.Require().NoError(err)
	s.state, err = NewWithData(s.env, s.catalog, s.data)
	s.Require().NoError(err)
}

func (s *liveStateSuite) TearDownTest() {
	if s.state != nil {
		s.Require().NoError(s.state.Close())
	}
	if s.data != nil {
		s.Require().NoError(s.data.Close(context.Background()))
	}
}

func (s *liveStateSuite) themeJSON(id string, appearance theme.Appearance, background string) string {
	source, ok := s.catalog.Lookup(theme.DefaultLightID)
	if appearance == theme.Dark {
		source, ok = s.catalog.Lookup(theme.DefaultDarkID)
	}
	s.Require().True(ok)
	var value map[string]any
	s.Require().NoError(json.Unmarshal([]byte(source.Original), &value))
	colors, ok := value["colors"].(map[string]any)
	s.Require().True(ok)
	colors["background"] = background
	value["name"] = id
	encoded, err := json.Marshal(value)
	s.Require().NoError(err)
	path := filepath.Join(s.state.Directory(), filepath.FromSlash(id))
	s.Require().NoError(os.MkdirAll(filepath.Dir(path), 0o700))
	s.Require().NoError(os.WriteFile(path, encoded, 0o600))
	return string(encoded)
}

func (s *liveStateSuite) publish() {
	s.state.publishUserCatalog(userthemes.Load(s.state.Directory()))
}

func (s *liveStateSuite) TestSnapshotIsBoundToSelectedIdentity() {
	a := "user/a.json"
	s.themeJSON("a.json", theme.Light, "#112233")
	s.publish()
	p := s.state.Snapshot().Preferences
	p.LightID = a
	s.Require().NoError(s.state.SetPreferences(p))
	s.Require().NoError(os.Remove(filepath.Join(s.state.Directory(), "a.json")))
	s.publish()
	entry, ok := s.state.Selected(theme.Light)
	s.Require().True(ok)
	s.Equal(a, entry.ID)
	p.LightID = "user/missing-b.json"
	s.Require().NoError(s.state.SetPreferences(p))
	_, ok = s.state.Selected(theme.Light)
	s.False(ok, "theme A snapshot must never be returned for selected theme B")
	s.Equal(theme.DefaultDarkID, s.state.Snapshot().ActiveID)
}

func (s *liveStateSuite) TestSameIdentityByteChangesRecomputeRoles() {
	id := "user/live.json"
	first := s.themeJSON("live.json", theme.Light, "#112233")
	s.publish()
	p := s.state.Snapshot().Preferences
	p.Mode, p.LightID = Light, id
	s.Require().NoError(s.state.SetPreferences(p))
	before := s.state.Snapshot().Roles
	second := s.themeJSON("live.json", theme.Light, "#445566")
	s.NotEqual(first, second)
	s.publish()
	after := s.state.Snapshot()
	s.Equal(id, after.ActiveID)
	s.NotEqual(before, after.Roles)
}

func (s *liveStateSuite) TestTransparencyPreferenceDraftPersistenceAndReload() {
	p := s.state.Snapshot().Preferences
	p.Mode, p.LightID = Light, theme.DefaultLightID
	before := s.state.Preview(p)
	p.BackgroundMode, p.BackgroundOpacity = DesktopBackground, 40
	desktop := s.state.Preview(p)
	s.Equal(before.Roles.Surfaces, desktop.Roles.Surfaces,
		"desktop opacity must not replace the theme material with source RGB colors")
	s.Equal(before.Roles.Foregrounds, desktop.Roles.Foregrounds)
	p.BackgroundMode = SimulatedBackground
	draft := s.state.Preview(p)
	s.Equal(before.ActiveID, draft.ActiveID)
	s.NotEqual(before.Roles.Surfaces, draft.Roles.Surfaces)
	s.Equal(OpaqueBackground, s.state.Snapshot().Preferences.BackgroundMode)
	s.Require().NoError(s.data.SaveAppearancePreference(
		context.Background(), `{"future_option":7,"simulated_transparency":false}`,
	))
	s.Require().NoError(s.state.SetPreferences(p))
	after := s.state.Snapshot()
	s.Equal(before.ActiveID, after.ActiveID)
	s.Equal(SimulatedBackground, after.Preferences.BackgroundMode)
	s.NotEqual(before.Roles.Surfaces, after.Roles.Surfaces,
		"same active theme must recompute when background mode changes")
	text, found, err := s.data.LoadAppearancePreference(context.Background())
	s.Require().NoError(err)
	s.True(found)
	var stored map[string]json.RawMessage
	s.Require().NoError(json.Unmarshal([]byte(text), &stored))
	s.NotContains(stored, "simulated_transparency")
	s.Equal(json.RawMessage(`"simulated"`), stored["background_mode"])
	s.Equal(json.RawMessage("7"), stored["future_option"])
	s.Require().NoError(s.state.Close())
	s.state = nil
	reloaded, err := NewWithData(s.env, s.catalog, s.data)
	s.Require().NoError(err)
	s.state = reloaded
	s.Equal(SimulatedBackground, reloaded.Snapshot().Preferences.BackgroundMode)
	s.Equal(after.Roles.Surfaces, reloaded.Snapshot().Roles.Surfaces)
}

func (s *liveStateSuite) TestBackgroundPreferenceDecodingAndBounds() {
	cases := []struct {
		name    string
		raw     string
		mode    BackgroundMode
		wantErr bool
	}{
		{name: "legacy true", raw: `{"simulated_transparency":true}`, mode: SimulatedBackground},
		{name: "legacy false", raw: `{"simulated_transparency":false}`, mode: OpaqueBackground},
		{
			name: "new mode wins", raw: `{"simulated_transparency":true,"background_mode":"desktop"}`,
			mode: DesktopBackground,
		},
		{name: "default", raw: `{}`, mode: OpaqueBackground},
		{name: "invalid mode", raw: `{"background_mode":"unknown"}`, wantErr: true},
		{name: "low opacity", raw: `{"background_opacity":-1}`, wantErr: true},
		{name: "high opacity", raw: `{"background_opacity":101}`, wantErr: true},
	}
	for _, tc := range cases {
		s.Run(tc.name, func() {
			p, err := decodePreferences(json.RawMessage(tc.raw))
			if tc.wantErr {
				s.Error(err)
				return
			}
			s.Require().NoError(err)
			s.Equal(tc.mode, p.BackgroundMode)
			s.Equal(80, p.BackgroundOpacity)
		})
	}
	for _, opacity := range []int{-1, 101} {
		p := s.state.Snapshot().Preferences
		p.BackgroundOpacity = opacity
		s.Error(s.state.SetPreferences(p))
	}
}

func (s *liveStateSuite) TestBothSlotSnapshotsSurviveRestartAndFileRemoval() {
	lightID, darkID := "user/pair/light.json", "user/pair/dark.json"
	light := s.themeJSON("pair/light.json", theme.Light, "#123456")
	dark := s.themeJSON("pair/dark.json", theme.Dark, "#654321")
	s.publish()
	p := s.state.Snapshot().Preferences
	p.LightID, p.DarkID = lightID, darkID
	s.Require().NoError(s.state.SetPreferences(p))
	s.Require().NoError(s.state.Close())
	s.state = nil
	s.Require().NoError(os.RemoveAll(filepath.Join(s.env.DataHome, "runix", "themes", "pair")))
	state, err := NewWithData(s.env, s.catalog, s.data)
	s.Require().NoError(err)
	s.state = state
	lightEntry, ok := state.Selected(theme.Light)
	s.Require().True(ok)
	darkEntry, ok := state.Selected(theme.Dark)
	s.Require().True(ok)
	s.Equal(lightID, lightEntry.ID)
	s.Equal(darkID, darkEntry.ID)
	s.Equal(light, lightEntry.Original)
	s.Equal(dark, darkEntry.Original)
}

func (s *liveStateSuite) TestLegacyImportsAndConfigPreferencesMigrateWithoutLoss() {
	s.Require().NoError(s.state.Close())
	s.state = nil
	entry, ok := s.catalog.Lookup(theme.DefaultLightID)
	s.Require().True(ok)
	content := []byte(entry.Original)
	hash := fmt.Sprintf("%x", sha256.Sum256(content))
	legacyDir := filepath.Join(s.env.ConfigHome, "runix", "themes", "imports")
	s.Require().NoError(os.MkdirAll(legacyDir, 0o700))
	s.Require().NoError(os.WriteFile(filepath.Join(legacyDir, hash+".json"), content, 0o600))
	configPath := filepath.Join(s.env.ConfigHome, "runix", "config.json")
	s.Require().NoError(os.MkdirAll(filepath.Dir(configPath), 0o700))
	config := fmt.Sprintf(
		`{"other":{"keep":true},"appearance":{"mode":"light","light_id":"imports/%s.json",`+
			`"dark_id":%q,"improve_contrast":false,"custom":{"keep":7}}}`, hash, theme.DefaultDarkID)
	s.Require().NoError(os.WriteFile(configPath, []byte(config), 0o600))
	state, err := NewWithData(s.env, s.catalog, s.data)
	s.Require().NoError(err)
	s.state = state
	wantID := "user/imports/" + hash + ".json"
	s.Equal(wantID, state.Snapshot().Preferences.LightID)
	entry, ok = state.Selected(theme.Light)
	s.Require().True(ok)
	s.Equal(wantID, entry.ID)
	text, found, err := s.data.LoadAppearancePreference(context.Background())
	s.Require().NoError(err)
	s.True(found)
	s.Contains(text, `"custom":{"keep":7}`)
	configBytes, err := os.ReadFile(configPath)
	s.Require().NoError(err)
	var remaining map[string]json.RawMessage
	s.Require().NoError(json.Unmarshal(configBytes, &remaining))
	s.NotContains(remaining, "appearance")
	var other map[string]any
	s.Require().NoError(json.Unmarshal(remaining["other"], &other))
	s.Equal(true, other["keep"])
	target := filepath.Join(s.env.DataHome, "runix", "themes", "imports", hash+".json")
	s.FileExists(target)
}

func (s *liveStateSuite) TestUnavailableStateDoesNotBlockDATAChoice() {
	statePath := filepath.Join(s.root, "state-file")
	s.Require().NoError(os.WriteFile(statePath, []byte("not a directory"), 0o600))
	env := s.env
	env.StateHome = statePath
	state, err := NewWithData(env, s.catalog, s.data)
	s.Require().NoError(err)
	s.NotEmpty(state.Snapshot().Error)
	p := state.Snapshot().Preferences
	p.LightID = "user/missing.json"
	s.Require().NoError(state.SetPreferences(p))
	s.Require().NoError(state.Close())
	text, found, err := s.data.LoadAppearancePreference(context.Background())
	s.Require().NoError(err)
	s.True(found)
	s.Contains(text, "user/missing.json")
}

func (s *liveStateSuite) TestPreviewDoesNotChangeCommittedPreferencesOrPersistence() {
	before := s.state.Snapshot()
	storedBefore, foundBefore, err := s.data.LoadAppearancePreference(context.Background())
	s.Require().NoError(err)
	p := before.Preferences
	p.Mode = Light
	p.LightID = theme.DefaultLightID
	p.ImproveContrast = !p.ImproveContrast
	preview := s.state.Preview(p)
	s.Equal(p, preview.Preferences)
	s.Equal(theme.Light, preview.Appearance)
	s.Equal(theme.DefaultLightID, preview.ActiveID)
	s.NotEmpty(preview.Roles.Foregrounds)
	s.Equal(before, s.state.Snapshot(), "preview must not change the confirmed global appearance")
	storedAfter, foundAfter, err := s.data.LoadAppearancePreference(context.Background())
	s.Require().NoError(err)
	s.Equal(foundBefore, foundAfter)
	s.Equal(storedBefore, storedAfter, "preview must not persist draft preferences")
}
