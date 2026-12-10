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

type ChoiceSuite struct{ suite.Suite }

func TestChoiceSuite(t *testing.T) { suite.Run(t, new(ChoiceSuite)) }

func (s *ChoiceSuite) TestCapturedChoiceAndEditorRestoration() {
	if runQtTestSubprocess(s.T()) {
		return
	}
	s.T().Setenv("XDG_CONFIG_HOME", s.T().TempDir())
	s.T().Setenv("QT_QUICK_BACKEND", "software")
	s.T().Setenv("QT_QUICK_CONTROLS_STYLE", "Basic")
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	app := qt.NewQApplication([]string{"choice-test", "-platform", "offscreen"})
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
    width: 520
    height: 360
    property string outcome: "unfinished"
    property var picker: null
    property int commits: 0
    property string chosenId: ""
    property int oldProjection: 0
    property real savedY: 0
    property bool replacementChecked: false
    property var catalog: [
        {id: "en", name: "English", code: "en", group: "Priority", available: true, reason: "", icon: "folder"},
        {id: "ru", name: "Russian", code: "ru", group: "Priority", available: true, reason: "", icon: "globe"},
        {id: "blocked", name: "Unavailable provider with a long display name", code: "", group: "Providers",
            available: false, reason: "This provider has not passed admission. Choose an available provider instead.",
            icon: "file-text"}
    ]
    function publish(query) {
        picker.snapshot = {generation: String(picker.snapshot.generation || "1"), query: query,
            rows: query === "ru" ? [catalog[1]] : catalog}
    }
    function check(condition, message) {
        if (condition) return true
        outcome = message
        Qt.quit()
        return false
    }
    Flickable {
        id: sourceScroll
        x: 16; y: 16; width: 480; height: 120
        contentWidth: width; contentHeight: 400
        clip: true
        Loader {
            id: editor
            width: parent.width; height: 400
            sourceComponent: runixTextAreaComponent
            onLoaded: item.text = Array.from({length: 24}, (_, index) => "Source line " + index).join("\n")
        }
    }
    Component.onCompleted: {
        picker = runixSearchableChoiceComponent.createObject(window.contentItem,
            {contextKey: "session-1", title: "Choose a source language", bottomInset: 40})
        picker.filterRequested.connect(query => publish(query))
        picker.chosen.connect(function(id, generation) {
            if (generation !== "1") { outcome = "wrong generation"; Qt.quit(); return }
            commits++
            chosenId = id
        })
        publish("")
    }
    Timer {
        interval: 60
        running: true
        repeat: true
        property int stage: 0
        property int ticks: 0
        onTriggered: {
            const p = window.picker
            if (++ticks > 30) {
                window.check(false, "Choice timed out at stage " + stage
                    + "; picker=" + !!p + "; editor=" + !!editor.item)
                return
            }
            if (!p || !editor.item) return
            if (stage === 0) {
                editor.item.forceActiveFocus()
                editor.item.select(17, 4)
                sourceScroll.contentY = 24
                window.savedY = sourceScroll.contentY
                p.open()
            } else if (stage === 1) {
                const preview = p.inspect().visible_rows[0]
                if (!window.check(preview && preview.icon === "folder",
                        "Semantic row icon was not previewed")) return
                if (!window.check(p.searchFieldItem.activeFocus && window.commits === 0,
                        "Opening stole editor focus without focusing search or committed a choice")) return
                const modified = {key: Qt.Key_Return, modifiers: Qt.ControlModifier,
                    isAutoRepeat: false, accepted: false}
                p.handleKey(modified)
                if (!window.check(modified.accepted && p.opened && window.commits === 0,
                        "Modified Enter confirmed a covered choice")) return
                p.move(1)
                if (!window.check(p.selectedId === "ru" && window.commits === 0, "Navigation committed")) return
                p.close()
            } else if (stage === 2) {
                if (!window.check(editor.item.activeFocus && editor.item.selectionStart === 4
                        && editor.item.selectionEnd === 17 && editor.item.cursorPosition === 4
                        && sourceScroll.contentY === window.savedY, "Source view was not restored")) return
                p.open()
                p.searchFieldItem.text = "ru"
                if (!window.check(!p.invoke("en", "1"), "Old filter projection activated")) return
            } else if (stage === 3) {
                if (!window.check(p.rows.length === 1 && p.selectedId === "ru" && window.commits === 0,
                        "Filtering changed a choice or retained a hidden selection")) return
                if (!window.check(p.invoke("ru", "1") && !p.invoke("ru", "1")
                        && window.commits === 1 && window.chosenId === "ru", "Choice was not confirmed once")) return
                p.open()
            } else if (stage === 4) {
                if (!window.check(!p.invoke("blocked", "1") && p.opened && window.commits === 1,
                        "Disabled provider activated")) return
                window.oldProjection = p.projection
                p.snapshot = {generation: "1", query: "", rows: [window.catalog[1], window.catalog[0]]}
                if (!window.check(!p.invoke("en", "1", window.oldProjection), "Recycled pressed row activated")) return
                p.snapshot = {generation: "2", query: "", rows: window.catalog}
            } else if (stage === 5) {
                if (!window.check(!p.opened && editor.item.activeFocus && !p.invoke("en", "1"),
                        "Catalog replacement retained a stale activation")) return
                p.open()
                p.contextKey = "session-2"
                if (!window.check(!p.opened, "Replaced session retained the picker")) return
                p.open()
                p.allowed = false
                if (!window.check(!p.opened && !p.open(), "Modal priority allowed the picker")) return
                p.allowed = true
                p.open()
                const state = p.inspect()
                if (!window.check(state.y >= 8 && state.y + state.height <= window.height - 48,
                        "Picker overlaps footer or window edge")) return
                p.close()
                p.preserveOpenOnCatalogChange = true
                p.open()
                p.searchFieldItem.text = "ru"
                stage = 6
                return
            } else if (stage === 6) {
                if (p.filterPending) return
                if (!window.check(p.rows.length === 1 && p.selectedId === "ru",
                        "Language query did not select its matching row")) return
                window.oldProjection = p.projection
                p.snapshot = {generation: "3", query: "", rows: window.catalog}
                if (!window.check(p.opened && p.capturedGeneration === "3"
                        && !p.invoke("ru", "2", window.oldProjection),
                        "Open language picker closed or accepted an obsolete delegate on replacement")) return
                stage = 7
                return
            } else if (stage === 7) {
                if (p.filterPending) return
                if (!window.check(p.opened && p.query === "ru" && p.rows.length === 1
                        && p.selectedId === "ru", "Catalog replacement lost query or selection")) return
                p.close()
                window.hide()
            } else {
                if (!window.check(!p.opened && window.commits === 1, "Hidden host retained its picker")) return
                window.outcome = "ok"
                Qt.quit()
            }
            stage++
        }
    }
}`))
	s.Require().Len(engine.RootObjects(), 1)
	s.Equal(0, qt.QApplication_Exec())
	s.Equal("ok", engine.RootObjects()[0].Property("outcome").ToString())
}
