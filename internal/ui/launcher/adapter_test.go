package launcher

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/qml"
	"github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"
)

type adapterSuite struct{ suite.Suite }

func TestAdapterSuite(t *testing.T) { suite.Run(t, new(adapterSuite)) }

func (s *adapterSuite) TestPrepareShowFailureKeepsWindowHiddenThenSuccessfulPreparationShows() {
	if runQtTestSubprocess(s.T()) {
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	s.T().Setenv("QT_QUICK_BACKEND", "software")
	app := qt.NewQApplication([]string{"launcher-test", "-platform", "offscreen"})
	defer app.Delete()
	engine := qml.NewQQmlApplicationEngine()
	defer engine.Delete()
	adapter, err := Install(engine, false, true)
	s.Require().NoError(err)
	defer adapter.Stop()
	engine.LoadData([]byte(`import QtQuick
Window {
    width: 100; height: 100
    visible: false
    Component.onCompleted: launcher.window = this
}`))
	s.Require().Len(engine.RootObjects(), 1)
	window := engine.RootObjects()[0]
	visible := func() bool {
		value := window.Property("visible")
		runtime.SetFinalizer(value, nil)
		defer value.Delete()
		return value.ToBool()
	}
	prepareFailure := errors.New("prepare failed")
	var calls atomic.Int32
	entered := make(chan struct{}, 1)
	release := make(chan error, 1)
	completed := make(chan error, 1)
	adapter.SetPrepareShow(func(ctx context.Context) error {
		calls.Add(1)
		entered <- struct{}{}
		select {
		case err := <-release:
			return err
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	request := func(command string) {
		go func() { completed <- adapter.Handle(s.T().Context(), command) }()
	}
	stage := 0
	deadline := time.Now().Add(3 * time.Second)
	timer := qt.NewQTimer2(engine.QObject)
	timer.OnTimeout(func() {
		if time.Now().After(deadline) {
			s.Fail("launcher preparation timed out", "stage %d", stage)
			qt.QCoreApplication_Quit()
			return
		}
		switch stage {
		case 0:
			request("show")
			stage++
		case 1, 3:
			select {
			case <-entered:
				s.False(visible(), "preparation must complete before mapping")
				if stage == 1 {
					release <- prepareFailure
				} else {
					release <- nil
				}
				stage++
			default:
			}
		case 2, 4, 5, 6:
			select {
			case operationError := <-completed:
				if stage == 2 {
					s.ErrorIs(operationError, prepareFailure)
					s.False(visible(), "failed preparation must leave the window hidden")
					request("show")
				} else {
					s.NoError(operationError)
					s.Equal(int32(2), calls.Load(), "visible show and hide must not prepare")
					s.Equal(stage != 6, visible())
					switch stage {
					case 4:
						request("show")
					case 5:
						request("hide")
					default:
						qt.QCoreApplication_Quit()
					}
				}
				stage++
			default:
			}
		}
	})
	timer.Start(5)
	s.Equal(0, qt.QApplication_Exec())
	s.Equal(7, stage)
}

func runQtTestSubprocess(t *testing.T) bool {
	t.Helper()
	const childEnv = "RUNIX_LAUNCHER_QT_TEST"
	if os.Getenv(childEnv) == t.Name() {
		return false
	}
	executable, err := os.Executable()
	require.NoError(t, err)
	pattern := "^" + strings.ReplaceAll(regexp.QuoteMeta(t.Name()), "/", "$"+string(os.PathSeparator)+"^") + "$"
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, executable, "-test.run="+pattern, "-test.timeout=10s", "-test.v")
	command.Env = append(os.Environ(), childEnv+"="+t.Name())
	output, err := command.CombinedOutput()
	require.NoError(t, err, "%s", output)
	t.Log(strings.TrimSpace(string(output)))
	return true
}
