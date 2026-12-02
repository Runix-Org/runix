package product

import qt "github.com/mappu/miqt/qt6"

// Native popups can move focus on the opening Escape press. Ignore its repeats
// before Qt's popup close policy can deliver them to the surviving parent.
func installInputGuard(app *qt.QApplication) func() {
	filter := qt.NewQObject2(app.QObject)
	filter.OnEventFilter(func(super func(*qt.QObject, *qt.QEvent) bool,
		watched *qt.QObject, event *qt.QEvent,
	) bool {
		switch event.Type() {
		case qt.QEvent__KeyPress, qt.QEvent__KeyRelease:
			key := qt.UnsafeNewQKeyEvent(event.UnsafePointer())
			if key.Key() == int(qt.Key_Escape) && key.Modifiers() == qt.NoModifier && key.IsAutoRepeat() {
				return true
			}
		}
		return super(watched, event)
	})
	app.InstallEventFilter(filter)
	return func() {
		app.RemoveEventFilter(filter)
		filter.Delete()
	}
}
