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

type SettingsSuite struct{ suite.Suite }

func TestSettingsSuite(t *testing.T) { suite.Run(t, new(SettingsSuite)) }

func (s *SettingsSuite) TestIntentCompletionRollbackAndStaleResults() {
	if runQtTestSubprocess(s.T()) {
		return
	}
	s.T().Setenv("XDG_CONFIG_HOME", s.T().TempDir())
	s.T().Setenv("QT_QUICK_BACKEND", "software")
	s.T().Setenv("QT_QUICK_CONTROLS_STYLE", "Basic")
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	app := qt.NewQApplication([]string{"settings-test", "-platform", "offscreen"})
	defer app.Delete()
	engine := qml.NewQQmlApplicationEngine()
	appearance, err := uitest.InstallAppearance(s.T(), engine)
	s.Require().NoError(err)
	defer appearance.Delete()
	defer engine.Delete()
	s.Require().NoError(shared.Install(engine))
	engine.LoadData([]byte(settingsDriver))
	s.Require().Len(engine.RootObjects(), 1)
	root := engine.RootObjects()[0]
	timer := qt.NewQTimer2(engine.QObject)
	timer.OnTimeout(func() {
		if !root.Property("sendEscape").ToBool() {
			return
		}
		for _, kind := range []qt.QEvent__Type{qt.QEvent__KeyPress, qt.QEvent__KeyRelease} {
			event := qt.NewQKeyEvent(kind, int(qt.Key_Escape), qt.NoModifier)
			qt.QCoreApplication_SendEvent(root, event.QEvent)
			event.Delete()
		}
		value := qt.NewQVariant8(false)
		root.SetProperty("sendEscape", value)
		value.Delete()
	})
	timer.Start(10)
	s.Equal(0, qt.QApplication_Exec())
	s.Equal("ok", root.Property("outcome").ToString())
}

