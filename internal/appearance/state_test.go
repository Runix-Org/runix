package appearance

import (
	"context"
	"encoding/json"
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
		DataHome: filepath.Join(s.root, "data"), StateHome: filepath.Join(s.root, "state"), Home: s.root,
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

func (s *liveStateSuite) TestOpacityChangesRecomputeRoles() {
	p := s.state.Snapshot().Preferences
	before := s.state.Snapshot()
	p.BackgroundOpacity = 50
	after := s.state.Preview(p)
	s.NotEqual(before.Roles.Surfaces, after.Roles.Surfaces)
	s.Equal(before.Roles.Surfaces.Selected, after.Roles.Surfaces.Selected)
	s.NotEqual(before.Roles.Surfaces.RootStops[0].R, after.Roles.Surfaces.RootStops[0].R)
}

func (s *liveStateSuite) TestTransparencyPreferenceDraftPersistenceAndReload() {
	p := s.state.Snapshot().Preferences
	p.Mode, p.LightID = Light, theme.DefaultLightID
	before := s.state.Preview(p)
	p.BackgroundMode, p.BackgroundOpacity = DesktopBackground, 40
	desktop := s.state.Preview(p)
	s.NotEqual(before.Roles.Surfaces, desktop.Roles.Surfaces)
	p.BackgroundMode = SimulatedBackground
	draft := s.state.Preview(p)
	s.Equal(before.ActiveID, draft.ActiveID)
	s.NotEqual(before.Roles.Surfaces, draft.Roles.Surfaces)
	s.Equal(SimulatedBackground, s.state.Snapshot().Preferences.BackgroundMode)
	s.Require().NoError(s.data.SaveAppearancePreference(
		context.Background(), `{"future_option":7,"custom_setting":false}`,
	))
	s.Require().NoError(s.state.SetPreferences(p))
	after := s.state.Snapshot()
	text, found, err := s.data.LoadAppearancePreference(context.Background())
	s.Require().NoError(err)
	s.True(found)
	var stored map[string]json.RawMessage
	s.Require().NoError(json.Unmarshal([]byte(text), &stored))
	s.Contains(stored, "custom_setting")
	s.Equal(json.RawMessage(`"simulated"`), stored["background_mode"])
	s.Equal(json.RawMessage("40"), stored["background_opacity"])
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
		name, raw string
		mode      BackgroundMode
		opacity   int
		wantErr   bool
	}{
		{name: "default", raw: `{}`, mode: SimulatedBackground, opacity: 100},
		{
			name: "legacy opaque ignores persisted opacity",
			raw:  `{"background_opacity":27,"background_mode":"opaque"}`,
			mode: SimulatedBackground, opacity: 100,
		},
		{
			name: "legacy opaque independent of field order",
			raw:  `{"background_mode":"opaque","background_opacity":27}`,
			mode: SimulatedBackground, opacity: 100,
		},
		{name: "legacy opacity only", raw: `{"background_opacity":27}`, mode: SimulatedBackground, opacity: 27},
		{
			name: "old explicit desktop default", raw: `{"background_mode":"desktop"}`,
			mode: DesktopBackground, opacity: 80,
		},
		{name: "invalid mode", raw: `{"background_mode":"unknown"}`, wantErr: true},
		{name: "invalid opaque opacity", raw: `{"background_mode":"opaque","background_opacity":101}`, wantErr: true},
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
			s.Equal(tc.opacity, p.BackgroundOpacity)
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
