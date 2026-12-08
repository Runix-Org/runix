package product

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"strings"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/qml"
	"runix/internal/commands"
	"runix/internal/launchable"
	"runix/internal/settingsnavigation"
	"runix/internal/ui/launcher"
	"runix/internal/ui/notesview"
	"runix/internal/usage"
)

// navigationAdapter owns command-to-QML routing and Notes handoff policy.
type navigationAdapter struct {
	engine  *qml.QQmlApplicationEngine
	root    *qt.QObject
	stopped func() bool
	notes   *notesview.Adapter
	history *usage.Session
	catalog func() *launchable.Catalog
}

func (n *navigationAdapter) prepareNotes(ctx context.Context, destination string) error {
	if isNotesDestination(destination) {
		return n.notes.Prepare(ctx, destination)
	}
	return nil
}

func (n *navigationAdapter) finishNotes() {
	n.notes.CancelPrepared("")
}

func isNotesDestination(destination string) bool {
	return strings.HasPrefix(destination, "notes-") || strings.HasPrefix(destination, "note:")
}

func (n *navigationAdapter) itemHotkeyAllowed() bool {
	if n.stopped() {
		return false
	}
	expression := qml.NewQQmlExpression2(n.engine.RootContext(), n.root,
		`screenEntryAllowed("", true) && !inputComposing`)
	defer expression.Delete()
	value := expression.Evaluate()
	runtime.SetFinalizer(value, nil)
	defer value.Delete()
	return !expression.HasError() && value.ToBool()
}

func (n *navigationAdapter) command(destination string) bool {
	if n.stopped() {
		return false
	}
	qmlMethod := ""
	if isNotesDestination(destination) {
		guardDestination := destination
		if destination == "notes-open-last" && n.notes.PreparedID() == "" {
			guardDestination = "notes-search"
		}
		guard := qml.NewQQmlExpression2(n.engine.RootContext(), n.root,
			fmt.Sprintf("canOpenNotesFromCommand(%q)", guardDestination))
		allowed := guard.Evaluate()
		runtime.SetFinalizer(allowed, nil)
		canOpen := !guard.HasError() && allowed.ToBool()
		allowed.Delete()
		guard.Delete()
		if !canOpen {
			return false
		}
		notesType := "notes-list"
		if n.notes.PreparedID() != "" {
			notesType = "notes-editor"
		}
		qmlMethod = fmt.Sprintf("openPreparedNotes(%q, %q)", notesType, n.notes.PreparedID())
	}
	switch destination {
	case "settings":
		qmlMethod = "openSettingsFromCommand()"
	case "create-shortcut":
		qmlMethod = "openShortcutFormFromCommand()"
	case "notifications-history":
		qmlMethod = "openNotificationsHistoryFromCommand()"
	case "translate":
		qmlMethod = "openTranslateFromCommand()"
	default:
		if qmlMethod == "" {
			return false
		}
	}
	expression := qml.NewQQmlExpression2(n.engine.RootContext(), n.root, qmlMethod)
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
	opened := value.ToBool()
	if opened && isNotesDestination(destination) && !n.notes.CommitNavigation(destination) {
		rollback := qml.NewQQmlExpression2(n.engine.RootContext(), n.root, "popScreen(currentScreen.id)")
		result := rollback.Evaluate()
		runtime.SetFinalizer(result, nil)
		result.Delete()
		rollback.Delete()
		return false
	}
	if opened && destination == "notes-open-last" {
		id := (launchable.Identity{ProviderID: "note", ItemID: n.notes.CurrentID()}).String()
		if _, target, ok := n.catalog().Lookup(id); ok {
			n.history.Success(launchable.Activation{Target: target, Query: launchable.QueryContext{
				EventRevision: n.history.NextLearningRevision(),
			}})
		}
	}
	return opened
}

func (n *navigationAdapter) settingsRoute(section string) bool {
	if n.stopped() {
		return false
	}
	if _, err := settingsnavigation.ParseDestination(section); err != nil {
		return false
	}
	expression := qml.NewQQmlExpression2(n.engine.RootContext(), n.root,
		fmt.Sprintf("requestSettingsRoute(%q)", section))
	defer expression.Delete()
	value := expression.Evaluate()
	runtime.SetFinalizer(value, nil)
	defer value.Delete()
	return !expression.HasError() && value.ToBool()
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
