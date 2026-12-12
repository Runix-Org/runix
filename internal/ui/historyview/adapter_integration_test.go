package historyview

import (
	"context"
	"errors"
	"runtime"
	"sync/atomic"
	"testing"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/qml"
	"github.com/stretchr/testify/suite"
	"runix/internal/confirmation"
	"runix/internal/formattinglocale"
	"runix/internal/notifications"
	"runix/internal/ui/localeformat"
	"runix/internal/ui/shared"
	"runix/internal/uitest"
	"runix/internal/usage"
)

type HistoryConfirmationSuite struct{ suite.Suite }

func TestHistoryConfirmationSuite(t *testing.T) { suite.Run(t, new(HistoryConfirmationSuite)) }

type failingHistoryRepository struct {
	notifications.Repository
	fail atomic.Bool
}

func (r *failingHistoryRepository) Apply(ctx context.Context, mutation notifications.Mutation,
	retention notifications.Retention,
) error {
	if r.fail.Load() {
		return errors.New("private write failure after successful load")
	}
	return r.Repository.Apply(ctx, mutation, retention)
}

func (s *HistoryConfirmationSuite) TestCancelHideAndConfirmClearUseFreshRequests() {
	s.T().Setenv("XDG_CONFIG_HOME", s.T().TempDir())
	s.T().Setenv("QT_QUICK_BACKEND", "software")
	s.T().Setenv("QT_QUICK_CONTROLS_STYLE", "Basic")
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	app := qt.NewQApplication([]string{"history-test", "-platform", "offscreen"})
	defer app.Delete()
	engine := qml.NewQQmlApplicationEngine()
	defer engine.Delete()
	appearance, err := uitest.InstallAppearance(s.T(), engine)
	s.Require().NoError(err)
	defer appearance.Delete()
	s.Require().NoError(shared.Install(engine))

	ctx := context.Background()
	store, openErr := usage.Open(ctx, usage.Environment{StateHome: s.T().TempDir()})
	s.Require().NoError(openErr)
	defer func() { s.NoError(store.Close(ctx)) }()
	repository := &failingHistoryRepository{Repository: store}
	service := notifications.NewPersistent(repository, nil)
	defer func() {
		if shutdownErr := service.Shutdown(ctx); shutdownErr != nil {
			s.ErrorContains(shutdownErr, "private write failure")
		}
	}()
	s.Require().NoError(service.WaitLoaded(ctx))
	_, created := service.Create(notifications.Message{
		Source: "fixture", Severity: notifications.Error, Title: "History row", Message: "payload",
	})
	s.Require().True(created)
	progressID, created := service.Create(notifications.Message{Severity: notifications.Progress, Title: "Second row"})
	s.Require().True(created)
	confirmations := confirmation.New()
	defer confirmations.Close()
	presenter, err := confirmations.Attach()
	s.Require().NoError(err)
	presenter.SetVisible(true)
	defer presenter.Close()
	format := localeformat.New(formattinglocale.Policy{Time: "C", Numeric: "C", Monetary: "C"})
	defer format.Close()
	adapter, err := Install(engine, service, confirmations, format)
	s.Require().NoError(err)
	defer adapter.Stop()

	engine.LoadData([]byte(`import QtQuick
import QtQuick.Controls
ApplicationWindow {
    id: window
    visible: true
    width: 620
    height: 160
    property string outcome: "pending"
    property int stage: 0
    property int detailClicks: 0
    property double detailID: 0
    property int scrollTicks: 0
    property double deletionID: 0
    property var screen: null
    Connections {
        target: window.screen
        function onDetailsRequested(entry, control) {
            window.detailClicks++
            window.detailID = entry.id
        }
    }
    Loader {
        id: route
        anchors.fill: parent
        sourceComponent: runixHistoryComponent
        onLoaded: {
            window.screen = item
            item.interactionActive = true
            item.inputAllowed = true
        }
    }
    function finish(value) { outcome = value; Qt.quit() }
    Timer {
        interval: 20
        repeat: true
        running: true
        onTriggered: {
            if (!window.screen) return
            switch (window.stage) {
            case 0:
                if (window.screen.info.loading || window.screen.info.total_count !== 2) return
                if (scrollTicks === 0) {
                    const clicked = window.screen.entries[1]
                    window.screen.listControl.revealSelection(1)
                    const row = window.screen.listControl.view.itemAtIndex(1)
                    if (!row) { window.finish("unselected history row was not materialized"); return }
                    const pointer = Qt.createQmlObject('import QtTest; TestEvent {}', window.contentItem)
                    pointer.mouseClick(row, 12, row.sectionHeight + window.screen.listControl.rowHeight / 2,
                        Qt.LeftButton, Qt.NoModifier, 0)
                    pointer.destroy()
                    if (window.detailClicks !== 1 || window.detailID !== clicked.id
                            || window.screen.selectedID !== clicked.id) {
                        window.finish("single click did not open the exact unselected notification once"); return
                    }
                    const captured = window.screen.captureAction("delete")
                    window.screen.selectedID = window.screen.entries.find(entry => entry.id !== captured.context).id
                    if (window.screen.dispatchCaptured(captured)) {
                        window.finish("stale selection retargeted delete"); return
                    }
                    Qt.callLater(function() { window.screen.listControl.revealSelection() })
                }
                if (++scrollTicks < 35) return
                const view = window.screen.inspect()
                if (!view.selected_control || view.selected_control.y < view.list_control.y - 1
                        || view.selected_control.y + view.selected_control.height
                            > view.list_control.y + view.list_control.height + 1) {
                    window.finish("numeric progress reset the selected history viewport"); return
                }
				const pendingQueryTarget = window.screen.captureTarget(String(window.screen.entries[0].id))
				window.screen.editQuery("no-matching-history-row")
				if (!pendingQueryTarget || window.screen.activateTarget(pendingQueryTarget)
						|| !window.screen.info.pending || window.detailClicks !== 1) {
					window.finish("pending query activated a stale history target"); return
				}
                window.stage = 10
                break
            case 10:
                if (window.screen.info.entries.length) return
                if (window.screen.inspect().empty_state.kind !== "no-results") {
                    window.finish("filtered history was not a no-results state"); return
                }
                window.screen.available = false
                if (window.screen.inspect().empty_state.kind !== "no-results") {
                    window.finish("a saved-history failure hid usable session filter results"); return
                }
                window.screen.available = true
                window.screen.editQuery("")
                window.stage = 11
                break
			case 11:
				if (window.screen.info.entries.length !== 2) return
				if (window.screen.inspect().empty_state !== null) {
					window.finish("state hid usable history rows"); return
				}
				const pendingFilterTarget = window.screen.captureTarget(String(window.screen.entries[0].id))
				window.screen.editFilter("Errors")
				if (!pendingFilterTarget || window.screen.activateTarget(pendingFilterTarget)
						|| !window.screen.info.pending || window.detailClicks !== 1) {
					window.finish("pending filter activated a stale history target"); return
				}
				window.stage = 12
				break
			case 12:
				if (window.screen.info.loading || window.screen.info.pending) return
				if (window.screen.info.entries.length !== 1) {
					window.finish("severity filter projection was not accepted"); return
				}
				window.screen.editFilter("All")
				window.stage = 13
				break
			case 13:
				if (window.screen.info.loading || window.screen.info.pending
						|| window.screen.info.entries.length !== 2) return
				window.deletionID = window.screen.selectedID
				if (!window.screen.dispatchAction("delete")) {
					window.finish("single delete did not dispatch"); return
				}
				window.stage = 14
				break
			case 14:
				if (window.screen.info.busy) return
				if (window.screen.info.total_count !== 2) {
					window.finish("cancelled single delete removed history"); return
				}
				if (!window.screen.dispatchAction("delete")) {
					window.finish("confirmed single delete did not dispatch"); return
				}
				window.stage = 15
				break
			case 15:
				if (window.screen.info.busy || window.screen.info.total_count === 2) return
				if (window.screen.info.total_count !== 1) {
					window.finish("confirmed delete changed the wrong number of notifications"); return
				}
				if (window.screen.entries.some(entry => entry.id === window.deletionID)) {
					window.finish("confirmed delete removed a different notification"); return
				}
				if (!window.screen.dispatchAction("clear")) { window.finish("initial clear did not dispatch"); return }
				window.stage = 1
				break
            case 1:
                if (window.screen.info.busy) return
                if (window.screen.info.total_count !== 1) { window.finish("cancelled clear removed history"); return }
                if (!window.screen.dispatchAction("clear")) { window.finish("fresh clear did not dispatch"); return }
                window.stage = 2
                break
            case 2:
                if (!window.screen.info.busy) return
                window.screen.interactionActive = false
                window.stage = 3
                break
            case 3:
                if (window.screen.info.busy) return
                if (window.screen.info.total_count !== 1) { window.finish("hidden route removed history"); return }
                window.screen.interactionActive = true
                if (!window.screen.dispatchAction("clear")) { ` +
		`window.finish("post-hide clear did not dispatch"); return }
                window.stage = 4
                break
            case 4:
                if (window.screen.info.total_count === 0 && !window.screen.info.busy) {
                    if (window.screen.info.unavailable || !window.screen.info.error) {
                        window.finish("write failure discarded loaded-history availability or its warning"); return
                    }
                    if (window.screen.inspect().empty_state.kind !== "empty") {
                        window.finish("cleared history did not become empty"); return
                    }
                    window.finish("ok")
                }
                break
            }
        }
    }
    Timer { interval: 7000; running: true; onTriggered: window.finish("timeout") }
}`))
	s.Require().Len(engine.RootObjects(), 1)
	root := engine.RootObjects()[0]
	decisions := 0
	updates := 0
	timer := qt.NewQTimer2(engine.QObject)
	timer.OnTimeout(func() {
		updates++
		progress := float64(updates%90) / 100
		service.Update(progressID, notifications.Message{
			Severity: notifications.Progress, Title: "Second row", Progress: &progress,
		})
		request, shown := presenter.Current()
		if !shown {
			return
		}
		stage := root.Property("stage").ToInt()
		confirmLabel := "Clear History"
		if stage == 14 || stage == 15 {
			confirmLabel = "Delete Notification"
		}
		if request.Kind != confirmation.Destructive || request.InitialAction != confirmation.CancelAction ||
			request.ConfirmLabel != confirmLabel {
			root.SetProperty("outcome", qt.NewQVariant14("confirmation request contract mismatch"))
			qt.QCoreApplication_Quit()
			return
		}
		// Exercise a later write failure without replacing the already-loaded history.
		if stage == 1 || stage == 14 {
			if presenter.Resolve(request.ID, confirmation.Cancelled) {
				decisions++
			}
			return
		}
		if stage == 15 {
			if presenter.Resolve(request.ID, confirmation.Confirmed) {
				decisions++
			}
			return
		}
		if stage != 4 {
			return
		}
		if !repository.fail.Load() && !service.Unsaved() {
			repository.fail.Store(true)
			service.Create(notifications.Message{Severity: notifications.Info, Title: "Later history entry"})
			return
		}
		if !service.Unsaved() {
			return
		}
		repository.fail.Store(false)
		if !presenter.Resolve(request.ID, confirmation.Confirmed) {
			return
		}
		if presenter.Resolve(request.ID, confirmation.Confirmed) {
			root.SetProperty("outcome", qt.NewQVariant14("resolved request was accepted twice"))
			qt.QCoreApplication_Quit()
			return
		}
		decisions++
	})
	timer.Start(10)
	s.Equal(0, qt.QApplication_Exec())
	timer.Stop()
	timer.Delete()
	s.Equal("ok", root.Property("outcome").ToString())
	s.Equal(4, decisions, "cancel and confirm each of Delete and Clear")
	s.Empty(service.Snapshot())
}
