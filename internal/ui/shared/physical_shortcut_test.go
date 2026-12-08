package shared_test

import (
	"runtime"
	"testing"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/qml"
	"github.com/stretchr/testify/suite"
	"runix/internal/ui/shared"
	"runix/internal/uitest"
)

type physicalShortcutSuite struct{ suite.Suite }

func TestPhysicalShortcutSuite(t *testing.T) { suite.Run(t, new(physicalShortcutSuite)) }

func (s *physicalShortcutSuite) TestLayoutIndependentCommandsRespectInputOwnership() {
	if runQtTestSubprocess(s.T()) {
		return
	}
	s.T().Setenv("QT_QUICK_BACKEND", "software")
	s.T().Setenv("QT_QUICK_CONTROLS_STYLE", "Basic")
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	app := qt.NewQApplication([]string{"physical-shortcut-test", "-platform", "offscreen"})
	defer app.Delete()
	engine := qml.NewQQmlApplicationEngine()
	appearance, err := uitest.InstallAppearance(s.T(), engine)
	s.Require().NoError(err)
	defer appearance.Delete()
	defer engine.Delete()
	s.Require().NoError(shared.Install(engine))
	engine.LoadData([]byte(`import QtQuick
import QtQuick.Window
import Runix.Input 1.0
Window {
    id: window
    visible: true; width: 400; height: 300
    property bool allowed: true
    property bool reserve: false
    property int toggles: 0
    property int commands: 0
    property int shifted: 0
    property int punctuation: 0
    property int foreign: 0
    readonly property string editorText: editor.text
    readonly property string selection: editor.selectedText
    readonly property bool ready: active && editor.activeFocus
    property bool contextualInputAllowed: allowed
    property string actionContextKey: "one"
    property var rawContextActions: []
    property var actionsPanel: panel
    property var actionHost: runixActionHostComponent.createObject(contentItem, {host: window})
    Item {
        id: panel
        property bool opened: false
        function toggle() { opened = !opened; window.toggles++ }
    }
    TextInput {
        id: editor; focus: true; text: "sample"
        Keys.onShortcutOverride: event => { if (window.reserve) event.accepted = true }
    }
    PhysicalShortcut { sequence: "Ctrl+F"; enabled: window.allowed; onActivated: window.commands++ }
    PhysicalShortcut { sequence: "Ctrl+Shift+P"; onActivated: window.shifted++ }
    PhysicalShortcut { sequence: "Ctrl+,"; onActivated: window.punctuation++ }
    Window {
        visible: false
        PhysicalShortcut { sequence: "Ctrl+F"; onActivated: window.foreign++ }
    }
}`))
	s.Require().Len(engine.RootObjects(), 1)
	root := engine.RootObjects()[0]
	send := func(key int, scan uint, modifiers qt.KeyboardModifier, text string, repeat bool) {
		press := qt.NewQKeyEvent7(qt.QEvent__KeyPress, key, modifiers, scan, 0, 0, text, repeat)
		qt.QCoreApplication_SendEvent(root, press.QEvent)
		press.Delete()
		release := qt.NewQKeyEvent6(qt.QEvent__KeyRelease, key, modifiers, scan, 0, 0, text)
		qt.QCoreApplication_SendEvent(root, release.QEvent)
		release.Delete()
	}
	set := func(name string, value bool) {
		variant := qt.NewQVariant8(value)
		defer variant.Delete()
		s.True(root.SetProperty(name, variant))
	}
	ticks := 0
	completed := false
	timer := qt.NewQTimer2(engine.QObject)
	timer.OnTimeout(func() {
		ticks++
		if !root.Property("ready").ToBool() {
			if ticks > 100 {
				s.Fail("test window did not acquire editor focus")
				qt.QCoreApplication_Quit()
			}
			return
		}
		timer.Stop()
		// XKB AC01 (evdev KEY_A + 8) stays US A in Russian, French and Arabic.
		for _, symbol := range []int{int(qt.Key_A), 0x0424, int(qt.Key_Q), 0x0634} {
			send(symbol, 38, qt.AltModifier, "", false)
		}
		s.Equal(4, root.Property("toggles").ToInt())
		send(0x0424, 38, qt.AltModifier, "", true)
		s.Equal(4, root.Property("toggles").ToInt(), "held Actions must not toggle again")
		// A symbol on a different physical key must not activate US A.
		send(int(qt.Key_A), 24, qt.AltModifier, "", false)
		s.Equal(4, root.Property("toggles").ToInt())
		set("allowed", false)
		send(0x0424, 38, qt.AltModifier, "", false)
		s.Equal(4, root.Property("toggles").ToInt())
		set("allowed", true)
		set("reserve", true)
		send(0x0424, 38, qt.AltModifier, "", false)
		s.Equal(4, root.Property("toggles").ToInt(), "focused control owns ShortcutOverride")
		set("reserve", false)
		send(0x0410, 41, qt.ControlModifier, "", false)
		s.Equal(1, root.Property("commands").ToInt())
		s.Equal(0, root.Property("foreign").ToInt())
		send(0x0417, 33, qt.ControlModifier|qt.ShiftModifier, "", false)
		s.Equal(1, root.Property("shifted").ToInt())
		send(0x0417, 33, qt.ControlModifier, "", false)
		s.Equal(1, root.Property("shifted").ToInt(), "modifiers must match exactly")
		send(0x0411, 59, qt.ControlModifier, "", false)
		s.Equal(1, root.Property("punctuation").ToInt())
		// Preserve normal non-Latin input and Qt's native Select All.
		send(0x0424, 38, qt.NoModifier, "ф", false)
		s.Contains(root.Property("editorText").ToString(), "ф")
		send(int(qt.Key_A), 0, qt.ControlModifier, "", false)
		s.Equal(root.Property("editorText").ToString(), root.Property("selection").ToString())
		// Synthetic Qt events without native codes retain test/accessibility delivery.
		send(int(qt.Key_A), 0, qt.AltModifier, "", false)
		s.Equal(5, root.Property("toggles").ToInt())
		completed = true
		qt.QCoreApplication_Quit()
	})
	timer.Start(10)
	s.Equal(0, qt.QApplication_Exec())
	s.True(completed)
}
