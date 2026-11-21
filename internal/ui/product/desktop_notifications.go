package product

import (
	"fmt"
	"os"
	"runtime"
	"strconv"
	"sync"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/mainthread"
	"github.com/mappu/miqt/qt6/qml"
	"runix/internal/notificationdesktop"
	"runix/internal/ui/launcher"
	"runix/internal/ui/notificationview"
)

// startDesktopActions serializes daemon actions through at most one queued GUI
// callback. It consumes no presentation-change stream and is joined before Qt teardown.
func startDesktopActions(
	desktop *notificationdesktop.Adapter, view *notificationview.Adapter,
	lifecycle *launcher.Adapter, engine *qml.QQmlApplicationEngine, root *qt.QObject,
	stopped func() bool,
) func() {
	stop := make(chan struct{})
	done := make(chan struct{})
	var once sync.Once
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			case action, ok := <-desktop.Actions():
				if !ok {
					return
				}
				delivered := make(chan struct{})
				mainthread.Start(func() {
					defer close(delivered)
					if stopped() {
						return
					}
					if !desktopRouteAdmitted(engine, root) {
						return
					}
					if !view.OpenDetails(action.ID, action.Revision) {
						return
					}
					if !requestDesktopRoute(engine, root, action) {
						return
					}
					if root.Property("settingsOpen").ToBool() {
						lifecycle.Request("focus-settings")
					} else if !root.Property("visible").ToBool() && !lifecycle.Request("show") {
						fmt.Fprintln(os.Stderr, "desktop notification action could not show runix")
					}
				})
				select {
				case <-stop:
					return
				case <-delivered:
				}
			}
		}
	}()
	return func() {
		once.Do(func() { close(stop) })
		<-done
	}
}

func desktopRouteAdmitted(engine *qml.QQmlApplicationEngine, root *qt.QObject) bool {
	expression := qml.NewQQmlExpression2(engine.RootContext(), root, "canRequestDesktopNotification()")
	defer expression.Delete()
	value := expression.Evaluate()
	runtime.SetFinalizer(value, nil)
	defer value.Delete()
	if expression.HasError() {
		qmlError := expression.Error()
		runtime.SetFinalizer(qmlError, nil)
		defer qmlError.Delete()
		fmt.Fprintf(os.Stderr, "desktop notification admission failed: %s\n", qmlError.ToString())
		return false
	}
	return value.ToBool()
}

func requestDesktopRoute(
	engine *qml.QQmlApplicationEngine, root *qt.QObject, action notificationdesktop.Activation,
) bool {
	invocation := "requestDesktopNotification(" + strconv.FormatUint(action.ID, 10) + "," +
		strconv.FormatUint(action.Revision, 10) + ")"
	expression := qml.NewQQmlExpression2(engine.RootContext(), root, invocation)
	defer expression.Delete()
	value := expression.Evaluate()
	runtime.SetFinalizer(value, nil)
	defer value.Delete()
	if expression.HasError() {
		qmlError := expression.Error()
		runtime.SetFinalizer(qmlError, nil)
		defer qmlError.Delete()
		fmt.Fprintf(os.Stderr, "desktop notification route failed: %s\n", qmlError.ToString())
		return false
	}
	return value.ToBool()
}
