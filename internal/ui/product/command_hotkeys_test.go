package product

import (
	"context"
	"runtime"
	"testing"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/qml"
	"github.com/stretchr/testify/suite"
	"runix/internal/hotkeysettings"
	"runix/internal/launchable"
	"runix/internal/runixcommands"
	"runix/internal/ui/launcher"
)

type commandHotkeySuite struct{ suite.Suite }

func TestCommandHotkeySuite(t *testing.T) { suite.Run(t, new(commandHotkeySuite)) }

func (s *commandHotkeySuite) TestSerializedShowExactTargetAndAcknowledgedUsage() {
	if runQtTestSubprocess(s.T()) {
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	s.T().Setenv("QT_QUICK_BACKEND", "software")
	app := qt.NewQApplication([]string{"command-hotkey-test", "-platform", "offscreen"})
	defer app.Delete()
	engine := qml.NewQQmlApplicationEngine()
	defer engine.Delete()
	lifecycle, err := launcher.Install(engine, false, true)
	s.Require().NoError(err)
	defer lifecycle.Stop()
	engine.LoadData([]byte(`import QtQuick
Window {
    id: window
    visible: false
    Component.onCompleted: launcher.window = window
}`))
	s.Require().Len(engine.RootObjects(), 1)
	window := engine.RootObjects()[0]
	registry, err := launchable.NewRegistry(runixcommands.NewProvider())
	s.Require().NoError(err)
	defer registry.Close()
	published := make(chan struct{}, 1)
	s.Require().NoError(registry.Start(context.Background(), func(launchable.Update) {
		select {
		case published <- struct{}{}:
		default:
		}
	}))
	<-published
	posts := make(chan func(), 4)
	a := &launchAdapter{}
	a.controller = launchable.NewLaunchController(registry.Execute, func(callback func()) { posts <- callback },
		func(outcome launchable.LaunchOutcome) {
			a.value.Busy = outcome.State.Busy
			if !outcome.State.Busy {
				a.commandGuard = nil
			}
		})
	defer a.controller.Stop()
	lifecycle.SetBeforeShow(func() { a.controller.VisibilityChanged(true) })
	opened, counted := 0, 0
	active := false
	a.setNavigationHandler(func(destination string) bool {
		s.Equal("translate", destination)
		if active {
			return false
		}
		active = true
		opened++
		return true
	})
	a.controller.SetSuccessHandler(func(event launchable.Activation) {
		s.Equal(launchable.Identity{ProviderID: "runix", ItemID: "translate"}, event.Target.Identity)
		s.Equal(launchable.QueryContext{}, event.Query)
		counted++
	})
	assignment := hotkeysettings.Assignment{Action: "command", ProviderID: "runix", ItemID: "translate"}
	current := true
	valid := func() bool { return current }
	unavailable, err := launchable.NewRegistry()
	s.Require().NoError(err)
	defer unavailable.Close()
	s.False(a.requestCommandHotkey(lifecycle, unavailable, assignment, valid), "missing targets never show or redirect")
	s.False(a.requestCommandHotkey(lifecycle, registry,
		hotkeysettings.Assignment{Action: "command", ProviderID: "desktop", ItemID: "translate"}, valid))
	current = false
	s.False(a.requestCommandHotkey(lifecycle, registry, assignment, valid))
	current = true
	s.True(a.requestCommandHotkey(lifecycle, registry, assignment, valid))
	s.False(a.requestCommandHotkey(lifecycle, registry, assignment, valid), "no queued duplicate open")
	stage, ticks, cancelledAt := 0, 0, 0
	timer := qt.NewQTimer2(engine.QObject)
	timer.OnTimeout(func() {
		ticks++
		if ticks > 200 {
			s.Fail("command activation did not settle", "stage %d", stage)
			qt.QCoreApplication_Quit()
			return
		}
		switch stage {
		case 0:
			select {
			case complete := <-posts:
				current = false
				complete()
				s.Zero(opened, "removed assignment cannot navigate after submission")
				s.Zero(counted)
				current = true
				stage++
			default:
			}
		case 1:
			if a.requestCommandHotkey(lifecycle, registry, assignment, valid) {
				stage++
			}
		case 2:
			select {
			case complete := <-posts:
				complete()
				s.True(window.Property("visible").ToBool())
				s.Equal(1, opened)
				s.Equal(1, counted)
				stage++
			default:
			}
		case 3:
			if a.requestCommandHotkey(lifecycle, registry, assignment, valid) {
				stage++
			}
		case 4:
			select {
			case complete := <-posts:
				complete()
				s.True(window.Property("visible").ToBool(), "command never toggles the launcher closed")
				s.Equal(1, opened, "already-open command does not create another session")
				s.Equal(1, counted, "only acknowledged opening counts")
				stage++
			default:
			}
		case 5:
			if lifecycle.Request("hide") {
				stage++
			}
		case 6:
			if !window.Property("visible").ToBool() {
				a.controller.VisibilityChanged(false)
				if a.requestCommandHotkey(lifecycle, registry, assignment, valid) {
					current = false
					cancelledAt = ticks
					stage++
				}
			}
		case 7:
			if ticks-cancelledAt >= 5 {
				s.False(window.Property("visible").ToBool(), "removed assignment cannot show the launcher")
				s.Equal(1, counted)
				qt.QCoreApplication_Quit()
			}
		}
	})
	timer.Start(5)
	s.Equal(0, qt.QApplication_Exec())
	s.Equal(7, stage)
}
