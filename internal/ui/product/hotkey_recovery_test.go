package product

import (
	"runtime"
	"testing"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/qml"
	"github.com/stretchr/testify/suite"
	"runix/internal/ui/shared"
)

type hotkeyRecoveryScreenSuite struct{ suite.Suite }

func TestHotkeyRecoveryScreenSuite(t *testing.T) { suite.Run(t, new(hotkeyRecoveryScreenSuite)) }

func (s *hotkeyRecoveryScreenSuite) TestCollectionKeepsCapturedRowsAndCompleteSelectedDetails() {
	if runQtTestSubprocess(s.T()) {
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	s.T().Setenv("QT_QUICK_BACKEND", "software")
	s.T().Setenv("QT_QUICK_CONTROLS_STYLE", "Basic")
	app := qt.NewQApplication([]string{"hotkey-recovery-screen-test", "-platform", "offscreen"})
	defer app.Delete()
	engine := qml.NewQQmlApplicationEngine()
	appearance, err := installAppearanceTest(s.T(), engine)
	s.Require().NoError(err)
	defer appearance.Delete()
	defer engine.Delete()
	s.Require().NoError(shared.Install(engine))
	s.Require().NoError(installProductComponents(engine))
	engine.LoadData([]byte(hotkeyRecoveryScreenDriver))
	s.Require().Len(engine.RootObjects(), 1)
	window := engine.RootObjects()[0]
	s.Equal(0, qt.QApplication_Exec())
	s.Equal("ok", window.Property("outcome").ToString())
}

func (s *hotkeyRecoveryScreenSuite) TestWrongLayoutSearchKeepsLiteralPriorityAndRefreshesTitles() {
	a := &shortcutAdapter{recoveryQuery: "цщкл"}
	rows := []hotkeyRecoveryRow{
		{ID: "work", Title: "Work browser", Label: "Ctrl+W", Reason: "Registration failed"},
		{ID: "other", Title: "Second shortcut"},
	}
	s.Equal([]string{"work"}, a.matchRecoveryRows(rows))
	rows = append(rows, hotkeyRecoveryRow{ID: "literal", Title: "Цщкл"})
	s.Equal([]string{"literal"}, a.matchRecoveryRows(rows))
	rows[2].Title = "Renamed shortcut"
	s.Equal([]string{"work"}, a.matchRecoveryRows(rows))
	a.recoveryQuery = "work failed"
	s.Equal([]string{"work"}, a.matchRecoveryRows(rows))
}

const hotkeyRecoveryScreenDriver = `import QtQuick
import QtQuick.Controls
ApplicationWindow {
    id: window
    width: 900; height: 560; visible: true
    property string outcome: "incomplete"
    property var panel: null
    property var calls: []
    function fail(message) { console.error(message); Qt.exit(1) }
    Component.onCompleted: {
        const reason = "The registration service rejected this saved hotkey. "
            + "This complete explanation must remain available when the selected detail is scrolled."
        const owner = {
            retryRecovery: function(row) { window.calls.push({action: "retry", id: row.id}); return true },
            changeRecovery: function(row) { window.calls.push({action: "change", id: row.id}); return true },
            recoveryRequest: function(action, row) { window.calls.push({action: action, id: row.id}); return true },
            queryRecovery: function(text) {
                panel.info = Object.assign({}, panel.info, {recovery_query: text,
                    recovery_matches: text ? ["assignment-b"] : ["assignment-a", "assignment-b"]})
            },
        }
        panel = runixHotkeyRecoveryComponent.createObject(contentItem, {
            owner: owner, inputAllowed: true, width: width, height: height,
            info: {busy: false, recovery_rows: [
                {id: "assignment-a",
                    title: "A very long saved shortcut name that remains complete in the selected detail",
                    target: {kind: "item", provider: "desktop", identity: "/tmp/a.desktop"},
                    label: "Ctrl+Alt+Shift+J", reason: reason, can_retry: true, skipped: false,
                    source_generation: 7, state: "failed"},
                {id: "assignment-b", title: "Second shortcut", target: {kind: "toggle", action: "toggle"},
                    label: "Ctrl+Alt+K", reason: "Skipped for this session.", can_retry: true, skipped: true,
                    source_generation: 8, state: "skipped"}
            ]}
        })
        if (!panel) fail("Recovery screen did not create")
    }
    Timer {
        interval: 20; running: true; repeat: true
        property int stage: 0
        onTriggered: {
            if (!panel) return
            const report = panel.inspect()
            if (!report.collection || report.collection.visible_rows.length !== 2) return
            if (stage++ === 0) {
                if (report.row_count !== 2) return fail("Recovery list lost a live assignment")
                if (report.selected !== "assignment-a" ||
                    report.selected_title.indexOf("complete in the selected detail") < 0)
                    return fail("Recovery selection lost its full title")
                if (report.selected_reason.indexOf("complete explanation") < 0)
                    return fail("Recovery selection lost its complete reason")
                if (!panel.select("assignment-b") || panel.inspect().selected_reason !== "Skipped for this session.")
                    return fail("Skipped assignment did not become the selected live row")
                panel.queryText = "second"
                if (panel.filteredRows.length !== 1 || panel.selectedKey !== "assignment-b")
                    return fail("Recovery query did not filter by the selected shortcut")
                if (panel.select("assignment-a")) return fail("Filtered-out shortcut accepted selection")
                panel.queryText = ""
                panel.select("assignment-a")
                const saved = panel.captureViewState()
                panel.queryText = "second"
                panel.restoreViewState(saved)
                if (panel.queryText !== "" || panel.selectedKey !== "assignment-a")
                    return fail("Recovery view did not restore its query and selected assignment")
                if (panel.activate({id: "assignment-a", source_generation: 6}))
                    return fail("Recovery accepted a stale assignment source")
                outcome = "ok"
                Qt.quit()
            }
        }
    }
    Timer { interval: 3000; running: true; onTriggered: { console.error("Recovery screen timed out"); Qt.exit(2) } }
}`
