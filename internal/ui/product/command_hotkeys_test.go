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
	s.runSerializedCommand("translate")
}

func (s *commandHotkeySuite) TestNotesSearchHotkeyAcknowledgement() {
	s.runSerializedCommand("notes-search")
}

func (s *commandHotkeySuite) TestNotesCreateHotkeyAcknowledgement() {
	s.runSerializedCommand("notes-create")
}

func (s *commandHotkeySuite) TestNotesOpenLastHotkeyAcknowledgement() {
	s.runSerializedCommand("notes-open-last")
}

func (s *commandHotkeySuite) runSerializedCommand(itemID string) {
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
				a.commandActivated = nil
			}
		})
	defer a.controller.Stop()
	lifecycle.SetBeforeShow(func() { a.controller.VisibilityChanged(true) })
	opened, counted := 0, 0
	active := false
	a.setNavigationHandler(func(destination string, intent launchable.NavigationIntent,
		valid func() bool, complete func(bool),
	) {
		s.Equal(itemID, destination)
		s.Equal(launchable.NavigationRoot, intent)
		if active || !valid() {
			complete(false)
			return
		}
		active = true
		opened++
		visible := qt.NewQVariant8(true)
		window.SetProperty("visible", visible)
		visible.Delete()
		a.controller.VisibilityChanged(true)
		complete(true)
	})
	a.controller.SetSuccessHandler(func(event launchable.Activation) {
		s.Equal(launchable.Identity{ProviderID: "runix", ItemID: itemID}, event.Target.Identity)
		s.Equal(launchable.QueryContext{Navigation: launchable.NavigationRoot}, event.Query)
		counted++
	})
	assignment := hotkeysettings.Assignment{Action: "command", ProviderID: "runix", ItemID: itemID}
	current := true
	valid := func() bool { return current }
	focused := 0
	activate := func(destination string, guard func() bool) {
		s.Equal(itemID, destination)
		s.True(guard())
		focused++
	}
	unavailable, err := launchable.NewRegistry()
	s.Require().NoError(err)
	defer unavailable.Close()
	s.False(a.requestItemHotkey(lifecycle, unavailable, assignment, valid, activate), "missing targets never show")
	s.False(a.requestItemHotkey(lifecycle, registry,
		hotkeysettings.Assignment{Action: "command", ProviderID: "desktop", ItemID: "translate"}, valid, activate))
	current = false
	s.False(a.requestItemHotkey(lifecycle, registry, assignment, valid, activate))
	current = true
	s.True(a.requestItemHotkey(lifecycle, registry, assignment, valid, activate))
	s.False(a.requestItemHotkey(lifecycle, registry, assignment, valid, activate), "no queued duplicate open")
	stage, ticks, cancelledAt := 0, 0, 0
	var visibility []bool
	observeVisibility := func(show bool) { visibility = append(visibility, show) }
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
				s.Zero(focused, "stale commands cannot consume activation context")
				current = true
				stage++
			default:
			}
		case 1:
			if a.requestItemHotkey(lifecycle, registry, assignment, valid, activate) {
				stage++
			}
		case 2:
			select {
			case complete := <-posts:
				complete()
				s.True(window.Property("visible").ToBool())
				s.Equal(1, opened)
				s.Equal(1, counted)
				s.Equal(1, focused, "only the acknowledged destination consumes activation")
				stage++
			default:
			}
		case 3:
			if a.requestItemHotkey(lifecycle, registry, assignment, valid, activate) {
				stage++
			}
		case 4:
			select {
			case complete := <-posts:
				complete()
				s.True(window.Property("visible").ToBool(), "command never toggles the launcher closed")
				s.Equal(1, opened, "already-open command does not create another session")
				s.Equal(1, counted, "only acknowledged opening counts")
				s.Equal(1, focused, "rejected navigation cannot consume activation again")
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
				if a.requestItemHotkey(lifecycle, registry, assignment, valid, activate) {
					current = false
					cancelledAt = ticks
					stage++
				}
			}
		case 7:
			if ticks-cancelledAt >= 5 {
				s.False(window.Property("visible").ToBool(), "removed assignment cannot show the launcher")
				s.Equal(1, counted)
				s.Equal(1, focused)
				stage++
			}
		case 8:
			current = true
			if lifecycle.RequestGuarded("toggle", valid, observeVisibility) {
				current = false
				cancelledAt = ticks
				stage++
			}
		case 9:
			if ticks-cancelledAt >= 5 {
				s.False(window.Property("visible").ToBool(), "retired hotkeys cannot toggle the window")
				s.Empty(visibility, "retired hotkeys cannot consume a focus token")
				current = true
				if lifecycle.RequestGuarded("toggle", valid, observeVisibility) {
					stage++
				}
			}
		case 10:
			if window.Property("visible").ToBool() {
				s.Equal([]bool{true}, visibility)
				if lifecycle.RequestGuarded("toggle", valid, observeVisibility) {
					stage++
				}
			}
		case 11:
			if !window.Property("visible").ToBool() {
				s.Equal([]bool{true, false}, visibility, "hiding cancels rather than consumes activation")
				qt.QCoreApplication_Quit()
			}
		}
	})
	timer.Start(5)
	s.Equal(0, qt.QApplication_Exec())
	s.Equal(11, stage)
}
