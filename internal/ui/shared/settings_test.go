package shared_test

import (
	"runtime"
	"testing"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/qml"
	"github.com/stretchr/testify/suite"
	"runix/internal/ui/appearanceview"
	"runix/internal/ui/shared"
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
	appearance, err := appearanceview.Install(engine)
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
    visible: true; width: 400; height: 300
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
                if (!window.require(state.localValue === "external" && state.visibleError === "Could not save.",
                                    "failed write changed the confirmed value")) return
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
                if (!window.require(editor.item.field.text === "kept" && window.writes === 0,
                                    "native Escape did not roll back without writing")) return
                other.item.forceActiveFocus()
                window.stage++
                break
            case 2:
                if (!window.require(window.writes === 0 && state.committedValue === "kept",
                                    "focusOut saved after Escape")) return
                editor.item.field.forceActiveFocus()
                editor.item.field.remove(0, editor.item.field.length)
                editor.item.field.insert(0, "finished")
                editor.item.field.editingFinished()
                if (!window.require(window.writes === 1 && state.pending,
                                    "native field edit finish did not submit once")) return
                state.complete(window.token, "finished", "")
                other.item.forceActiveFocus()
                window.stage++
                break
            case 3:
                if (!window.require(window.writes === 1 && state.committedValue === "finished",
                                    "Enter then focusOut submitted twice")) return
                window.outcome = "ok"
                Qt.quit()
            }
        }
    }
    Timer { interval: 3000; running: true; onTriggered: { window.outcome = "timeout"; Qt.quit() } }
}`
