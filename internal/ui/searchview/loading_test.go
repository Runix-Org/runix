package searchview

import (
	"context"
	"runtime"
	"strings"
	"testing"
	"time"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/qml"
	"github.com/stretchr/testify/suite"
	"runix/internal/search"
	"runix/internal/ui/appearanceview"
	"runix/internal/ui/icons"
	"runix/internal/ui/shared"
)

type LoadingSuite struct{ suite.Suite }

func TestLoadingSuite(t *testing.T) { suite.Run(t, new(LoadingSuite)) }

func (s *LoadingSuite) TestDelayedFeedbackRetainsPresentationAndRejectsStaleActivation() {
	s.T().Setenv("XDG_CONFIG_HOME", s.T().TempDir())
	s.T().Setenv("QT_QUICK_BACKEND", "software")
	s.T().Setenv("QT_QUICK_CONTROLS_STYLE", "Basic")
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	app := qt.NewQApplication([]string{"search-loading-test", "-platform", "offscreen"})
	defer app.Delete()
	engine := qml.NewQQmlApplicationEngine()
	appearance, err := appearanceview.Install(engine)
	s.Require().NoError(err)
	s.Require().NoError(shared.Install(engine))
	activations := 0
	adapter, err := Install(engine, func(ctx context.Context, query string) []search.Record {
		if strings.HasPrefix(query, "slow") {
			delay := time.NewTimer(1500 * time.Millisecond)
			defer delay.Stop()
			select {
			case <-ctx.Done():
				return nil
			case <-delay.C:
			}
		}
		if strings.Contains(query, "none") {
			return nil
		}
		return []search.Record{{ID: "fixture", Title: "Fixture"}}
	}, func(Activation) { activations++ }, icons.New(nil, nil))
	s.Require().NoError(err)
	defer func() {
		adapter.Stop()
		engine.Delete()
		adapter.Delete()
		appearance.Delete()
	}()
	engine.LoadData([]byte(loadingDriver))
	s.Require().Len(engine.RootObjects(), 1)
	s.Equal(0, qt.QApplication_Exec())
	s.Equal("ok", engine.RootObjects()[0].Property("outcome").ToString())
	s.Zero(activations, "pending result presentation must not authorize activation")
}

const loadingDriver = `import QtQuick
import QtQuick.Controls
ApplicationWindow {
    id: window
    visible: true
    width: 640
    height: 420
    property string outcome: "pending"
    property var rows: null
    function finish(message) {
        outcome = message
        Qt.quit()
    }
    function emptyKind() {
        const empty = rows.inspect().empty_state
        return empty ? empty.kind : ""
    }
    function statusVisible() {
        return rows.children.some(child => child.text === "Searching…" && child.visible)
    }
    Repeater {
        model: searchState
        delegate: Loader {
            anchors.fill: parent
            sourceComponent: resultListComponent
            onLoaded: {
                item.state = model
                window.rows = item
            }
        }
    }
    Timer {
        interval: 10
        running: true
        repeat: true
        property int stage: 0
        property double started: 0
        property bool sawRowProgress: false
        property bool sawEmptyProgress: false
        onTriggered: {
            const rows = window.rows
            if (!rows) return
            const elapsed = Date.now() - started
            switch (stage) {
            case 0:
                if (rows.info.loading || rows.view.count !== 1) return
                rows.view.forceLayout()
                rows.command("query", "slow-row")
                started = Date.now()
                stage = 1
                break
            case 1:
                if (!rows.info.loading) {
                    if (!sawRowProgress) { finish("slow row search never displayed progress"); return }
                    if (rows.searchProgressVisible || statusVisible()) {
                        finish("completion retained progress feedback"); return
                    }
                    rows.command("query", "none")
                    stage = 2
                    return
                }
                rows.activate()
                if (rows.view.count !== 1 || !rows.view.itemAtIndex(0).highlighted) {
                    finish("pending search hid previous rows or selection"); return
                }
                if (elapsed < 900 && (rows.searchProgressVisible || statusVisible())) {
                    finish("progress appeared before its delay"); return
                }
                if (elapsed >= 1100 && (!rows.searchProgressVisible || !statusVisible())) {
                    finish("slow search did not show non-replacing progress"); return
                }
                if (rows.searchProgressVisible && statusVisible()) sawRowProgress = true
                break
            case 2:
                if (rows.info.loading) return
                if (emptyKind() !== "no-results") { finish("missing accepted no-results state"); return }
                rows.command("query", "none-again")
                if (emptyKind() !== "no-results" || rows.searchProgressVisible) {
                    finish("fast search replaced the previous empty state"); return
                }
                stage = 3
                break
            case 3:
                if (rows.searchProgressVisible || emptyKind() !== "no-results") {
                    finish("fast empty search flashed loading"); return
                }
                if (rows.info.loading) return
                rows.command("query", "slow-none")
                started = Date.now()
                stage = 4
                break
            case 4:
                if (rows.searchProgressVisible || emptyKind() !== "no-results") {
                    finish("pending empty search did not preserve no-results"); return
                }
                if (elapsed < 600) return
                rows.command("query", "slow-none-replacement")
                started = Date.now()
                stage = 5
                break
            case 5:
                if (!rows.info.loading) {
                    if (!sawEmptyProgress) { finish("slow empty search never displayed progress"); return }
                    if (rows.searchProgressVisible || emptyKind() !== "no-results") {
                        finish("empty completion did not clear loading"); return
                    }
                    rows.command("query", "none-finished")
                    started = Date.now()
                    stage = 6
                    return
                }
                if (elapsed < 900 && (rows.searchProgressVisible || emptyKind() !== "no-results")) {
                    finish("superseded query timer leaked into the next query"); return
                }
                if (elapsed >= 1100 && (!rows.searchProgressVisible || emptyKind() !== "loading")) {
                    finish("slow empty search never showed loading"); return
                }
                if (rows.searchProgressVisible && emptyKind() === "loading") sawEmptyProgress = true
                break
            case 6:
                if (rows.searchProgressVisible || emptyKind() !== "no-results") {
                    finish("completed query showed late loading feedback"); return
                }
                if (elapsed < 1100 || rows.info.loading) return
                rows.additionalResultsVisible = true
                rows.additionalResultsPending = true
                rows.additionalResultsVisible = false
                rows.command("query", "none-with-card-pending")
                stage = 7
                break
            case 7:
                if (emptyKind()) { finish("empty search flashed no-results ahead of another provider"); return }
                if (rows.info.loading) return
                rows.additionalResultsVisible = true
                rows.additionalResultsPending = false
                if (emptyKind()) { finish("another provider result retained an empty state"); return }
                rows.additionalResultsPending = true
                rows.additionalResultsVisible = false
                rows.command("query", "none-after-card")
                stage = 8
                break
            case 8:
                if (emptyKind()) { finish("editing another provider result flashed no-results"); return }
                if (rows.info.loading) return
                rows.additionalResultsPending = false
                if (emptyKind() !== "no-results") { finish("settled empty providers hid no-results"); return }
                finish("ok")
            }
        }
    }
    Timer {
        interval: 8000
        running: true
        onTriggered: window.finish("timeout")
    }
}`
