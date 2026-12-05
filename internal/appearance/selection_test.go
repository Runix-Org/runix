package appearance

import (
	"os"
	"path/filepath"

	"runix/internal/theme"
)

func (s *liveStateSuite) TestAppearanceChangeKeepsIndependentSlotCopiesAndLiveChoice() {
	const id = "user/shared.json"
	dark := s.themeJSON("shared.json", theme.Dark, "#182020")
	s.publish()
	preferences := s.state.Snapshot().Preferences
	preferences.Mode, preferences.DarkID = Dark, id
	s.Require().NoError(s.state.SetPreferences(preferences))
	light := s.themeJSON("shared.json", theme.Light, "#E2EEDD")
	s.publish()
	found := false
	for _, entry := range s.state.Themes(theme.Light) {
		if entry.ID == id {
			found = true
			s.Equal(light, entry.Original)
		}
	}
	s.True(found, "the valid light file must remain available, not be overwritten by the dark cache")
	entry, ok := s.state.Selected(theme.Dark)
	s.Require().True(ok)
	s.Equal(dark, entry.Original)
	s.Equal(id, s.state.Snapshot().ActiveID)
	s.NotEmpty(s.state.Snapshot().DarkStatus)
	s.Empty(s.state.Snapshot().LightStatus)
	preferences.LightID, preferences.Mode = id, Light
	s.Require().NoError(s.state.SetPreferences(preferences))
	entry, ok = s.state.Selected(theme.Light)
	s.Require().True(ok)
	s.Equal(light, entry.Original)
	s.NotEmpty(s.state.Snapshot().DarkStatus, "the inactive dark slot must still explain its saved copy")
	s.Require().NoError(s.state.Close())
	s.state = nil
	state, err := NewWithData(s.env, s.catalog, s.data)
	s.Require().NoError(err)
	s.state = state
	entry, ok = state.Selected(theme.Dark)
	s.Require().True(ok)
	s.Equal(dark, entry.Original)
	s.Require().NoError(os.Remove(filepath.Join(state.Directory(), "shared.json")))
	s.publish()
	problems := state.Problems()
	s.Require().Len(problems, 1, "one missing path shared by both slots must be listed once")
	s.Equal("shared.json", problems[0].Path)
	for _, appearance := range []theme.Appearance{theme.Light, theme.Dark} {
		entry, ok = state.Selected(appearance)
		s.Require().True(ok)
		if appearance == theme.Light {
			s.Equal(light, entry.Original)
		} else {
			s.Equal(dark, entry.Original)
		}
	}
	s.NotEmpty(state.Snapshot().LightStatus)
	s.NotEmpty(state.Snapshot().DarkStatus)
}
