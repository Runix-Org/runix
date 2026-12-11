package product

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/mainthread"
	"github.com/mappu/miqt/qt6/qml"
	"runix/internal/commands"
	"runix/internal/confirmation"
	"runix/internal/launchable"
	"runix/internal/settingsnavigation"
	"runix/internal/shortcuts"
	"runix/internal/ui/launcher"
	"runix/internal/ui/notesview"
	"runix/internal/usage"
)

// navigationAdapter owns command-to-QML routing and guarded session replacement.
type navigationAdapter struct {
	root      *qt.QObject
	stopped   func() bool
	notes     *notesview.Adapter
	history   *usage.Session
	catalog   func() *launchable.Catalog
	lifecycle *launcher.Adapter
	launches  *launchAdapter
	shortcuts *shortcutFormAdapter
	groupForm *groupFormAdapter
	groups    *shortcuts.Provider
	deletion  *groupDeletionAdapter
	aliases   *aliasAdapter
	decisions *confirmation.Service
	ctx       context.Context
	cancel    context.CancelFunc
	workers   sync.WaitGroup
}

func (n *navigationAdapter) stop() {
	n.cancel()
	n.workers.Wait()
	n.notes.CancelReplacement()
}

func (n *navigationAdapter) prepareNotes(ctx context.Context, destination string) error {
	if isNotesDestination(destination) {
		return n.notes.Prepare(ctx, destination)
	}
	return nil
}

func (n *navigationAdapter) finishNotes() {
	n.notes.CancelPrepared("")
	n.notes.CancelReplacement()
}

func isNotesDestination(destination string) bool {
	return strings.HasPrefix(destination, "notes-") || strings.HasPrefix(destination, "note:")
}

func (n *navigationAdapter) evaluate(source string) bool {
	if n.stopped() {
		return false
	}
	// Component IDs belong to the object's QML context, not the engine's outer context.
	expression := qml.NewQQmlExpression2(qml.QQmlEngine_ContextForObject(n.root), n.root, source)
	defer expression.Delete()
	value := expression.Evaluate()
	runtime.SetFinalizer(value, nil)
	defer value.Delete()
	if expression.HasError() {
		qmlError := expression.Error()
		runtime.SetFinalizer(qmlError, nil)
		defer qmlError.Delete()
		fmt.Fprintf(os.Stderr, "internal command navigation failed: %s\n", qmlError.ToString())
		return false
	}
	return value.ToBool()
}

func (n *navigationAdapter) afterDecision(continueNavigation func()) {
	if n.evaluate("!confirmationActive && !nativePopupActive") {
		continueNavigation()
	} else {
		n.launches.navigationReady = continueNavigation
	}
}

func (n *navigationAdapter) itemHotkeyAllowed() bool {
	return n.evaluate(`screenEntryAllowed("", true) && !inputComposing`)
}

