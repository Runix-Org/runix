package product

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"time"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/mainthread"
	"github.com/mappu/miqt/qt6/qml"
	"runix/internal/datadb"
	"runix/internal/datamaintenance"
	"runix/internal/media"
	"runix/internal/notes"
)

// dataEditorHost serializes the UI pause with native edit delivery. Draft forms
// remain intact; Notes flushes only after every UI mutation entrypoint is paused.
type dataEditorHost struct {
	engine  *qml.QQmlApplicationEngine
	root    *qt.QObject
	paused  bool
	pending func() bool
}

func (h *dataEditorHost) evaluate(ctx context.Context, expression string) (bool, error) {
	done := make(chan bool, 1)
	mainthread.Start(func() {
		if ctx.Err() != nil || h.root == nil || h.pending != nil && h.pending() {
			done <- false
			return
		}
		value := qml.NewQQmlExpression2(h.engine.RootContext(), h.root, expression)
		result := value.Evaluate()
		runtime.SetFinalizer(result, nil)
		allowed := !value.HasError() && result.ToBool()
		result.Delete()
		value.Delete()
		if allowed && expression == "pauseDataEditors()" {
			h.paused = true
		}
		done <- allowed
	})
	select {
	case allowed := <-done:
		return allowed, nil
	case <-ctx.Done():
		return false, ctx.Err()
	}
}

func (h *dataEditorHost) resume() {
	mainthread.Start(func() {
		h.paused = false
		if h.root != nil {
			value := qt.NewQVariant8(false)
			h.root.SetProperty("dataEditingPaused", value)
			value.Delete()
		}
	})
}

// installDataMaintenance owns the only automatic worker and local activity
// observation. The same coordinator serves the global Storage page.
func installDataMaintenance(app *qt.QApplication, data *datadb.Store, store *notes.Store,
	host *dataEditorHost,
) (*datamaintenance.Coordinator, func(), error) {
	if store == nil {
		return nil, func() {}, errors.New("notes storage is unavailable; restart runix to retry")
	}
	resources, err := media.Open(data)
	if err != nil {
		return nil, func() {}, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	editors := store.Editors()
	coordinator, err := datamaintenance.Open(ctx, data, resources, datamaintenance.Hooks{
		Ready: func() bool {
			if !editors.MaintenanceReady() {
				return false
			}
			check, stop := context.WithTimeout(ctx, 100*time.Millisecond)
			defer stop()
			ready, checkErr := host.evaluate(check, "dataEditorsReady")
			return checkErr == nil && ready
		},
		Quiesce: func(operation context.Context) (func(), error) {
			allowed, pauseErr := host.evaluate(operation, "pauseDataEditors()")
			if pauseErr != nil || !allowed {
				host.resume()
				if pauseErr != nil {
					return nil, pauseErr
				}
				return nil, errors.New("an editor is busy or has unsaved errors; " +
					"save it, then try Compact Database again")
			}
			resumeNotes, flushErr := editors.Quiesce(operation)
			if flushErr != nil {
				host.resume()
				return nil, flushErr
			}
			return func() { resumeNotes(); host.resume() }, nil
		},
	})
	if err != nil {
		cancel()
		return nil, func() {}, err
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
	// Cancel before joining so a queued GUI readiness request cannot deadlock Quit.
	done := make(chan struct{})
	go func() {
		defer close(done)
		coordinator.Run(ctx, func(err error) {
			fmt.Fprintf(os.Stderr, "Could not finish DATA maintenance: %s\n", err)
		})
	}()
	return coordinator, func() {
		app.RemoveEventFilter(filter)
		filter.Delete()
		cancel()
		<-done
	}, nil
}
