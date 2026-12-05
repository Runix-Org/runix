package appearanceview

import (
	"context"

	"github.com/mappu/miqt/qt6/mainthread"
	"runix/internal/appearance"
)

func (a *Adapter) watchSystemScheme() {
	ctx, cancel := context.WithCancel(context.Background())
	a.schemeCancel = cancel
	a.worker.Add(1)
	go func() {
		defer a.worker.Done()
		watchPortalScheme(ctx, func(scheme appearance.Scheme) {
			mainthread.Start(func() {
				if a.stopped {
					return
				}
				a.portalScheme = scheme
				a.portalReady = true
				a.applySystemScheme()
				a.publish()
			})
		})
	}()
}

func (a *Adapter) applySystemScheme() {
	scheme := a.qtScheme
	if scheme != appearance.LightScheme && scheme != appearance.DarkScheme {
		scheme = a.portalScheme
	}
	if scheme != appearance.LightScheme && scheme != appearance.DarkScheme {
		scheme = appearance.UnknownScheme
	}
	if a.mutationBusy {
		a.pendingScheme = scheme
		a.hasPendingScheme = true
		return
	}
	a.state.SetScheme(scheme)
	a.confirmed = a.state.Snapshot()
	a.invalidatePreview()
}