func (n *navigationAdapter) command(destination string, intent launchable.NavigationIntent,
	valid func() bool, complete func(bool),
) {
	if !valid() || !n.groupDestinationCurrent(destination) {
		complete(false)
		return
	}
	if intent != launchable.NavigationRoot || destination == "settings" {
		complete(n.openChild(destination))
		return
	}
	typeID, domain := navigationScreen(destination, n.notes.PreparedID())
	if typeID == "" {
		complete(false)
		return
	}
	allowed := fmt.Sprintf("rootTargetAllowed(%q, %q, %q)", destination, typeID, domain)
	if !n.evaluate(allowed) || isNotesDestination(destination) && !n.notes.CanCommitNavigation(destination) {
		complete(false)
		return
	}
	form := n.shortcuts.state.Snapshot()
	groupForm := n.groupForm.state.Snapshot()
	alias := n.aliases.editor
	interaction := n.launches.interactionRevision
	current := func() bool {
		if !valid() || n.stopped() || n.launches.interactionRevision != interaction ||
			!n.groupDestinationCurrent(destination) {
			return false
		}
		live := n.shortcuts.state.Snapshot()
		liveGroup := n.groupForm.state.Snapshot()
		a := n.aliases.editor
		return live.Active == form.Active && live.Instance == form.Instance && live.Revision == form.Revision &&
			!live.Busy && !live.Deletion.Active && !live.Deletion.Busy &&
			liveGroup.Active == groupForm.Active && liveGroup.Instance == groupForm.Instance &&
			liveGroup.Revision == groupForm.Revision && !liveGroup.Busy &&
			a.active == alias.active && a.instance == alias.instance && a.revision == alias.revision &&
			a.operation == 0 && !n.aliases.history.Aliases().Operation().Pending
	}
	open := func() {
		if !current() {
			complete(false)
			return
		}
		n.evaluate("prepareConfirmation(window)")
		n.notes.GuardReplacement(current, func(approved bool) {
			if !approved || !current() {
				complete(false)
				return
			}
			ready := func() bool { return current() && n.evaluate(allowed) }
			install := func() bool {
				if !ready() || isNotesDestination(destination) && !n.notes.CanCommitNavigation(destination) {
					return false
				}
				if !n.notes.CommitReplacement() {
					return false
				}
				n.evaluate("beginRootReplacement()")
				if form.Active {
					n.shortcuts.cancelLeave()
					n.shortcuts.state.Discard(form.Instance, form.Revision)
					if n.shortcuts.previewCancel != nil {
						n.shortcuts.previewCancel()
					}
				}
				if groupForm.Active {
					n.groupForm.cancelLeave()
					n.groupForm.state.Discard(groupForm.Instance, groupForm.Revision)
					n.groupForm.publish()
				}
				if alias.active {
					n.aliases.cancelExit()
					n.aliases.editor = aliasEditor{instance: alias.instance, completed: alias.completed}
				}
				if destination == "create-shortcut" {
					n.shortcuts.command(shortcutFormCommand{Action: "open"})
					domain = fmt.Sprint(n.shortcuts.state.Snapshot().Instance)
				}
				if isNotesDestination(destination) && !n.notes.CommitNavigation(destination) {
					n.evaluate("replacingSession = false")
					return false
				}
				opened := n.evaluate(fmt.Sprintf("installNavigationRoot(%q, %q, %q)", destination, typeID, domain))
				n.shortcuts.publish()
				n.aliases.publish()
				if opened {
					n.countLastNote(destination)
				}
				return opened
			}
			n.afterDecision(func() {
				if !n.lifecycle.RequestRootNavigation(ready, install, complete) {
					complete(false)
				}
			})
		})
	}
	start := func() {
		if (!form.Active || !form.Dirty) && (!groupForm.Active || !groupForm.Dirty) &&
			(!alias.active || !aliasDirty(alias.baseline, alias.text)) {
			open()
			return
		}
		n.evaluate("prepareConfirmation(window)")
		ticket, err := n.decisions.Submit(n.ctx, confirmation.Request{
			Kind: confirmation.Warning, Title: "Discard unsaved changes?",
			Message: "Your form changes will not be saved.", ConfirmLabel: "Discard changes",
			CancelLabel: "Cancel", Icon: confirmation.WarningIcon, Source: "launcher-navigation",
		})
		if err != nil {
			complete(false)
			return
		}
		n.workers.Add(1)
		go func() {
			defer n.workers.Done()
			outcome := <-ticket.Result
			mainthread.Start(func() {
				if n.stopped() {
					return
				}
				if outcome != confirmation.Confirmed || !current() {
					complete(false)
					return
				}
				n.afterDecision(open)
			})
		}()
	}
	needsDecisionHost := form.Active && form.Dirty || groupForm.Active && groupForm.Dirty ||
		alias.active && aliasDirty(alias.baseline, alias.text) ||
		n.notes.CurrentID() != ""
	if !n.launches.visible && needsDecisionHost {
		instance := n.launches.screenInstance
		if !n.lifecycle.RequestRootNavigation(current, func() bool { return current() }, func(shown bool) {
			if !shown || !n.launches.visible || n.launches.screenInstance != instance ||
				n.launches.interactionRevision != interaction+1 {
				complete(false)
				return
			}
			interaction = n.launches.interactionRevision
			if !current() {
				complete(false)
				return
			}
			start()
		}) {
			complete(false)
		}
		return
	}
	start()
}

