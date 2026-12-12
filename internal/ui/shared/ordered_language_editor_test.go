package shared_test

import (
	"runtime"
	"testing"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/qml"
	"github.com/stretchr/testify/suite"
	"runix/internal/choices"
	"runix/internal/ui/choiceview"
	"runix/internal/ui/orderedlanguageview"
	"runix/internal/ui/shared"
	"runix/internal/uitest"
)

type OrderedLanguageEditorSuite struct{ suite.Suite }

func TestOrderedLanguageEditorSuite(t *testing.T) {
	suite.Run(t, new(OrderedLanguageEditorSuite))
}

func (s *OrderedLanguageEditorSuite) TestPickerCommitRollbackOrderAndBoundaries() {
	if runQtTestSubprocess(s.T()) {
		return
	}
	s.T().Setenv("XDG_CONFIG_HOME", s.T().TempDir())
	s.T().Setenv("QT_QUICK_BACKEND", "software")
	s.T().Setenv("QT_QUICK_CONTROLS_STYLE", "Basic")
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	app := qt.NewQApplication([]string{"ordered-language-test", "-platform", "offscreen"})
	defer app.Delete()
	engine := qml.NewQQmlApplicationEngine()
	appearance, err := uitest.InstallAppearance(s.T(), engine)
	s.Require().NoError(err)
	defer appearance.Delete()
	s.Require().NoError(shared.Install(engine))
	view, err := choiceview.Install(engine, "languageChoices", []choices.Item{
		{ID: "en", Name: "English", Code: "en", Terms: []string{"English"}, Available: true},
		{ID: "ru", Name: "Russian", Code: "ru", Terms: []string{"Русский"}, Available: true},
		{ID: "fr", Name: "French", Code: "fr", Terms: []string{"Français"}, Available: true},
	}, nil)
	s.Require().NoError(err)
	operations, err := orderedlanguageview.Install(engine, "languageOperations")
	s.Require().NoError(err)
	defer func() {
		view.Stop()
		operations.Stop()
		engine.Delete()
		view.Delete()
		operations.Delete()
	}()
	engine.LoadData([]byte(`import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
ApplicationWindow {
    id: window
    visible: true; width: 620; height: 660
    property string outcome: "pending"
    property int stage: 0
    property int commits: 0
    property int failures: 0
    property bool failNext: true
    property var events: null
    property var editState: runixSettingsEditComponent.createObject(window, {committedValue: ["en", "ru"]})
    function check(ok, message) { if (ok) return true; outcome = message; Qt.quit(); return false }
    function click(control) { events.mouseClick(control, control.width / 2, control.height / 2,
        Qt.LeftButton, Qt.NoModifier, 0) }
    function typeFrench(editor) {
        const field = editor.filterControl
        field.forceActiveFocus()
        field.selectAll()
        for (const key of [Qt.Key_F, Qt.Key_R, Qt.Key_E, Qt.Key_N, Qt.Key_C, Qt.Key_H])
            events.keyClick(key, Qt.NoModifier, 0)
    }
    Repeater {
        id: operationBridge
        property var view: null
        onItemAdded: (index, item) => view = item
        model: languageOperations
        delegate: Item {
            readonly property var snapshot: JSON.parse(model.snapshot)
            function apply(action, id, current, index) {
                model.command = JSON.stringify({action: action, id: id, current: current, index: index})
            }
        }
    }
    Repeater {
        id: choiceBridge
        property var view: null
        onItemAdded: (index, item) => view = item
        model: languageChoices
        delegate: Item {
            readonly property var snapshot: JSON.parse(model.snapshot)
            function filter(query) { model.command = JSON.stringify({action: "filter", query: query}) }
            function choose(id, generation) {
                model.command = JSON.stringify({action: "choose", id: id, generation: generation})
            }
        }
    }
    Loader {
        id: editorLoader
        anchors.fill: parent
        sourceComponent: runixOrderedLanguageEditorComponent
        onLoaded: { item.languages = [
            {id: "en", name: "English", nativeName: "English"},
            {id: "ru", name: "Russian", nativeName: "Русский"},
            {id: "fr", name: "French", nativeName: "Français"}
        ]; item.editState = window.editState; item.choiceView = Qt.binding(() => choiceBridge.view)
            item.operationView = Qt.binding(() => operationBridge.view) }
    }
    Timer {
        id: save
        property var value: []
        property int token: 0
        interval: 80
        onTriggered: {
            if (window.failNext) {
                window.failNext = false
                window.failures++
                window.editState.complete(token, value, "Sample save failed")
            } else window.editState.complete(token, value, "")
        }
    }
    Connections {
        target: window.editState
        function onCommitRequested(value, token) {
            window.commits++
            save.value = value
            save.token = token
            save.restart()
        }
    }
    Timer {
        interval: 35; running: true; repeat: true
        onTriggered: {
            const editor = editorLoader.item
            if (!editor || !editor.addControl || !editor.choiceView) return
            if (!window.events) window.events = Qt.createQmlObject('import QtTest; TestEvent {}', window.contentItem)
            switch (window.stage) {
            case 0:
                window.stage++
                editor.addControl.forceActiveFocus()
                window.events.keyClick(Qt.Key_Space, Qt.NoModifier, 0)
                break
            case 1:
                if (!editor.inspect().picker_open) return
                if (!window.check(editor.inspect().picker.row_count === 1,
                        "Picker offered languages already in the list")) return
                editor.filterControl.text = "French"
                if (!window.check(editor.inspect().picker.row_count === 1
                        && editor.inspect().picker_selected_id === "fr",
                        "Search did not filter by registry name")) return
                if (!window.check(editor.inspect().commit_count === 0
                        && editor.inspect().choice_commits === 0, "Browsing or filtering committed a choice")) return
                window.events.keyClick(Qt.Key_Escape, Qt.NoModifier, 0)
                window.stage++
                break
            case 2:
                if (editor.inspect().picker_open) return
                if (!window.check(editor.inspect().commit_count === 0
                        && editor.inspect().choice_commits === 0 && editor.addControl.activeFocus,
                        "Picker cancellation did not restore focus without saving")) return
                window.stage++
                window.click(editor.addControl)
                break
            case 3:
                if (!editor.inspect().picker_open) return
                window.typeFrench(editor)
                window.events.keyClick(Qt.Key_Return, Qt.NoModifier, 0)
                window.stage++
                break
            case 4:
                if (window.failures === 0) return
                if (!window.check(JSON.stringify(editor.inspect().ids) === '["en","ru"]'
                        && JSON.stringify(editor.inspect().committed_ids) === '["en","ru"]'
                        && !editor.inspect().pending && editor.inspect().error === "Sample save failed",
                        "Failed save did not roll back the added language")) return
                if (!window.check(editor.inspect().focused_language_id === "" && editor.addControl.activeFocus,
                        "Failed add did not return focus to Add")) return
                window.stage++
                window.click(editor.addControl)
                break
            case 5:
                if (!editor.inspect().picker_open) return
                window.typeFrench(editor)
                window.events.keyClick(Qt.Key_Return, Qt.NoModifier, 0)
                window.stage++
                break
            case 6:
                if (window.editState.pending) return
                if (!window.check(JSON.stringify(editor.inspect().committed_ids) === '["en","ru","fr"]'
                        && editor.inspect().commit_count === 2, "Go-confirmed language was not committed once")) return
                const moveUp = editor.findControl(editor, "preferred-fr-up")
                if (!moveUp || !moveUp.enabled) {
                    window.outcome = "Added language move control missing"; Qt.quit(); return
                }
                moveUp.forceActiveFocus()
                window.events.keyClick(Qt.Key_Space, Qt.NoModifier, 0)
                window.stage++
                break
            case 7:
                if (window.editState.pending) return
                if (!window.check(JSON.stringify(editor.inspect().committed_ids) === '["en","fr","ru"]'
                        && editor.inspect().focused_language_id === "fr"
                        && editor.inspect().focused_language_action === "up",
                        "Keyboard move did not retain identity and direction focus")) return
                const moveDown = editor.findControl(editor, "preferred-fr-down")
                if (!moveDown || !moveDown.enabled) {
                    window.outcome = "Moved language down control missing"; Qt.quit(); return
                }
                const label = moveDown.parent.parent.children[0]
                const targetY = label.height * 1.5
                window.events.mousePress(label, 5, label.height / 2, Qt.LeftButton, Qt.NoModifier, 0)
                window.events.mouseMove(label, 5, targetY, 20, Qt.LeftButton, Qt.NoModifier)
                window.events.mouseRelease(label, 5, targetY, Qt.LeftButton, Qt.NoModifier, 0)
                window.stage++
                break
            case 8:
                if (window.editState.pending) return
                if (!window.check(JSON.stringify(editor.inspect().committed_ids) === '["en","ru","fr"]'
                        && editor.inspect().focused_language_id === "fr",
                        "Drag reorder did not restore identity")) return
                const remove = editor.findControl(editor, "preferred-fr-remove")
                if (!remove || !remove.enabled) { window.outcome = "Remove control missing"; Qt.quit(); return }
                window.click(remove)
                window.stage++
                break
            case 9:
                if (window.editState.pending) return
                if (!window.check(JSON.stringify(editor.inspect().committed_ids) === '["en","ru"]'
                        && editor.inspect().focused_language_id === "ru",
                        "Pointer remove did not preserve adjacent focus")) return
                const removeLastButOne = editor.findControl(editor, "preferred-ru-remove")
                if (!removeLastButOne || !removeLastButOne.enabled) {
                    window.outcome = "Last removable language state missing"; Qt.quit(); return
                }
                removeLastButOne.forceActiveFocus()
                window.events.keyClick(Qt.Key_Space, Qt.NoModifier, 0)
                window.stage++
                break
            case 10:
                if (window.editState.pending) return
                if (!window.check(JSON.stringify(editor.inspect().committed_ids) === '["en"]',
                        "Single-language candidate was not committed")) return
                const up = editor.findControl(editor, "preferred-en-up")
                const down = editor.findControl(editor, "preferred-en-down")
                const removeFinal = editor.findControl(editor, "preferred-en-remove")
                if (!window.check(up && down && removeFinal && !up.enabled && !down.enabled
                        && !removeFinal.enabled, "First/last and final-language actions were not disabled")) return
                if (!window.check(window.commits === 6 && window.failures === 1
                        && editor.inspect().choice_commits === 2,
                        "Commit counts include browsing or omit an action")) return
                const longList = Array.from({length: 50}, (_, i) => "entry-" + i)
                window.editState.reset(longList)
                window.stage++
                break
            case 11:
                const end = editor.findControl(editor, "preferred-entry-49-remove")
                end.forceActiveFocus(Qt.TabFocusReason)
                const y = end.mapToItem(editor, 0, 0).y
                if (!window.check(y >= 0 && y + end.height <= editor.addControl.mapToItem(editor, 0, 0).y,
                        "Last focused row was not inside the bounded list")) return
                window.outcome = "ok"
                Qt.quit()
            }
        }
    }
    Timer { interval: 5000; running: true; onTriggered: { outcome = "timeout at stage " + window.stage; Qt.quit() } }
}`))
	s.Require().Len(engine.RootObjects(), 1)
	s.Equal(0, qt.QApplication_Exec())
	s.Equal("ok", engine.RootObjects()[0].Property("outcome").ToString())
}
