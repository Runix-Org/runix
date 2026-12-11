package product

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"

	"runix/internal/confirmation"
	"runix/internal/launchable"
	"runix/internal/notifications"
	"runix/internal/shortcuts"
	"runix/internal/usage"

	"github.com/mappu/miqt/qt6/mainthread"
)

type groupDeletionSnapshot struct {
	Active  bool   `json:"active"`
	Busy    bool   `json:"busy"`
	GroupID string `json:"group_id"`
}

// groupDeletionAdapter owns a captured decision, not a mutable management selection.
// Its workers join the management adapter before the controller or DATA shuts down.
type groupDeletionAdapter struct {
	management *groupManagementAdapter
	decisions  *confirmation.Service
	history    *usage.Session
	hotkeys    *shortcutAdapter
	publisher  notifications.Publisher
	paused     func() bool
	current    func(string) bool
	changed    func()
	snapshot   groupDeletionSnapshot
	sequence   uint64
	cancel     context.CancelFunc
}

func groupDeletionRequest(capture shortcuts.GroupCapture, source string) confirmation.Request {
	information := "The group's Favorites, alias and global hotkey will be removed. " +
		"Shortcuts and their settings will be kept."
	if len(capture.Members) > 0 {
		if !capture.Group.ShowInRoot && capture.General.ShowInRoot {
			information += "\n\nThese shortcuts will become visible in Root Search."
		}
		if !capture.Group.IncludeInSearch && capture.General.IncludeInSearch {
			information += "\n\nThese shortcuts will become visible in Search Shortcuts."
		}
	}
	return confirmation.Request{
		Kind: confirmation.Destructive, Title: "Delete Shortcut Group?",
		Message:     fmt.Sprintf("%s\n\n%d shortcuts will move to General.", capture.Group.Name, len(capture.Members)),
		Information: information, ConfirmLabel: "Delete Group", CancelLabel: "Cancel",
		Icon: confirmation.DeleteIcon, Source: "shortcut-group-delete:" + source,
	}
}

func sameGroupDeletion(left, right shortcuts.GroupCapture) bool {
	return left.Group == right.Group && left.General == right.General && slices.Equal(left.Members, right.Members)
}

func (a *groupDeletionAdapter) request(id string, revision int64, source string) {
	if a.snapshot.Active || a.snapshot.Busy || source == "" || a.paused() || !a.current(source) {
		return
	}
	capture, err := a.management.provider.CaptureGroup(id)
	if err != nil || capture.Group.System || capture.Group.Revision != revision {
		return
	}
	ctx, cancel := context.WithCancel(a.management.ctx)
	ticket, err := a.decisions.Submit(ctx, groupDeletionRequest(capture, source))
	if err != nil {
		cancel()
		return
	}
	a.sequence++
	sequence := a.sequence
	a.cancel = cancel
	a.snapshot = groupDeletionSnapshot{Active: true, GroupID: id}
	a.management.publish()
	a.changed()
	a.management.workers.Add(1)
	go func() {
		defer a.management.workers.Done()
		outcome := <-ticket.Result
		mainthread.Start(func() {
			if a.management.stopped || a.sequence != sequence {
				return
			}
			a.cancel = nil
			cancel()
			a.snapshot.Active = false
			if outcome != confirmation.Confirmed {
				a.snapshot = groupDeletionSnapshot{}
				a.management.publish()
				return
			}
			latest, captureErr := a.management.provider.CaptureGroup(id)
			if a.paused() || !a.current(source) || captureErr != nil || !sameGroupDeletion(capture, latest) {
				a.snapshot = groupDeletionSnapshot{}
				a.report(false, shortcuts.ErrConflict)
				a.management.publish()
				return
			}
			a.snapshot.Busy = true
			a.management.publish()
			a.remove(sequence, capture)
		})
	}()
}

func (a *groupDeletionAdapter) remove(sequence uint64, capture shortcuts.GroupCapture) {
	a.management.workers.Add(1)
	go func() {
		defer a.management.workers.Done()
		identity := launchable.Identity{ProviderID: "runix", ItemID: shortcuts.GroupCommandID(capture.Group.ID)}
		committed, err := a.history.RetirePreferences(a.management.ctx, identity, func() (bool, error) {
			return a.hotkeys.retireCommand(a.management.ctx, identity,
				func(hook func(context.Context, *sql.Tx) error) error {
					return a.management.provider.DeleteGroupAndMove(a.management.ctx, capture, hook)
				})
		})
		mainthread.Start(func() {
			if a.management.stopped || a.sequence != sequence {
				return
			}
			a.snapshot = groupDeletionSnapshot{}
			a.report(committed, err)
			a.management.publish()
		})
	}()
}

func (a *groupDeletionAdapter) report(committed bool, err error) {
	message := notifications.Message{
		Source: "shortcut-groups", Group: "delete", Severity: notifications.Success,
		Title: "Shortcut group deleted",
	}
	if err != nil {
		message.Severity = notifications.Error
		message.SessionDetails = err.Error()
		if committed {
			message.Title = "Group deleted; cleanup needs attention"
			message.Message = "Shortcuts moved to General. " +
				"Review global hotkeys and use the available recovery actions."
		} else {
			message.Title = "Could not delete shortcut group"
			message.Message = "The group and its shortcuts were not changed. Open Delete Group again to retry."
			if errors.Is(err, shortcuts.ErrConflict) {
				message.Message = "The group, its shortcuts or General changed. " +
					"Open Delete Group again to review the changes."
			}
		}
	}
	a.publisher.Create(message)
}

func (a *groupDeletionAdapter) retiring(destination string) bool {
	id, group := shortcuts.GroupIDFromCommand(destination)
	return group && a.snapshot.Busy && id == a.snapshot.GroupID
}
