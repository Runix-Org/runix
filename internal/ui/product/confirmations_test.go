package product

import (
	"context"
	"runtime"
	"testing"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/qml"
	"github.com/stretchr/testify/suite"
	"runix/internal/confirmation"
	"runix/internal/ui/appearanceview"
	"runix/internal/ui/shared"
)

type confirmationSuite struct{ suite.Suite }

func TestConfirmationSuite(t *testing.T) { suite.Run(t, new(confirmationSuite)) }

func (s *confirmationSuite) TestFocusedDecisionsOpeningReleaseAndReplacement() {
	if runQtTestSubprocess(s.T()) {
		return
	}
	s.T().Setenv("XDG_CONFIG_HOME", s.T().TempDir())
	s.T().Setenv("QT_QUICK_BACKEND", "software")
	s.T().Setenv("QT_QUICK_CONTROLS_STYLE", "Basic")
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	app := qt.NewQApplication([]string{"confirmation-test", "-platform", "offscreen"})
	defer app.Delete()
	engine := qml.NewQQmlApplicationEngine()
	appearance, err := appearanceview.Install(engine)
	s.Require().NoError(err)
	defer appearance.Delete()
	defer engine.Delete()
	s.Require().NoError(shared.Install(engine))
	service := confirmation.New()
	defer service.Close()
	adapter, err := installConfirmations(app, engine, service)
	s.Require().NoError(err)
	defer adapter.stopPresentation()
	engine.LoadData([]byte(`import QtQuick
import QtQuick.Controls
ApplicationWindow {
    id: window
    width: 480; height: 360; visible: true
    readonly property bool cancelFocused: dialog.item && dialog.item.cancelControl.activeFocus
    readonly property bool confirmFocused: dialog.item && dialog.item.confirmControl.activeFocus
    readonly property bool dialogActive: dialog.item && dialog.item.active
    readonly property bool popupOpened: dialog.item && dialog.item.popup.opened
    readonly property bool cancelFocusVisible: dialog.item && dialog.item.cancelControl.visualFocus
    readonly property bool confirmFocusVisible: dialog.item && dialog.item.confirmControl.visualFocus
    readonly property bool decisionControlsVisible: dialog.item
        && (dialog.item.cancelControl.visible || dialog.item.confirmControl.visible)
    readonly property bool decisionHitAreas: dialog.item && dialog.item.cancelControl
        && dialog.item.confirmControl && dialog.item.cancelControl.width > 0 && dialog.item.confirmControl.width > 0
    readonly property bool bodyFits: dialog.item && dialog.item.popup.contentItem.children[0].contentHeight
        <= dialog.item.popup.contentItem.children[0].height
        && !dialog.item.popup.contentItem.children[0].ScrollBar.vertical.visible
    readonly property bool buttonsAtRight: dialog.item && Math.abs(dialog.item.confirmControl.mapToItem(
        dialog.item.popup.contentItem, dialog.item.confirmControl.width, 0).x
        - dialog.item.popup.contentItem.width) < 1
    // Collect dynamic content while closed and open, including between replacement requests.
    Timer { interval: 10; running: true; repeat: true; onTriggered: gc() }
    Repeater {
        id: bridge; model: confirmationState
        delegate: Item {
            readonly property var info: JSON.parse(model.snapshot)
            onInfoChanged: {
                if (!dialog.item) return
                if (info.active) dialog.item.present(info)
                else dialog.item.dismiss()
            }
            function decide(id, outcome) {
                model.command = JSON.stringify({action: "resolve", id: id, outcome: outcome})
            }
            Component.onCompleted: {
                model.command = JSON.stringify({action: "availability", visible: true, allowed: true})
            }
        }
    }
    Loader {
        id: dialog; sourceComponent: runixConfirmationDialogComponent
        onLoaded: {
            item.hostWindow = window
            item.reducedMotion = false
            item.decided.connect(function(id, outcome) { bridge.itemAt(0).decide(id, outcome) })
        }
    }
}`))
	s.Require().Len(engine.RootObjects(), 1)
	root := engine.RootObjects()[0]
	var ticket confirmation.Ticket
	request := confirmation.Request{
		Source: "test-owner", Kind: confirmation.Warning, Title: "Discard changes?",
		Message: "Your shortcut changes will be lost.", CancelLabel: "Keep editing", ConfirmLabel: "Discard Changes",
		InitialAction: confirmation.ConfirmAction,
	}
	send := func(kind qt.QEvent__Type, key qt.Key, modifiers qt.KeyboardModifier) {
		event := qt.NewQKeyEvent(kind, int(key), modifiers)
		qt.QCoreApplication_SendEvent(root, event.QEvent)
		event.Delete()
	}
	key := func(code qt.Key, modifiers qt.KeyboardModifier) {
		send(qt.QEvent__KeyPress, code, modifiers)
		send(qt.QEvent__KeyRelease, code, modifiers)
	}
	submit := func() {
		ticket, err = service.Submit(context.Background(), request)
		s.NoError(err)
		adapter.refresh()
	}
	outcome := func(expected confirmation.Outcome) {
		select {
		case actual := <-ticket.Result:
			s.Equal(expected, actual)
		default:
			s.Fail("a terminal decision did not reach its owner")
		}
	}
	stage, ticks := 0, 0
	timer := qt.NewQTimer2(engine.QObject)
	timer.OnTimeout(func() {
		ticks++
		if ticks > 100 {
			s.Failf("confirmation did not settle", "stage %d", stage)
			qt.QCoreApplication_Quit()
			return
		}
		switch stage {
		case 0:
			s.False(root.Property("decisionControlsVisible").ToBool(),
				"decisions must be hidden before any request")
			submit()
		case 1:
			if !root.Property("popupOpened").ToBool() || !root.Property("cancelFocused").ToBool() {
				return
			}
			s.True(root.Property("cancelFocusVisible").ToBool(),
				"safe initial focus remains visible after the enter transition")
			s.True(root.Property("decisionControlsVisible").ToBool(), "an open dialog must show its decisions")
			s.True(root.Property("decisionHitAreas").ToBool(), "both decisions need nonzero pointer hit areas")
			s.True(root.Property("bodyFits").ToBool(), "short confirmation must not scroll")
			s.True(root.Property("buttonsAtRight").ToBool(), "decision group must align right")
			key(qt.Key_Right, qt.NoModifier)
			s.True(root.Property("confirmFocused").ToBool(), "Right focuses the action without accepting")
			key(qt.Key_Left, qt.NoModifier)
			s.True(root.Property("cancelFocused").ToBool(), "Left returns to the safe action")
			key(qt.Key_Tab, qt.NoModifier)
		case 2:
			s.True(root.Property("confirmFocused").ToBool(), "Tab remains within the dialog")
			key(qt.Key_Backtab, qt.ShiftModifier)
		case 3:
			s.True(root.Property("cancelFocused").ToBool(), "Shift+Tab returns to Cancel")
			key(qt.Key_Return, qt.NoModifier)
			outcome(confirmation.Cancelled)
			s.False(adapter.presenter.Resolve(ticket.ID, confirmation.Confirmed), "duplicate input cannot authorize")
			request.Kind = confirmation.Default
			submit()
		case 4:
			if !root.Property("popupOpened").ToBool() || !root.Property("confirmFocused").ToBool() {
				return
			}
			s.True(root.Property("confirmFocusVisible").ToBool(),
				"default action focus remains visible after the enter transition")
			key(qt.Key_Space, qt.NoModifier)
			outcome(confirmation.Confirmed)
		case 5:
			if root.Property("dialogActive").ToBool() {
				return
			}
			s.False(root.Property("decisionControlsVisible").ToBool(),
				"confirmed decisions must leave the host scene")
			send(qt.QEvent__KeyPress, qt.Key_Escape, qt.NoModifier)
			submit()
		case 6:
			if !root.Property("confirmFocused").ToBool() {
				return
			}
			send(qt.QEvent__KeyRelease, qt.Key_Escape, qt.NoModifier)
			select {
			case <-ticket.Result:
				s.Fail("opening key release resolved a new request")
			default:
			}
			key(qt.Key_Escape, qt.NoModifier)
			outcome(confirmation.Cancelled)
		case 7:
			ctx, cancel := context.WithCancel(context.Background())
			ticket, err = service.Submit(ctx, request)
			s.NoError(err)
			adapter.refresh()
			cancel()
			adapter.refresh()
			outcome(confirmation.Dismissed)
			request.Kind = confirmation.Destructive
			submit()
		case 8:
			if !root.Property("cancelFocused").ToBool() {
				return
			}
			key(qt.Key_Return, qt.NoModifier)
			outcome(confirmation.Cancelled)
		case 9:
			if root.Property("dialogActive").ToBool() {
				return
			}
			s.False(root.Property("decisionControlsVisible").ToBool(),
				"cancelled decisions must leave the host scene")
			timer.Stop()
			qt.QCoreApplication_Quit()
		}
		stage++
	})
	timer.Start(30)
	s.Equal(0, qt.QApplication_Exec())
	s.Equal(10, stage)
}
