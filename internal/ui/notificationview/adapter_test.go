package notificationview_test

import (
	"runtime"
	"testing"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/qml"
	"github.com/stretchr/testify/suite"
	"runix/internal/notifications"
	"runix/internal/ui/appearanceview"
	"runix/internal/ui/notificationview"
	"runix/internal/ui/shared"
)

type NotificationsSuite struct{ suite.Suite }

func TestNotificationsSuite(t *testing.T) { suite.Run(t, new(NotificationsSuite)) }

func (s *NotificationsSuite) TestReadingCopyAndFocusRoundTrip() {
	s.T().Setenv("XDG_CONFIG_HOME", s.T().TempDir())
	s.T().Setenv("QT_QUICK_BACKEND", "software")
	s.T().Setenv("QT_QUICK_CONTROLS_STYLE", "Basic")
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	app := qt.NewQApplication([]string{"notification-test", "-platform", "offscreen"})
	defer app.Delete()
	engine := qml.NewQQmlApplicationEngine()
	appearance, err := appearanceview.Install(engine)
	s.Require().NoError(err)
	defer appearance.Delete()
	defer engine.Delete()
	s.Require().NoError(shared.Install(engine))
	service := notifications.New()
	defer service.Close()
	adapter, err := notificationview.Install(engine, service)
	s.Require().NoError(err)
	defer adapter.Stop()
	published := make(chan uint64, 1)
	publish := qt.NewQTimer2(engine.QObject)
	publish.OnTimeout(func() {
		if len(engine.RootObjects()) == 0 || engine.RootObjects()[0].Property("stage").ToInt() != 1 {
			return
		}
		publish.Stop()
		go func() {
			id, _ := service.Create(notifications.Message{
				Source: "fixture", Group: "open", Severity: notifications.Error, Title: "Could not open fixture",
				SessionDetails: "<plain text>\nFull diagnostic",
			})
			published <- id
		}()
	})
	engine.LoadData([]byte(`import QtQuick
import QtQuick.Controls
ApplicationWindow {
    id: window
    width: 640; height: 420; visible: true
    property string outcome: "pending"
    property int stage: 0
    Loader { id: field; width: 300; sourceComponent: runixTextFieldComponent }
    Loader {
        id: footer; anchors.bottom: parent.bottom; width: parent.width; sourceComponent: runixActionFooterComponent
    }
    Loader {
        id: notices; anchors.fill: parent; sourceComponent: runixNotificationsComponent
        onLoaded: {
            item.hostWindow = window
            item.searchControl = field.item
            item.footerControl = footer.item
        }
    }
    Connections {
        target: footer.item
        function onNotificationOpened() { notices.item.focusNotifications() }
        function onNotificationReadingChanged(value) { notices.item.reading(value) }
    }
    Binding {
        target: footer.item; property: "notificationEntry"; value: notices.item ? notices.item.currentEntry : null
    }
    Binding { target: footer.item; property: "notificationProgress"; value: notices.item ? notices.item.progress : -1 }
    Binding {
        target: footer.item; property: "notificationAllowed"; value: notices.item ? notices.item.toastAllowed : false
    }
    Binding { target: footer.item; property: "reducedMotion"; value: notices.item ? notices.item.reducedMotion : false }
    function finish(result) { outcome = result; Qt.quit() }
    Timer {
        interval: 100; running: true; repeat: true
        onTriggered: {
            switch (window.stage++) {
            case 0: field.item.forceActiveFocus(); break
            case 1:
                if (!field.item.activeFocus) { window.finish("arrival stole focus"); return }
                if (notices.item.entries.length !== 1) { window.stage--; return }
                if (notices.item.toastAllowed !== true || !footer.item.notificationPresented) {
                    window.finish("footer did not present toast"); return
                }
                notices.item.recording = true
                notices.item.focusNotifications()
                if (notices.item.toastAllowed || notices.item.expanded) {
                    window.finish("recording allowed notification interaction"); return
                }
                notices.item.recording = false
                if (!notices.item.toastAllowed || !footer.item.notificationPresented) {
                    window.finish("recording guard did not restore toast"); return
                }
                field.item.text = "changed query"
                if (notices.item.entries.length !== 1 || !field.item.activeFocus) {
                    window.finish("query change disturbed notification or focus"); return
                }
                notices.item.openDetails(notices.item.entries[0], field.item)
                break
            case 2:
                if (field.item.activeFocus) { window.finish("details did not take focus"); return }
                notices.item.request("copy", notices.item.expanded.id)
                if (!notices.item.closeFocusedDetails()) { window.finish("details did not handle escape"); return }
                break
            case 3:
                if (!field.item.activeFocus) {
                    window.finish("close lost invoking focus: " + window.activeFocusItem
                        + " expanded=" + JSON.stringify(notices.item.expanded)
                        + " return=" + notices.item.returnFocus); return
                }
                window.hide()
                break
            case 4:
                if (window.visible) { window.finish("hidden window reopened"); return }
                window.finish("ok")
            }
        }
    }
    Timer { interval: 5000; running: true; onTriggered: window.finish("timeout") }
}`))
	s.Require().Len(engine.RootObjects(), 1)
	publish.Start(10)
	s.Equal(0, qt.QApplication_Exec())
	s.Equal("ok", engine.RootObjects()[0].Property("outcome").ToString())
	s.Equal("Could not open fixture\n\n<plain text>\nFull diagnostic", qt.QGuiApplication_Clipboard().Text())
	var id uint64
	select {
	case id = <-published:
		s.Require().NotZero(id)
	default:
		s.Require().FailNow("background notification was not published")
	}
	entry, ok := service.Get(id)
	s.Require().True(ok)
	s.True(entry.Read, "opening details acknowledges the notification")
	s.Len(service.Snapshot(), 1, "hiding does not remove retained history")
}
