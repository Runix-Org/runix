package product

import (
	"context"
	"encoding/json"
	"runtime"

	"runix/internal/launchable"
	"runix/internal/notifications"
	"runix/internal/ui/launcher"
	"runix/internal/ui/searchview"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/mainthread"
	"github.com/mappu/miqt/qt6/qml"
)

// launchAdapter keeps Qt presentation and window policy outside the launch controller.
type launchAdapter struct {
	controller          *launchable.LaunchController
	model               *qt.QAbstractListModel
	notifications       notifications.Publisher
	commandGuard        func() bool
	directNotes         bool
	commandActivated    func(string)
	itemAdmission       func() bool
	prepareNavigation   func(context.Context, string) error
	finishNavigation    func()
	navigationReady     func()
	screenInstance      uint64
	interactionRevision uint64
	visible             bool
	externalGuard       func() bool
	stopped             bool
	value               struct {
		Busy bool `json:"busy"`
	}
}

func installLaunch(
	engine *qml.QQmlApplicationEngine, results *searchview.Adapter, lifecycle *launcher.Adapter,
	registry *launchable.Registry, publisher notifications.Publisher,
) *launchAdapter {
	a := &launchAdapter{model: qt.NewQAbstractListModel2(engine.QObject), notifications: publisher}
	const snapshotRole = int(qt.UserRole) + 1
	const commandRole = snapshotRole + 1
	a.model.OnRowCount(func(parent *qt.QModelIndex) int {
		if parent.IsValid() {
			return 0
		}
		return 1
	})
	a.model.OnRoleNames(func(_ func() map[int][]byte) map[int][]byte {
		return map[int][]byte{snapshotRole: []byte("snapshot"), commandRole: []byte("command")}
	})
	a.model.OnData(func(index *qt.QModelIndex, role int) *qt.QVariant {
		if !index.IsValid() || index.Row() != 0 || role != snapshotRole {
			return qt.NewQVariant()
		}
		data, _ := json.Marshal(a.value)
		return qt.NewQVariant14(string(data))
	})
	a.model.OnFlags(func(super func(*qt.QModelIndex) qt.ItemFlag, index *qt.QModelIndex) qt.ItemFlag {
		return super(index) | qt.ItemIsEditable
	})
	a.model.OnSetData(func(_ func(*qt.QModelIndex, *qt.QVariant, int) bool,
		index *qt.QModelIndex, value *qt.QVariant, role int,
	) bool {
		if a.stopped || !index.IsValid() || index.Row() != 0 || role != commandRole {
			return false
		}
		var command struct {
			Action   string `json:"action"`
			Visible  bool   `json:"visible"`
			ID       string `json:"id"`
			Instance uint64 `json:"instance"`
		}
		if json.Unmarshal([]byte(value.ToString()), &command) != nil {
			return false
		}
		switch command.Action {
		case "visibility":
			if a.visible != command.Visible {
				a.visible = command.Visible
				a.interactionRevision++
			}
			a.controller.VisibilityChanged(command.Visible)
		case "screen":
			if a.screenInstance != command.Instance {
				a.screenInstance = command.Instance
				a.interactionRevision++
			}
		case "navigation-ready":
			if a.navigationReady != nil {
				ready := a.navigationReady
				a.navigationReady = nil
				ready()
			}
		case "runix-command":
			catalog := registry.Catalog()
			id := (launchable.Identity{ProviderID: "runix", ItemID: command.ID}).String()
			_, target, ok := catalog.Lookup(id)
			if !ok {
				return false
			}
			a.controller.SetCatalog(catalog)
			return a.controller.Submit(id, target.Generation, launchable.QueryContext{})
		case "notifications-history", "notes-search", "notes-create", "notes-open-last", "note":
			catalog := registry.Catalog()
			identity := launchable.Identity{ProviderID: "runix", ItemID: command.Action}
			if command.Action == "note" {
				identity = launchable.Identity{ProviderID: "note", ItemID: command.ID}
			}
			id := identity.String()
			_, target, ok := catalog.Lookup(id)
			if !ok {
				return false
			}
			if a.value.Busy {
				return false
			}
			a.controller.SetCatalog(catalog)
			a.directNotes = command.Action != "notifications-history"
			if !a.controller.Submit(id, target.Generation, launchable.QueryContext{}) {
				a.directNotes = false
				return false
			}
			return true
		default:
			return false
		}
		return true
	})
	changed := func(outcome launchable.LaunchOutcome) {
		if a.stopped {
			return
		}
		current := a.externalCurrent()
		fromDetail := a.externalGuard != nil
		if !outcome.State.Busy {
			a.directNotes = false
			a.commandGuard = nil
			a.navigationReady = nil
			a.commandActivated = nil
			a.externalGuard = nil
			if a.finishNavigation != nil {
				a.finishNavigation()
			}
		}
		a.value.Busy = outcome.State.Busy
		if outcome.State.Phase == "failed" && current {
			if a.notifications != nil {
				message := notifications.Message{
					Source: "launch", Group: "execution", Severity: notifications.Error,
					Title: "Could not launch item", SessionDetails: outcome.State.Error,
				}
				if fromDetail {
					message.Message = "Reopen Preview and try again."
				}
				a.notifications.Create(message)
			}
		}
		results.SetActivationEnabled(!outcome.State.Busy)
		parent := qt.NewQModelIndex()
		defer parent.Delete()
		index := a.model.Index(0, 0, parent)
		runtime.SetFinalizer(index, nil)
		defer index.Delete()
		a.model.DataChanged(index, index)
		if outcome.Hide && current {
			lifecycle.HideAfterLaunch()
		}
	}
	a.controller = launchable.NewLaunchController(func(ctx context.Context, target launchable.Target) (
		launchable.ExecutionResult, error,
	) {
		result, err := registry.Execute(ctx, target)
		if err == nil && a.prepareNavigation != nil && result.Navigation != "" {
			err = a.prepareNavigation(ctx, result.Navigation)
		}
		return result, err
	}, mainthread.Start, changed)
	results.SetSelectionHandler(func(id string) {
		// A background Root refresh cannot retarget an explicit Notes command.
		// Root row activations still require their original live selection.
		if !a.directNotes {
			a.controller.Select(id)
		}
	})
	lifecycle.SetBeforeShow(func() {
		if a.controller.BeforeShow() {
			results.Reset()
		} else {
			results.RefreshCatalog(false)
		}
	})
	engine.RootContext().SetContextProperty("launchState", a.model.QObject)
	return a
}

func (a *launchAdapter) stop() {
	if a.stopped {
		return
	}
	a.stopped = true
	a.controller.Stop()
}
