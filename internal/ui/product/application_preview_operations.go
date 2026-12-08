package product

import (
	"context"
	"errors"
	"sync"

	"github.com/mappu/miqt/qt6/mainthread"
	"runix/internal/launchable"
	"runix/internal/notifications"
)

type applicationPreviewOperations struct {
	launches *launchAdapter
	target   launchable.Target
	path     string
	reveal   func(context.Context, string) error
	post     func(func())
	busy     bool
	cancel   context.CancelFunc
	workers  sync.WaitGroup
}

func (a *launchAdapter) externalCurrent() bool {
	return (a.commandGuard == nil || a.commandGuard()) && (a.externalGuard == nil || a.externalGuard())
}

func (a *applicationPreviewAdapter) operationCurrent(sequence, revision uint64) bool {
	launches := a.operations.launches
	return !a.stopped && a.preview != nil && a.sequence == sequence && launches != nil &&
		!launches.stopped && launches.visible && launches.interactionRevision == revision
}

func (a *applicationPreviewAdapter) validateOperation() error {
	_, target, ok := a.catalog().Lookup(a.operations.target.Identity.String())
	if !ok || target != a.operations.target {
		return errors.New("application changed; reopen Preview and try again")
	}
	record, err := a.provider.Preview(target.Identity.ItemID, target.Generation)
	if err != nil || record.Entry.Source.Path != a.operations.path {
		return errors.New("application changed; reopen Preview and try again")
	}
	return nil
}

func (a *applicationPreviewAdapter) operate(command applicationPreviewCommand) bool {
	op := &a.operations
	launches := op.launches
	if a.stopped || a.preview == nil || command.Generation != a.sequence || launches == nil ||
		launches.stopped || !launches.visible || command.Instance != launches.screenInstance ||
		op.busy || launches.value.Busy {
		return false
	}
	if err := a.validateOperation(); err != nil {
		a.operationFeedback(command.Action, err)
		return false
	}
	sequence, revision := a.sequence, launches.interactionRevision
	if command.Action == "launch" {
		launches.controller.SetCatalog(a.catalog())
		launches.externalGuard = func() bool { return a.operationCurrent(sequence, revision) }
		if !launches.controller.Submit(op.target.Identity.String(), op.target.Generation, launchable.QueryContext{}) {
			launches.externalGuard = nil
			return false
		}
		return true
	}
	if command.Action != "reveal" || op.reveal == nil {
		return false
	}
	ctx, cancel := context.WithCancel(context.Background())
	op.cancel, op.busy = cancel, true
	target, path := op.target, op.path
	post := op.post
	if post == nil {
		post = mainthread.Start
	}
	a.publish()
	op.workers.Add(1)
	go func() {
		defer op.workers.Done()
		defer cancel()
		// Provider publication and source capture share a lock. Never reselect from live search.
		record, err := a.provider.Preview(target.Identity.ItemID, target.Generation)
		if err != nil || record.Entry.Source.Path != path {
			err = errors.New("application changed; reopen Preview and try again")
		} else {
			err = op.reveal(ctx, path)
		}
		post(func() {
			if a.stopped {
				return
			}
			op.busy, op.cancel = false, nil
			a.publish()
			if a.operationCurrent(sequence, revision) {
				a.operationFeedback("reveal", err)
			}
		})
	}()
	return true
}

func (a *applicationPreviewAdapter) operationFeedback(action string, err error) {
	if a.publisher == nil {
		return
	}
	message := notifications.Message{
		Source: "application-preview", Group: action, Severity: notifications.Success,
		Title: "Desktop file sent to file manager", Persistence: notifications.Ephemeral,
	}
	if err != nil {
		message.Severity = notifications.Error
		message.Persistence = notifications.Persistent
		message.Title = "Could not show desktop file"
		if action == "launch" {
			message.Title = "Could not launch application"
		}
		message.Message = "Reopen Preview and try again."
		if action == "reveal" {
			message.Message = "Check FileManager1 support or reopen Preview, then try again."
		}
		message.SessionDetails = err.Error()
	}
	a.publisher.Create(message)
}

func (o *applicationPreviewOperations) stop() {
	if o.cancel != nil {
		o.cancel()
	}
	o.workers.Wait()
}
