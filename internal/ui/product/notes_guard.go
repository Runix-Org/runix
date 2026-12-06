package product

import (
	qt "github.com/mappu/miqt/qt6"
	"runix/internal/ui/launcher"
	"runix/internal/ui/notesview"
)

// Quit events cover lifecycle, tray and preference-restart paths before Qt emits
// aboutToQuit. A refused save leaves the event loop and native documents alive.
func installNotesQuitGuard(app *qt.QApplication, notes *notesview.Adapter, lifecycle *launcher.Adapter) func() {
	filter := qt.NewQObject2(app.QObject)
	approved, pending := false, false
	filter.OnEventFilter(func(super func(*qt.QObject, *qt.QEvent) bool,
		watched *qt.QObject, event *qt.QEvent,
	) bool {
		if event.Type() != qt.QEvent__Quit || approved {
			return super(watched, event)
		}
		if !pending {
			pending = true
			notes.Shutdown(func(ok bool) {
				pending = false
				if ok {
					approved = true
					qt.QCoreApplication_Quit()
				} else {
					lifecycle.CancelQuit()
				}
			})
		}
		return true
	})
	app.InstallEventFilter(filter)
	return func() { app.RemoveEventFilter(filter); filter.Delete() }
}
