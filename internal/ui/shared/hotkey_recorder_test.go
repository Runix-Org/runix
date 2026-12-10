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

type HotkeyRecorderSuite struct{ suite.Suite }

func TestHotkeyRecorderSuite(t *testing.T) { suite.Run(t, new(HotkeyRecorderSuite)) }

func (s *HotkeyRecorderSuite) TestPopupLifecycleAndLiteralPlusKeycap() {
	s.T().Setenv("XDG_CONFIG_HOME", s.T().TempDir())
	s.T().Setenv("QT_QUICK_BACKEND", "software")
	s.T().Setenv("QT_QUICK_CONTROLS_STYLE", "Basic")
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	app := qt.NewQApplication([]string{"hotkey-recorder-test", "-platform", "offscreen"})
	defer app.Delete()
	engine := qml.NewQQmlApplicationEngine()
	appearance, err := uitest.InstallAppearance(s.T(), engine)
	s.Require().NoError(err)
	defer appearance.Delete()
	defer engine.Delete()
	s.Require().NoError(shared.Install(engine))
	engine.LoadData([]byte(`import QtQuick
import QtQuick.Controls
ApplicationWindow {
    id: window
    visible: true
    width: 220
    height: 180
    property string outcome: "pending"
    property int stage: 0
    property int cancellations: 0
    Item { id: focusTarget; objectName: "invoking-focus"; width: 40; height: 30; focus: true }
    Loader {
        id: keys
        x: 8; y: 40; width: 80
        sourceComponent: runixKeycapsComponent
        onLoaded: { item.text = "Super + +"; item.width = 80 }
    }
    Loader {
        id: singleKeys
        x: 8; y: 80
        sourceComponent: runixKeycapsComponent
        onLoaded: item.text = "Ctrl"
    }
    Loader {
        id: naturalKeys
        x: 8; y: 110
        sourceComponent: runixKeycapsComponent
        onLoaded: item.text = "Ctrl + Alt + Shift + K"
    }
    property var recorder: runixHotkeyRecorderComponent.createObject(window, {
        "label": "Super + +",
		"phase": "checking",
		"title": "Change shortcut",
		"itemTitle": "Launch Calculator",
		"error": "Registration failed. Cancel and check the desktop shortcut settings. ".repeat(12)
    })
    function finish(result) { outcome = result; Qt.quit() }
    function findControl(item, name) {
        if (item.objectName === name) return item
        for (const child of item.children || []) {
            const found = findControl(child, name)
            if (found) return found
        }
        return null
    }
    Connections {
        target: window.recorder
        function onCancelled() { window.cancellations++ }
    }
    Timer {
        interval: 60
        repeat: true
        running: true
        onTriggered: {
            switch (window.stage++) {
            case 0:
                if (!keys.item || keys.item.keyTokens().length !== 2 || keys.item.keyTokens()[1] !== "+") {
                    window.finish("literal plus key was lost"); return
                }
                if (keys.item.Accessible.name !== "Super + +" || keys.item.width > 80 || keys.item.height <= 0) {
                    window.finish("keycap accessible label or constrained geometry is invalid"); return
                }
                if (!naturalKeys.item || !singleKeys.item ||
                    Math.abs(naturalKeys.height - singleKeys.height) > 0.1) {
                    window.finish("unconstrained keycaps wrapped despite available row width"); return
                }
                if (window.recorder.width > window.width - 32) {
                    window.finish("recorder exceeded its narrow parent"); return
                }
                focusTarget.forceActiveFocus()
                window.recorder.open()
                break
            case 1:
                if (!window.recorder.visible || window.cancellations !== 0) {
                    window.finish("opening the recorder caused dismissal"); return
                }
                if (!window.activeFocusItem || window.activeFocusItem.objectName !== "recorder-cancel") {
                    window.finish("opening did not focus the recorder Cancel button"); return
                }
				if (window.recorder.phase !== "checking" ||
					findControl(window.recorder.contentItem, "recorder-confirm").enabled) {
					window.finish("Confirm was enabled before shortcut checking finished"); return
				}
				window.recorder.phase = "ready"
				if (!window.recorder.visible || window.recorder.phase !== "ready" ||
					window.recorder.title !== "Change shortcut" || window.recorder.itemTitle !== "Launch Calculator") {
					window.finish("explicit confirmation or item title is missing"); return
				}
                for (const name of ["recorder-cancel", "recorder-confirm"]) {
                    const control = findControl(window.recorder.contentItem, name)
                    if (!control || !control.enabled) {
                        window.finish("recorder action is unavailable"); return
                    }
                    const point = control.mapToItem(window.contentItem, 0, 0)
                    if (point.x < 0 || point.y < 0 || point.x + control.width > window.width ||
                            point.y + control.height > window.height) {
                        window.finish("recorder action is outside the constrained viewport"); return
                    }
                }
                const events = Qt.createQmlObject('import QtTest; TestEvent {}', window.contentItem)
                events.keyClick(Qt.Key_Tab, Qt.NoModifier, 0)
                if (window.activeFocusItem.objectName !== "recorder-confirm") {
                    window.finish("Tab did not reach the recorder Confirm button"); return
                }
                events.keyClick(Qt.Key_Tab, Qt.NoModifier, 0)
                if (window.activeFocusItem.objectName !== "recorder-cancel") {
                    window.finish("Tab escaped the recorder buttons"); return
                }
                events.keyClick(Qt.Key_Tab, Qt.ShiftModifier, 0)
                if (window.activeFocusItem.objectName !== "recorder-confirm") {
                    window.finish("Shift+Tab escaped the recorder buttons"); return
                }
                window.recorder.close()
                break
            case 2:
                if (window.recorder.visible || window.cancellations !== 1) {
                    window.finish("native user close did not emit exactly one cancellation"); return
                }
                if (window.activeFocusItem !== focusTarget) {
                    window.finish("closing did not restore invoking focus"); return
                }
                window.recorder.open()
                break
            case 3:
                if (!window.recorder.visible || window.cancellations !== 1) {
                    window.finish("reopening recorder changed cancellation state"); return
                }
                window.recorder.dismiss()
                break
            case 4:
                if (window.recorder.visible || window.cancellations !== 1) {
                    window.finish("programmatic dismiss emitted user cancellation"); return
                }
                window.finish("ok")
                break
            }
        }
    }
}`))
	s.Require().Len(engine.RootObjects(), 1)
	s.Equal(0, qt.QApplication_Exec())
	s.Equal("ok", engine.RootObjects()[0].Property("outcome").ToString())
}
