package product

import (
	"context"
	"fmt"
	"os"

	qt "github.com/mappu/miqt/qt6"
	"runix/internal/datadb"
	"runix/internal/datamaintenance"
	"runix/internal/media"
	"runix/internal/notes"
)

// installDataMaintenance owns the automatic worker and application-local activity
// observation. Manual controls must also quiesce their host's other live editors
// before offering Compact; this installer exposes no manual UI operation.
func installDataMaintenance(app *qt.QApplication, data *datadb.Store, store *notes.Store) (func(), error) {
	if store == nil {
		return func() {}, nil
	}
	resources, err := media.Open(data)
	if err != nil {
		return nil, err
	}
	editors := store.Editors()
	coordinator, err := datamaintenance.Open(context.Background(), data, resources, datamaintenance.Hooks{
		Ready: editors.MaintenanceReady, Quiesce: editors.Quiesce,
	})
	if err != nil {
		return nil, err
	}
	filter := qt.NewQObject2(app.QObject)
	filter.OnEventFilter(func(super func(*qt.QObject, *qt.QEvent) bool,
		watched *qt.QObject, event *qt.QEvent,
	) bool {
		switch event.Type() {
		case qt.QEvent__KeyPress, qt.QEvent__KeyRelease, qt.QEvent__MouseButtonPress,
			qt.QEvent__MouseButtonRelease, qt.QEvent__MouseMove, qt.QEvent__Wheel,
			qt.QEvent__TouchBegin, qt.QEvent__TouchUpdate, qt.QEvent__TabletPress,
			qt.QEvent__TabletMove, qt.QEvent__InputMethod, qt.QEvent__WindowActivate:
			coordinator.Activity()
		}
		return super(watched, event)
	})
	app.InstallEventFilter(filter)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		coordinator.Run(ctx, func(err error) {
			fmt.Fprintf(os.Stderr, "Could not finish DATA maintenance: %s\n", err)
		})
	}()
	return func() {
		app.RemoveEventFilter(filter)
		filter.Delete()
		cancel()
		<-done
	}, nil
}
