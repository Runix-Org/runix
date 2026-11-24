package notificationview_test

import (
	"fmt"
	"runtime"
	"testing"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/qml"
	"github.com/stretchr/testify/suite"
	"runix/internal/formattinglocale"
	"runix/internal/notifications"
	"runix/internal/ui/appearanceview"
	"runix/internal/ui/localeformat"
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
	format := localeformat.New(formattinglocale.Policy{Time: "ru-RU", Numeric: "ru-RU", Monetary: "ru-RU"})
	defer format.Close()
	adapter, err := notificationview.Install(engine, service, format)
	s.Require().NoError(err)
	defer adapter.Stop()
	published := make(chan uint64, 1)
	var publishedEntry notifications.Entry
	var publishedID uint64
	desktopPrepared := false
	observe := qt.NewQTimer2(engine.QObject)
	observe.OnTimeout(func() {
		if len(engine.RootObjects()) == 0 {
			return
		}
		root := engine.RootObjects()[0]
		stage := root.Property("stage").ToInt()
		if stage == 1 && !desktopPrepared {
			select {
			case id := <-published:
				publishedID = id
				entry, retained := service.Get(id)
				s.True(retained)
				s.False(adapter.OpenDetails(id, entry.ActionRevision+1), "stale desktop action must be rejected")
				s.True(adapter.OpenDetails(id, entry.ActionRevision), "current unread entry must prepare successfully")
				current, retained := service.Get(id)
				s.True(retained)
				s.False(current.Read, "preparing Details must not acknowledge reading")
				desktopPrepared = true
				ready := qt.NewQVariant8(true)
				root.SetProperty("desktopPrepared", ready)
				ready.Delete()
			default:
			}
		}
		if stage == 4 && publishedEntry.ID == 0 {
			s.Equal("Could not open fixture\n\nTry again.", qt.QGuiApplication_Clipboard().Text())
			press := qt.NewQKeyEvent(qt.QEvent__KeyPress, int(qt.Key_Space), qt.NoModifier)
			qt.QCoreApplication_SendEvent(root, press.QEvent)
			press.Delete()
			release := qt.NewQKeyEvent(qt.QEvent__KeyRelease, int(qt.Key_Space), qt.NoModifier)
			qt.QCoreApplication_SendEvent(root, release.QEvent)
			release.Delete()
			id := publishedID
			entry, retained := service.Get(id)
			s.True(retained)
			s.False(adapter.OpenDetails(id, entry.ActionRevision+1), "stale desktop action must be rejected")
			publishedEntry = entry
			service.Delete(id)
		}
	})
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
				Message:        "Try again.", Details: "Safe diagnostic", Code: "FIXTURE_OPEN",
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
    property bool desktopPrepared: false
    property int stage: 0
    Loader { id: field; width: 300; sourceComponent: runixTextFieldComponent }
    Loader { id: origin; width: 300; sourceComponent: runixTextFieldComponent }
    Loader {
        id: footer; anchors.bottom: parent.bottom; width: parent.width; sourceComponent: runixActionFooterComponent
    }
    Loader {
        id: notices; anchors.fill: parent; sourceComponent: runixNotificationsComponent
        onLoaded: {
            item.hostWindow = window
            item.searchControl = Qt.binding(function() { return field.item })
            item.footerControl = Qt.binding(function() { return footer.item })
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
    function findControl(name, item) {
        if (item.objectName === name) return item
        for (const child of item.children || []) {
            const found = findControl(name, child)
            if (found) return found
        }
        return null
    }
    function finish(result) { outcome = result; Qt.quit() }
    Timer {
        interval: 100; running: true; repeat: true
        onTriggered: {
            switch (window.stage++) {
            case 0: field.item.forceActiveFocus(); break
            case 1:
                if (!window.desktopPrepared) { window.stage--; break }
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
                notices.item.openDetails(notices.item.entries[0], origin.item)
                break
            case 2:
                if (field.item.activeFocus) { window.finish("details did not take focus"); return }
                origin.active = false
                notices.item.messageControl.select(0, 5)
                if (notices.item.technicalExpanded) { window.finish("diagnostics expanded initially"); return }
                notices.item.request("dismiss", notices.item.expanded.id)
                break
            case 3:
                if (!notices.item.expanded || notices.item.messageControl.selectedText !== "Could") {
                    window.finish("dismiss lost content or selection"); return
                }
                notices.item.dispatchAction(notices.item.contextActions[0])
                findControl("notification-copy-details", notices.item).item.forceActiveFocus()
                break
            case 4:
                if (!notices.item.expanded.missing) { window.stage--; return }
                if (notices.item.messageControl.selectedText !== "Could") {
                    window.finish("history deletion lost readable selection"); return
                }
                if (notices.item.contextActions.some(action =>
                    action.id === "copy-message" || action.id === "copy-details")) {
                    window.finish("missing history allowed stale copying"); return
                }
                break
            case 5:
                if (!notices.item.closeFocusedDetails()) { window.finish("details did not handle escape"); return }
                break
            case 6:
                if (!field.item.activeFocus) {
                    window.finish("close lost invoking focus: " + window.activeFocusItem
                        + " expanded=" + JSON.stringify(notices.item.expanded)
                        + " return=" + notices.item.returnFocus
                        + " fallback=" + notices.item.searchControl
                        + " usable=" + notices.item.usableFocus(notices.item.searchControl)
                        + " visible=" + field.item.visible + " enabled=" + field.item.enabled); return
                }
                window.hide()
                break
            case 7:
                if (window.visible) { window.finish("hidden window reopened"); return }
                window.finish("ok")
            }
        }
    }
    Timer { interval: 5000; running: true; onTriggered: window.finish("timeout") }
}`))
	s.Require().Len(engine.RootObjects(), 1)
	publish.Start(10)
	observe.Start(10)
	s.Equal(0, qt.QApplication_Exec())
	s.Equal("ok", engine.RootObjects()[0].Property("outcome").ToString())
	s.Require().NotZero(publishedEntry.ID)
	_, ok := service.Get(publishedEntry.ID)
	s.False(ok, "deleted history is no longer retained by the service")
	s.Equal(fmt.Sprintf("Could not open fixture\n\nTry again.\n\nType: Error\nSource: fixture\n"+
		"Time: %s\nOccurrences: 1\nCompleted: %s\n\nTechnical details\nError code: FIXTURE_OPEN\n\n"+
		"Safe diagnostic\n\n<plain text>\nFull diagnostic",
		format.DateTime(publishedEntry.CreatedAt.Local(), true),
		format.DateTime(publishedEntry.CompletedAt.Local(), true)),
		qt.QGuiApplication_Clipboard().Text())
	s.True(publishedEntry.Read, "opening details acknowledges the notification")
	s.Empty(service.Snapshot(), "details do not recreate deleted history")
}
