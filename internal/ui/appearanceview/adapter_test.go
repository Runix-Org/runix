package appearanceview

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"runix/internal/appearance"
	"runix/internal/datadb"
	"runix/internal/theme"
)

type themeExportSuite struct{ suite.Suite }

func TestThemeExportSuite(t *testing.T) { suite.Run(t, new(themeExportSuite)) }

func (s *themeExportSuite) TestWritesOriginalJSONBytes() {
	path := filepath.Join(s.T().TempDir(), "theme % #é.json")
	original := "{\"version\":1,\"name\":\"source\",\"extra\":true}\n"
	s.Require().NoError(writeOriginal(path, original))
	actual, err := os.ReadFile(path)
	s.Require().NoError(err)
	s.Equal(original, string(actual))
}

func (s *themeExportSuite) TestCreatesMissingDestinationDirectories() {
	root := s.T().TempDir()
	path := filepath.Join(root, "removed", "nested", "theme.json")
	s.Require().NoError(writeOriginal(path, "original JSON"))
	actual, err := os.ReadFile(path)
	s.Require().NoError(err)
	s.Equal("original JSON", string(actual))
	for _, directory := range []string{filepath.Dir(path), filepath.Join(root, "removed")} {
		info, statErr := os.Stat(directory)
		s.Require().NoError(statErr)
		s.Equal(os.FileMode(0o700), info.Mode().Perm())
	}
}

func (s *themeExportSuite) TestRejectsSymlinkTarget() {
	root := s.T().TempDir()
	actualPath := filepath.Join(root, "actual.json")
	linkPath := filepath.Join(root, "link.json")
	s.Require().NoError(os.WriteFile(actualPath, []byte("keep"), 0o600))
	s.Require().NoError(os.Symlink(actualPath, linkPath))
	s.Error(writeOriginal(linkPath, "replace"))
	actual, err := os.ReadFile(actualPath)
	s.Require().NoError(err)
	s.Equal("keep", string(actual))
}

func (s *themeExportSuite) TestRejectsFIFOWithoutBlocking() {
	path := filepath.Join(s.T().TempDir(), "theme.fifo")
	s.Require().NoError(syscall.Mkfifo(path, 0o600))
	done := make(chan error, 1)
	go func() { done <- writeOriginal(path, "theme") }()
	select {
	case err := <-done:
		s.Error(err)
	case <-time.After(time.Second):
		s.FailNow("export to a FIFO blocked")
	}
	info, err := os.Lstat(path)
	s.Require().NoError(err)
	s.True(info.Mode()&os.ModeNamedPipe != 0)
}

func (s *themeExportSuite) TestAppearanceFlipKeepsCachedSlotAndListsLiveEntry() {
	root := s.T().TempDir()
	dataHome, stateHome, configHome := filepath.Join(root, "data"),
		filepath.Join(root, "state"), filepath.Join(root, "config")
	themes := filepath.Join(dataHome, "runix", "themes", "nested")
	s.Require().NoError(os.MkdirAll(themes, 0o700))
	path := filepath.Join(themes, "slot.json")
	original := `{"version":1,"name":"Dark cached theme","appearance":"dark","colors":{` +
		`"background":"#101010","backgroundSecondary":"#202020","text":"#f0f0f0",` +
		`"selection":"#8888ff","loader":"#8888ff","red":"#ff5555","orange":"#ff8855",` +
		`"yellow":"#ffff55","green":"#55ff55","blue":"#5555ff","purple":"#8855ff","magenta":"#ff55ff"}}`
	updated := `{"version":1,"name":"Live light theme","appearance":"light","colors":{` +
		`"background":"#f0f0f0","backgroundSecondary":"#e0e0e0","text":"#101010",` +
		`"selection":"#4444aa","loader":"#4444aa","red":"#aa2222","orange":"#aa5522",` +
		`"yellow":"#777700","green":"#226622","blue":"#2222aa","purple":"#552277","magenta":"#aa2277"}}`
	s.Require().NoError(os.WriteFile(path, []byte(original), 0o600))
	ctx := context.Background()
	data, err := datadb.Open(ctx, datadb.Environment{DataHome: dataHome, Home: root})
	s.Require().NoError(err)
	defer data.Close(ctx)
	prefs := appearance.Preferences{
		Mode: appearance.Dark, LightID: theme.DefaultLightID, DarkID: "user/nested/slot.json",
		BackgroundMode: appearance.OpaqueBackground, BackgroundOpacity: 80,
	}
	encoded, err := json.Marshal(prefs)
	s.Require().NoError(err)
	s.Require().NoError(data.SaveAppearancePreference(ctx, string(encoded)))
	catalog, err := theme.Bundled()
	s.Require().NoError(err)
	state, err := appearance.NewWithData(appearance.Environment{
		ConfigHome: configHome, DataHome: dataHome, StateHome: stateHome, Home: root,
	}, catalog, data)
	s.Require().NoError(err)
	defer state.Close()

	changedFile := filepath.Join(root, "flipped.json")
	s.Require().NoError(os.WriteFile(changedFile, []byte(updated), 0o600))
	s.Require().NoError(os.Rename(changedFile, path))
	id := "user/nested/slot.json"
	deadline := time.Now().Add(4 * time.Second)
	ready := false
	for time.Now().Before(deadline) {
		liveLight := false
		for _, entry := range state.Themes(theme.Light) {
			if entry.ID == id && entry.Name == "Live light theme" {
				liveLight = true
				break
			}
		}
		darkSelected, darkOK := state.Selected(theme.Dark)
		if liveLight && darkOK && darkSelected.ID == id && darkSelected.Name == "Dark cached theme" &&
			state.Snapshot().DarkStatus != "" {
			ready = true
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	s.Require().True(ready, "the flipped live file should appear for light while dark retains its saved copy")
	prefs.LightID = id
	s.Require().NoError(state.SetPreferences(prefs))

	lightSelected, lightOK := state.Selected(theme.Light)
	darkSelected, darkOK := state.Selected(theme.Dark)
	s.Require().True(lightOK)
	s.Require().True(darkOK)
	s.Equal("Live light theme", lightSelected.Name)
	s.Equal("Dark cached theme", darkSelected.Name)
	s.NotEmpty(state.Snapshot().DarkStatus)
	adapter := &Adapter{
		state: state, confirmed: state.Snapshot(),
		lightThemes: themeOptions(state.Themes(theme.Light)), darkThemes: themeOptions(state.Themes(theme.Dark)),
	}
	adapter.refreshThemes()
	payload := adapter.snapshot()
	s.Require().NotNil(payload.LightSelected)
	s.Require().NotNil(payload.DarkSelected)
	s.Equal("Live light theme", payload.LightSelected.Name)
	s.Equal("Dark cached theme", payload.DarkSelected.Name)
	s.NotEmpty(payload.DarkStatus)
	s.Contains(themeIDs(state.Themes(theme.Light)), id)
	s.NotContains(themeIDs(state.Themes(theme.Dark)), id)
}

func themeIDs(entries []theme.Entry) []string {
	ids := make([]string, 0, len(entries))
	for _, entry := range entries {
		ids = append(ids, entry.ID)
	}
	return ids
}