func (n *navigationAdapter) groupDestinationCurrent(destination string) bool {
	id, group := shortcuts.GroupIDFromCommand(destination)
	if !group {
		return true
	}
	if n.deletion != nil && n.deletion.retiring(destination) {
		return false
	}
	if n.groups == nil {
		return false
	}
	_, err := n.groups.CaptureGroup(id)
	return err == nil
}

func navigationScreen(destination, noteID string) (string, string) {
	switch destination {
	case "create-shortcut":
		return "shortcut-form", ""
	case "shortcuts-groups-manage":
		return "shortcut-groups", ""
	case "notifications-history", "translate":
		return destination, ""
	case "applications-search":
		return "applications-search", ""
	case "commands-search":
		return "commands-search", ""
	case "shortcuts-search":
		return "shortcuts-search", ""
	default:
		if groupID, ok := shortcuts.GroupIDFromCommand(destination); ok {
			return "shortcuts-search", groupID
		}
		if isNotesDestination(destination) {
			if noteID != "" {
				return "notes-editor", noteID
			}
			return "notes-list", ""
		}
		return "", ""
	}
}

func (n *navigationAdapter) openChild(destination string) bool {
	qmlMethod := ""
	if !n.groupDestinationCurrent(destination) {
		return false
	}
	if isNotesDestination(destination) {
		guardDestination := destination
		if destination == "notes-open-last" && n.notes.PreparedID() == "" {
			guardDestination = "notes-search"
		}
		if !n.evaluate(fmt.Sprintf("canOpenNotesFromCommand(%q)", guardDestination)) {
			return false
		}
		typeID, domain := navigationScreen(destination, n.notes.PreparedID())
		qmlMethod = fmt.Sprintf("openPreparedNotes(%q, %q)", typeID, domain)
	}
	switch destination {
	case "settings":
		qmlMethod = "openSettingsFromCommand()"
	case "shortcuts-groups-manage":
		qmlMethod = "openShortcutGroupsFromCommand()"
	case "create-shortcut":
		qmlMethod = "openShortcutFormFromCommand()"
	case "notifications-history":
		qmlMethod = "openNotificationsHistoryFromCommand()"
	case "translate":
		qmlMethod = "openTranslateFromCommand()"
	case "applications-search":
		qmlMethod = "openApplicationsSearchFromCommand()"
	case "commands-search":
		qmlMethod = "openCommandsSearchFromCommand()"
	case "shortcuts-search":
		qmlMethod = "openShortcutsSearchFromCommand()"
	default:
		if groupID, ok := shortcuts.GroupIDFromCommand(destination); ok {
			qmlMethod = fmt.Sprintf("openShortcutsSearchFromCommand(%q)", groupID)
		}
		if qmlMethod == "" {
			return false
		}
	}
	opened := n.evaluate(qmlMethod)
	if opened && isNotesDestination(destination) && !n.notes.CommitNavigation(destination) {
		n.evaluate("popScreen(currentScreen.id)")
		return false
	}
	if opened && destination != "settings" {
		n.evaluate(fmt.Sprintf("setScreenDestination(%q)", destination))
	}
	if opened {
		n.countLastNote(destination)
	}
	return opened
}

func (n *navigationAdapter) countLastNote(destination string) {
	if destination != "notes-open-last" {
		return
	}
	id := (launchable.Identity{ProviderID: "note", ItemID: n.notes.CurrentID()}).String()
	if _, target, ok := n.catalog().Lookup(id); ok {
		n.history.Success(launchable.Activation{Target: target, Query: launchable.QueryContext{
			EventRevision: n.history.NextLearningRevision(),
		}})
	}
}

func (n *navigationAdapter) settingsRoute(section string) bool {
	if _, err := settingsnavigation.ParseDestination(section); err != nil {
		return false
	}
	return n.evaluate(fmt.Sprintf("requestSettingsRoute(%q)", section))
}

func handleActivationRequest(lifecycle *launcher.Adapter) func(context.Context, commands.Request) (func(), error) {
	return func(requestContext context.Context, request commands.Request) (func(), error) {
		if err := requestContext.Err(); err != nil {
			return nil, err
		}
		operation, err := commands.Resolve(request)
		if err != nil {
			return nil, err
		}
		if operation == "noop" {
			return func() {}, nil
		}
		return lifecycle.EnqueueAfterReply(operation)
	}
}
