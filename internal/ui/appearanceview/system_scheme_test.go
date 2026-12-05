package appearanceview

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/suite"
	"runix/internal/appearance"
	"runix/internal/theme"
)

type systemSchemeSuite struct{ suite.Suite }

func TestSystemSchemeSuite(t *testing.T) { suite.Run(t, new(systemSchemeSuite)) }

func (s *systemSchemeSuite) TestSystemSourcesAndExplicitModesKeepSelectedSlots() {
	root := s.T().TempDir()
	catalog, err := theme.Bundled()
	s.Require().NoError(err)
	state, err := appearance.NewWithEnvironment(appearance.Environment{
		ConfigHome: filepath.Join(root, "config"), DataHome: filepath.Join(root, "data"),
		StateHome: filepath.Join(root, "state"), Home: root,
	}, catalog)
	s.Require().NoError(err)
	defer state.Close()
	prefs := state.Snapshot().Preferences
	prefs.LightID = "ikupenov/sonoma-light.json"
	prefs.DarkID = state.Themes(theme.Dark)[0].ID
	cases := []struct {
		name       string
		mode       appearance.Mode
		qt, portal appearance.Scheme
		want       theme.Appearance
		fallback   bool
	}{
		{"portal light", appearance.System, appearance.UnknownScheme, appearance.LightScheme, theme.Light, false},
		{"portal dark", appearance.System, appearance.UnknownScheme, appearance.DarkScheme, theme.Dark, false},
		{"Qt light wins", appearance.System, appearance.LightScheme, appearance.DarkScheme, theme.Light, false},
		{"Qt dark wins", appearance.System, appearance.DarkScheme, appearance.LightScheme, theme.Dark, false},
		{"no preference", appearance.System, appearance.UnknownScheme, appearance.UnknownScheme, theme.Dark, true},
		{"explicit light", appearance.Light, appearance.UnknownScheme, appearance.UnknownScheme, theme.Light, false},
		{"explicit dark", appearance.Dark, appearance.UnknownScheme, appearance.LightScheme, theme.Dark, false},
	}
	for _, tc := range cases {
		s.Run(tc.name, func() {
			prefs.Mode = tc.mode
			s.Require().NoError(state.SetPreferences(prefs))
			a := &Adapter{state: state, qtScheme: tc.qt, portalScheme: tc.portal}
			a.applySystemScheme()
			snapshot := a.confirmed
			s.Equal(tc.want, snapshot.Appearance)
			wantID := prefs.DarkID
			if tc.want == theme.Light {
				wantID = prefs.LightID
			}
			s.Equal(wantID, snapshot.ActiveID)
			s.Equal(prefs, snapshot.Preferences, "system detection must not rewrite either selected slot or the mode")
			if tc.fallback {
				s.Contains(snapshot.FallbackReason, "system appearance is unknown")
			} else {
				s.Empty(snapshot.FallbackReason)
			}
		})
	}
}
