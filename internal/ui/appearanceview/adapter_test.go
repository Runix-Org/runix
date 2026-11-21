package appearanceview

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/qml"
	"github.com/stretchr/testify/suite"
	"runix/internal/notifications"
	"runix/internal/theme"
)

type importFeedbackSuite struct{ suite.Suite }

func TestImportFeedbackSuite(t *testing.T) { suite.Run(t, new(importFeedbackSuite)) }

func (s *importFeedbackSuite) TestValidationIsLocalAndStorageFailureNotifiesOnce() {
	root := s.T().TempDir()
	s.T().Setenv("XDG_CONFIG_HOME", root)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	app := qt.NewQApplication([]string{"import-feedback-test", "-platform", "offscreen"})
	defer app.Delete()
	engine := qml.NewQQmlApplicationEngine()
	adapter, err := Install(engine)
	s.Require().NoError(err)
	defer adapter.Delete()
	defer engine.Delete()
	service := notifications.New()
	defer service.Close()
	adapter.SetNotifications(service)
	s.Empty(service.Snapshot())
	index := adapter.model.Index(0, 0, adapter.root)
	runtime.SetFinalizer(index, nil)
	defer index.Delete()
	command := func(value map[string]string) bool {
		data, marshalErr := json.Marshal(value)
		s.Require().NoError(marshalErr)
		variant := qt.NewQVariant14(string(data))
		defer variant.Delete()
		return adapter.model.SetData(index, variant, commandRole)
	}
	for _, value := range []map[string]string{
		{"op": "validate_json", "json": "{}"},
		{"op": "import_json", "json": "{}"},
		{"op": "validate_path", "path": "relative.json"},
		{"op": "import_file", "path": "relative.json"},
	} {
		s.False(command(value))
		s.True(adapter.importValidation)
		s.NotEmpty(adapter.importStatus)
		s.Empty(service.Snapshot())
		s.Empty(adapter.state.Snapshot().Error)
	}
	catalog, err := theme.Bundled()
	s.Require().NoError(err)
	original, ok := catalog.Lookup(theme.DefaultDarkID)
	s.Require().True(ok)
	s.True(command(map[string]string{"op": "validate_json", "json": original.Original}))
	s.Empty(adapter.importStatus)
	s.False(adapter.importValidation)
	imports := filepath.Join(root, "runix", "themes")
	s.Require().NoError(os.MkdirAll(imports, 0o700))
	s.Require().NoError(os.WriteFile(filepath.Join(imports, "imports"), []byte("blocked"), 0o600))
	s.False(command(map[string]string{"op": "import_json", "json": original.Original}))
	s.False(adapter.importValidation)
	s.Contains(adapter.importStatus, "not saved")
	entries := service.Snapshot()
	s.Require().Len(entries, 1)
	s.Equal("import", entries[0].Group)
	s.Empty(adapter.state.Snapshot().Error)
}
