package product

import (
	"runtime"
	"testing"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/qml"
	"github.com/stretchr/testify/suite"
	"runix/internal/ui/appearanceview"
	"runix/internal/ui/shared"
)

type inputSuite struct{ suite.Suite }

func TestInputSuite(t *testing.T) { suite.Run(t, new(inputSuite)) }

func (s *inputSuite) TestHeldEscapeClosesOnlyDeepestNativePopup() {
	if runQtTestSubprocess(s.T()) {
		return
	}
	s.T().Setenv("XDG_CONFIG_HOME", s.T().TempDir())
	s.T().Setenv("QT_QUICK_BACKEND", "software")
	s.T().Setenv("QT_QUICK_CONTROLS_STYLE", "Basic")
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	app := qt.NewQApplication([]string{"input-test", "-platform", "offscreen"})
	defer app.Delete()
	stopInput := installInputGuard(app)
	defer stopInput()
	engine := qml.NewQQmlApplicationEngine()
	appearance, err := appearanceview.Install(engine)
	s.Require().NoError(err)
	defer appearance.Delete()
	defer engine.Delete()
	s.Require().NoError(shared.Install(engine))
	engine.LoadData([]byte(`import QtQuick
import QtQuick.Controls
ApplicationWindow {
    id: window
    visible: true; width: 400; height: 300
    property var outer: null
    property var inner: null
    readonly property int popupDepth: (outer && outer.visible ? 1 : 0) + (inner && inner.visible ? 1 : 0)
    readonly property string popupState: JSON.stringify({window: visible, outer: !!outer,
        outerVisible: !!outer && outer.visible, inner: !!inner, innerVisible: !!inner && inner.visible})
    property int exits: 0
    readonly property Item transientFallbackFocus: editor.item
    Loader {
        id: editor
        x: 16; y: 16; width: 240
        sourceComponent: runixTextFieldComponent
    }
    Component.onCompleted: {
        contentItem.Keys.priority = Keys.AfterItem
        contentItem.Keys.shortcutOverride.connect(function(event) {
            if (event.key === Qt.Key_Escape) event.accepted = true
        })
        contentItem.Keys.pressed.connect(function(event) {
            if (event.key !== Qt.Key_Escape) return
            event.accepted = true
            if (!event.isAutoRepeat) exits++
        })
    }
    Timer {
        interval: 10; running: !window.inner; repeat: true
        onTriggered: {
            if (!window.outer) {
                editor.item.forceActiveFocus()
                window.outer = runixPopupComponent.createObject(window.contentItem,
                    {parent: window.Overlay.overlay, width: 240, height: 180, modalScrim: true})
                window.outer.open()
                return
            }
            if (!window.outer.visible) return
            window.inner = runixPopupComponent.createObject(window.outer.contentItem,
                {parent: window.Overlay.overlay, width: 180, height: 100})
            window.inner.open()
        }
    }
}`))
	s.Require().Len(engine.RootObjects(), 1)
	root := engine.RootObjects()[0]
	send := func(repeat bool) {
		for _, kind := range []qt.QEvent__Type{qt.QEvent__KeyPress, qt.QEvent__KeyRelease} {
			event := qt.NewQKeyEvent4(kind, int(qt.Key_Escape), qt.NoModifier, "", repeat)
			qt.QCoreApplication_SendEvent(root, event.QEvent)
			event.Delete()
		}
	}
	stage, ticks := 0, 0
	timer := qt.NewQTimer2(engine.QObject)
	timer.OnTimeout(func() {
		ticks++
		if ticks > 100 {
			s.Failf("nested popup input did not settle", "stage %d, %s", stage, root.Property("popupState").ToString())
			qt.QCoreApplication_Quit()
			return
		}
		switch stage {
		case 0:
			if root.Property("popupDepth").ToInt() != 2 {
				return
			}
			send(false)
		case 1:
			s.Equal(1, root.Property("popupDepth").ToInt(), "one Escape closes only the nested popup")
			send(true)
		case 2:
			s.Equal(1, root.Property("popupDepth").ToInt(), "repeat cannot close the surviving parent")
			s.Zero(root.Property("exits").ToInt(), "popup input cannot exit the underlying screen")
			send(false)
		case 3:
			s.Zero(root.Property("popupDepth").ToInt(), "the next physical Escape closes the parent")
			s.Zero(root.Property("exits").ToInt(), "parent closure cannot also exit the screen")
			send(true)
		case 4:
			s.Zero(root.Property("exits").ToInt(), "held Escape cannot exit after the final popup")
			send(false)
		case 5:
			s.Equal(1, root.Property("exits").ToInt(), "a fresh physical Escape reaches the screen")
			qt.QCoreApplication_Quit()
		}
		stage++
	})
	timer.Start(10)
	s.Equal(0, qt.QApplication_Exec())
	s.Equal(6, stage)
}
