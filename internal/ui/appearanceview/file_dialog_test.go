package appearanceview

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/qml"
	"github.com/stretchr/testify/suite"
	"runix/internal/appearance"
	"runix/internal/datadb"
	"runix/internal/theme"
)

type exportDialogSuite struct{ suite.Suite }

func TestExportDialogSuite(t *testing.T) { suite.Run(t, new(exportDialogSuite)) }

func (s *exportDialogSuite) TestDeletedDirectoryAndFreshThemeSelection() {
	const childEnv = "RUNIX_EXPORT_DIALOG_TEST"
	if os.Getenv(childEnv) == "" {
		executable, err := os.Executable()
		s.Require().NoError(err)
		ctx, cancel := context.WithTimeout(s.T().Context(), 15*time.Second)
		defer cancel()
		command := exec.CommandContext(ctx, executable, "-test.run=^TestExportDialogSuite$", "-test.timeout=10s")
		command.Env = append(os.Environ(), childEnv+"=1")
		output, err := command.CombinedOutput()
		s.Require().NoError(err, "%s", output)
		return
	}

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	root := s.T().TempDir()
	for _, name := range []string{"CONFIG", "DATA", "STATE", "CACHE"} {
		s.T().Setenv("XDG_"+name+"_HOME", filepath.Join(root, name))
	}
	s.T().Setenv("QT_QUICK_BACKEND", "software")
	app := qt.NewQApplication([]string{"export-dialog-test", "-platform", "offscreen"})
	defer app.Delete()
	engine := qml.NewQQmlApplicationEngine()
	data, err := datadb.Open(s.T().Context(), datadb.Environment{DataHome: filepath.Join(root, "DATA"), Home: root})
	s.Require().NoError(err)
	defer data.Close(s.T().Context())
	catalog, err := theme.Bundled()
	s.Require().NoError(err)
	a, err := Install(engine, appearance.Environment{
		ConfigHome: filepath.Join(root, "CONFIG"), DataHome: filepath.Join(root, "DATA"),
		StateHome: filepath.Join(root, "STATE"), Home: root,
	}, catalog, data)
	s.Require().NoError(err)
	defer a.Delete()
	defer engine.Delete()

	s.Require().NoError(os.RemoveAll(a.directory))
	s.Require().True(a.openExportDialog(theme.Light, ""))
	s.waitFor(func() bool { return a.exportDialogVisible })
	lightPath := filepath.Join(a.directory, filepath.Base(theme.DefaultLightID))
	s.Equal([]string{lightPath}, a.exportDialog.SelectedFiles())
	info, err := os.Stat(a.directory)
	s.Require().NoError(err)
	s.Equal(os.FileMode(0o700), info.Mode().Perm())
	a.exportDialog.Accept()
	s.waitFor(func() bool { return !a.mutationBusy && !a.exportDialogVisible })
	s.Require().True(a.operationSuccess, a.operationError)
	selected, ok := a.state.Selected(theme.Light)
	s.Require().True(ok)
	original, err := os.ReadFile(lightPath)
	s.Require().NoError(err)
	s.Equal(selected.Original, string(original))

	s.Require().NoError(os.RemoveAll(a.directory))
	s.Require().True(a.openExportDialog(theme.Dark, ""))
	s.waitFor(func() bool { return a.exportDialogVisible })
	darkPath := filepath.Join(a.directory, filepath.Base(theme.DefaultDarkID))
	s.NotEqual(lightPath, darkPath)
	s.Equal([]string{darkPath}, a.exportDialog.SelectedFiles())
	marker := filepath.Join(a.directory, "visible.json")
	s.Require().NoError(os.WriteFile(marker, []byte("{}"), 0o600))
	model := dialogFileModel(a.exportDialog.QObject)
	s.Require().NotNil(model)
	s.waitFor(func() bool {
		index := model.IndexWithPath(marker)
		runtime.SetFinalizer(index, nil)
		defer index.Delete()
		return index.IsValid()
	})
	index := model.IndexWithPath(lightPath)
	runtime.SetFinalizer(index, nil)
	s.False(index.IsValid(), "a deleted export must not remain in the file list")
	index.Delete()

	// Delete the destination after the picker opened, before its accepted result reaches the worker.
	s.Require().NoError(os.RemoveAll(a.directory))
	a.exportDialog.Hide()
	a.finishExportDialog(int(qt.QDialog__Accepted))
	s.waitFor(func() bool { return !a.mutationBusy })
	s.Require().True(a.operationSuccess, a.operationError)
	selected, ok = a.state.Selected(theme.Dark)
	s.Require().True(ok)
	original, err = os.ReadFile(darkPath)
	s.Require().NoError(err)
	s.Equal(selected.Original, string(original))

	lightThemes := a.state.Themes(theme.Light)
	var draftID string
	for _, entry := range lightThemes {
		if entry.ID != a.confirmed.Preferences.LightID {
			draftID = entry.ID
			break
		}
	}
	s.Require().NotEmpty(draftID)
	s.Require().True(a.openExportDialog(theme.Light, draftID))
	s.waitFor(func() bool { return a.exportDialogVisible })
	draftPath := filepath.Join(a.directory, filepath.Base(draftID))
	s.Equal([]string{draftPath}, a.exportDialog.SelectedFiles())
	a.exportDialog.Accept()
	s.waitFor(func() bool { return !a.mutationBusy && !a.exportDialogVisible })
	s.Require().True(a.operationSuccess, a.operationError)
	draftTheme, ok := a.state.SelectedTheme(theme.Light, draftID)
	s.Require().True(ok)
	draftContents, err := os.ReadFile(draftPath)
	s.Require().NoError(err)
	s.Equal(draftTheme.Original, string(draftContents))
	// Restoring the managed directory must not follow a replacement symlink.
	s.Require().NoError(os.RemoveAll(a.directory))
	s.Require().NoError(os.Symlink(s.T().TempDir(), a.directory))
	s.Require().True(a.openExportDialog(theme.Light, ""))
	s.waitFor(func() bool { return !a.mutationBusy })
	s.False(a.exportDialogVisible)
	s.False(a.operationSuccess)
	s.Contains(a.operationError, "refusing unsafe theme directory")
}

func (s *exportDialogSuite) waitFor(ready func() bool) {
	s.T().Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		qt.QCoreApplication_ProcessEvents()
		if ready() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	s.Require().True(ready(), "Qt operation did not complete")
}

func dialogFileModel(object *qt.QObject) *qt.QFileSystemModel {
	if object.Inherits("QFileSystemModel") {
		return qt.UnsafeNewQFileSystemModel(object.UnsafePointer())
	}
	for _, child := range object.Children() {
		if model := dialogFileModel(child); model != nil {
			return model
		}
	}
	return nil
}
