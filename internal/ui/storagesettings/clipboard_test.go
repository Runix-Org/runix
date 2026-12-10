package storagesettings

import (
	"runtime"
	"testing"
	"time"

	qt "github.com/mappu/miqt/qt6"
	"github.com/stretchr/testify/suite"
	"runix/internal/datadb"
)

type clipboardSuite struct{ suite.Suite }

func TestClipboardSuite(t *testing.T) { suite.Run(t, new(clipboardSuite)) }

func (s *clipboardSuite) TestCopyDiagnosticsUsesMeasuredSnapshotWithoutHomeDisclosure() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	app := qt.NewQApplication([]string{"storage-clipboard-test", "-platform", "offscreen"})
	defer app.Delete()
	s.T().Setenv("HOME", s.T().TempDir())
	a := &Adapter{value: state{
		Path: "~/.local/share/runix/db.sqlite", StatsReady: true,
		Stats:       datadb.Snapshot{At: time.Now(), MainBytes: 4096, WALBytes: 1024, SHMBytes: 1024, AutoVacuum: 2},
		Maintenance: "Idle", LastSuccess: "No successful maintenance this session",
	}}
	a.value.Diagnostics = diagnostics(a.value)
	a.dispatch(command{Action: "copy-diagnostics"})
	copied := qt.QGuiApplication_Clipboard().Text()
	s.Equal(a.value.Diagnostics, copied)
	s.Contains(copied, "Physical database size: 5.0 KiB")
	s.Contains(copied, "Database path: ~/.local/share/runix/db.sqlite")
	s.Contains(copied, "Auto-vacuum: INCREMENTAL")
}
