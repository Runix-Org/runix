package product

import (
	"context"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/qml"
	"runix/internal/ui/launcher"
)

// Register a resource as soon as installation succeeds. Within each phase,
// later consumers release their references before earlier dependencies stop.
type cleanupStack []func()

func (s *cleanupStack) add(cleanup func()) { *s = append(*s, cleanup) }

func (s *cleanupStack) run() {
	for i := len(*s) - 1; i >= 0; i-- {
		(*s)[i]()
	}
	*s = nil
}

// productLifetime is confined to the GUI thread. aboutToQuit stops delivery
// while windows are still alive; returning from Run also destroys native objects.
// A partial installation follows exactly the same path as a normal exit.
type productLifetime struct {
	cancel      context.CancelFunc
	stopped     bool
	engine      *qml.QQmlApplicationEngine
	launcher    *launcher.Adapter
	admission   cleanupStack // Entry points, in-flight launches and DATA maintenance.
	adapters    cleanupStack // Join model workers while their services and QML are alive.
	services    cleanupStack // Stop domain workers before the last queued Qt callbacks.
	afterEngine cleanupStack // Release standalone models, then QApplication and its backing stores.
}

func (p *productLifetime) isStopped() bool { return p.stopped }

func (p *productLifetime) stop() {
	if p.stopped {
		return
	}
	p.stopped = true
	p.cancel()
	p.admission.run()
	p.adapters.run()
	p.services.run()
	if p.launcher != nil {
		// Stop also drains MetaCall events; all other producers must already be joined.
		p.launcher.Stop()
	}
	if p.engine != nil {
		qt.QCoreApplication_SendPostedEvents2(nil, int(qt.QEvent__MetaCall))
	}
}

func (p *productLifetime) close() {
	p.stop()
	if p.engine != nil {
		p.engine.Delete()
	}
	p.afterEngine.run()
}