const settingsDriver = `import QtQuick
import QtQuick.Controls
ApplicationWindow {
    id: window
    visible: true; width: 800; height: 300
    property string outcome: "pending"
    property bool sendEscape: false
    property int stage: 0
    property int writes: 0
    property int token: 0
    readonly property var state: runixSettingsEditComponent.createObject(window)
    Connections {
        target: window.state
        function onCommitRequested(value, token) { window.writes++; window.token = token }
    }
    Loader {
        id: editor; width: 280
        sourceComponent: runixSettingsTextEditorComponent
        onLoaded: { item.editState = window.state; item.label = "Sample value" }
    }
    Loader { id: other; y: 80; width: 280; sourceComponent: runixTextFieldComponent }
    Flickable {
        id: viewport; x: 400; width: 380; height: 240
        contentWidth: width; contentHeight: 1000; clip: true
        Loader {
            id: row; y: 120; width: 380
            sourceComponent: runixSettingsRowComponent
            onLoaded: {
                item.label = "Sample setting"
                item.editorComponent = rowEditor
                item.revealRequested.connect(function(target) {
                    viewport.contentY = target.mapToItem(viewport.contentItem, 0, 0).y
                })
            }
        }
    }
    property var rowControl: null
    Component {
        id: rowEditor
        Button { text: "Sample action"; Component.onCompleted: window.rowControl = this }
    }
    property real idleRowHeight: 0
    property double pendingStart: 0
    function require(condition, message) {
        if (condition) return true
        outcome = message
        Qt.quit()
        return false
    }
    Timer {
        interval: 50; running: true; repeat: true
        onTriggered: {
            const state = window.state
            switch (window.stage) {
            case 0:
                state.reset("kept")
                state.refresh("external")
                if (!window.require(window.writes === 0 && state.localValue === "external",
                                    "snapshot delivery wrote or failed to refresh")) return
                state.edit("incomplete")
                state.valid = false
                state.validationError = "Enter a complete value."
                state.finish()
                if (!window.require(window.writes === 0 && state.localValue === "incomplete"
                        && state.visibleError.length > 0, "invalid completion lost the draft or saved")) return
                state.valid = true
                state.edit("candidate")
                state.finish()
                state.finish()
                state.refresh("external")
                if (!window.require(window.writes === 1 && state.pending && state.localValue === "candidate",
                                    "completion duplicated a write or snapshot erased pending input")) return
                state.complete(window.token, "external", "Could not save.")
                if (!window.require(state.localValue === "candidate" && state.visibleError === "Could not save.",
                                    "failed write changed the draft or lost its error")) return
                state.finish()
                if (!window.require(window.writes === 1 && state.localValue === "candidate"
                        && state.visibleError === "Could not save.", "focusOut retried a failed edit")) return
                state.activate("next")
                const stale = window.token
                state.reset("new owner")
                state.activate("current")
                if (!window.require(!state.complete(stale, "next", "") && state.pending,
                                    "stale completion replaced a newer request")) return
                state.complete(window.token, "current", "")
                state.finish()
                if (!window.require(window.writes === 3 && state.committedValue === "current",
                                    "successful completion saved again on focus loss")) return
                state.reset("kept")
                window.writes = 0
                editor.item.field.forceActiveFocus()
                editor.item.field.remove(0, editor.item.field.length)
                editor.item.field.insert(0, "discard")
                window.sendEscape = true
                window.stage++
                break
            case 1:
                if (window.sendEscape) return
                if (!window.require(editor.item.field.text === "discard" && window.writes === 0,
                                    "Escape rolled back ordinary text or wrote a value")) return
                other.item.forceActiveFocus()
                window.stage++
                break
            case 2:
                if (!window.require(window.writes === 1 && state.pending && state.localValue === "discard",
                                    "focusOut did not finish the preserved draft exactly once")) return
                if (!window.require(!editor.item.field.enabled && editor.item.field.color === other.item.color,
                                    "pending editor allowed input or dimmed the draft")) return
                state.complete(window.token, "discard", "")
                other.item.forceActiveFocus()
                window.stage++
                break
            case 3:
                if (!window.require(window.writes === 1 && state.committedValue === "discard",
                                    "focusOut completion submitted twice")) return
                window.idleRowHeight = row.item.implicitHeight
                window.pendingStart = Date.now()
                row.item.pending = true
                window.stage++
                break
            case 4:
                if (!window.require(row.item.implicitHeight === window.idleRowHeight,
                                    "fast save changed row geometry")) return
                if (Date.now() - window.pendingStart < 550) return
                row.item.pending = false
                window.stage++
                break
            case 5:
                window.pendingStart = Date.now()
                row.item.pending = true
                window.stage++
                break
            case 6:
                if (row.item.implicitHeight === window.idleRowHeight) return
                if (!window.require(Date.now() - window.pendingStart >= 950,
                                    "new save inherited the earlier delay")) return
                row.item.errorText = "Could not save. Try again."
                row.item.pending = false
                window.stage++
                break
            case 7:
                if (!window.require(row.item.implicitHeight > window.idleRowHeight,
                                    "save failure feedback disappeared with pending status")) return
                row.item.errorText = ""
                window.stage++
                break
            case 8:
                if (!window.require(row.item.implicitHeight === window.idleRowHeight,
                                    "completed save left extra feedback space")) return
                other.item.forceActiveFocus(Qt.OtherFocusReason)
                viewport.contentY = 350
                window.rowControl.forceActiveFocus(Qt.ActiveWindowFocusReason)
                window.stage++
                break
            case 9:
                if (!window.require(window.rowControl.activeFocus && viewport.contentY === 350,
                                    "window focus restoration changed manual scroll")) return
                other.item.forceActiveFocus(Qt.OtherFocusReason)
                window.rowControl.forceActiveFocus(Qt.MouseFocusReason)
                window.stage++
                break
            case 10:
                if (!window.require(viewport.contentY === 350, "pointer focus changed manual scroll")) return
                other.item.forceActiveFocus(Qt.OtherFocusReason)
                window.rowControl.forceActiveFocus(Qt.TabFocusReason)
                window.stage++
                break
            case 11:
                if (!window.require(viewport.contentY < 240, "Tab did not reveal the focused row")) return
                other.item.forceActiveFocus(Qt.OtherFocusReason)
                viewport.contentY = 350
                window.rowControl.forceActiveFocus(Qt.BacktabFocusReason)
                window.stage++
                break
            case 12:
                if (!window.require(viewport.contentY < 240, "Shift+Tab did not reveal the focused row")) return
                window.outcome = "ok"
                Qt.quit()
            }
        }
    }
    Timer { interval: 4500; running: true; onTriggered: { window.outcome = "timeout"; Qt.quit() } }
}`
