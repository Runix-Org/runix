// Package storagesettings adapts coordinated DATA maintenance to QML.
package storagesettings

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/mainthread"
	"github.com/mappu/miqt/qt6/qml"
	"runix/internal/confirmation"
	"runix/internal/datadb"
	"runix/internal/datamaintenance"
	"runix/internal/notifications"
)

const (
	snapshotRole = int(qt.UserRole) + 1 + iota
	commandRole
)

type state struct {
	Automatic         bool                   `json:"automatic"`
	Ready             bool                   `json:"ready"`
	Busy              bool                   `json:"busy"`
	Error             string                 `json:"error"`
	ErrorOperation    string                 `json:"errorOperation"`
	Feedback          string                 `json:"feedback"`
	FeedbackOperation string                 `json:"feedbackOperation"`
	Operation         string                 `json:"operation"`
	StatusText        string                 `json:"statusText"`
	Stats             datadb.Snapshot        `json:"stats"`
	StatsReady        bool                   `json:"statsReady"`
	StatsStale        bool                   `json:"statsStale"`
	Status            datamaintenance.Status `json:"status"`
	Path              string                 `json:"path"`
	Diagnostics       string                 `json:"diagnostics"`
	SnapshotTime      string                 `json:"snapshotTime"`
	LastSuccess       string                 `json:"lastSuccess"`
	Maintenance       string                 `json:"maintenance"`
}

type command struct {
	Action  string `json:"action"`
	Enabled bool   `json:"enabled"`
}

// Adapter owns its model and operation workers; stop it before tearing down the coordinator.
type Adapter struct {
	coordinator   *datamaintenance.Coordinator
	confirmations *confirmation.Service
	publisher     notifications.Publisher
	initialErr    error
	model         *qt.QAbstractListModel
	value         state
	encoded       string
	ctx           context.Context
	cancel        context.CancelFunc
	workers       sync.WaitGroup
	busy          atomic.Bool
	stopped       atomic.Bool
}

// Install exposes storageSettingsState. initialErr prevents an unavailable DATA owner from appearing empty.
func Install(engine *qml.QQmlApplicationEngine, coordinator *datamaintenance.Coordinator, initialErr error,
	confirmations *confirmation.Service,
) (*Adapter, error) {
	if engine == nil {
		return nil, errors.New("storage settings require a QML engine")
	}
	if coordinator == nil && initialErr == nil {
		return nil, errors.New("storage settings require a maintenance coordinator")
	}
	ctx, cancel := context.WithCancel(context.Background())
	a := &Adapter{
		coordinator: coordinator, confirmations: confirmations, initialErr: initialErr,
		model: qt.NewQAbstractListModel(), ctx: ctx, cancel: cancel,
	}
	runtime.SetFinalizer(a.model, nil)
	a.value = state{
		Automatic: coordinator != nil && coordinator.Automatic(), Ready: initialErr == nil,
		Error: errorText(initialErr), ErrorOperation: "storage", Path: "Not available",
	}
	if coordinator != nil {
		a.value.Path = privatePath(coordinator.FilePath())
		a.watch()
	}
	a.model.OnRowCount(func(parent *qt.QModelIndex) int {
		if parent != nil && parent.IsValid() {
			return 0
		}
		return 1
	})
	a.model.OnRoleNames(func(_ func() map[int][]byte) map[int][]byte {
		return map[int][]byte{snapshotRole: []byte("snapshot"), commandRole: []byte("command")}
	})
	a.model.OnData(func(index *qt.QModelIndex, role int) *qt.QVariant {
		if index == nil || !index.IsValid() || index.Row() != 0 || role != snapshotRole {
			return qt.NewQVariant()
		}
		return qt.NewQVariant14(a.encoded)
	})
	a.model.OnFlags(func(super func(*qt.QModelIndex) qt.ItemFlag, index *qt.QModelIndex) qt.ItemFlag {
		return super(index) | qt.ItemIsEditable
	})
	a.model.OnSetData(func(_ func(*qt.QModelIndex, *qt.QVariant, int) bool, index *qt.QModelIndex,
		value *qt.QVariant, role int,
	) bool {
		if a.stopped.Load() || index == nil || !index.IsValid() || index.Row() != 0 || role != commandRole {
			return false
		}
		var request command
		if json.Unmarshal([]byte(value.ToString()), &request) != nil {
			return false
		}
		a.dispatch(request)
		return true
	})
	a.publish()
	engine.RootContext().SetContextProperty("storageSettingsState", a.model.QObject)
	return a, nil
}

// SetNotifications connects operation feedback to the product's shared notification lifetime.
func (a *Adapter) SetNotifications(publisher notifications.Publisher) { a.publisher = publisher }

func errorText(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, datadb.ErrMaintenanceBusy) {
		return "Storage maintenance is already running."
	}
	return privateText(err.Error())
}

func (a *Adapter) publish() {
	if !a.value.Busy {
		a.value.StatusText = ""
	} else if a.value.StatusText == "" {
		a.value.StatusText = operationText(a.value.Operation)
	}
	a.value.Maintenance = maintenanceText(a.value.Status)
	if a.coordinator == nil {
		a.value.Maintenance = "Not available"
	}
	a.value.SnapshotTime = storageTime(a.value.Stats.At)
	a.value.LastSuccess = storageTime(a.value.Status.LastSuccess)
	if a.value.Status.LastSuccess.IsZero() {
		a.value.LastSuccess = "No successful maintenance this session"
	}
	a.value.Diagnostics = diagnostics(a.value)
	encoded, err := json.Marshal(a.value)
	if err != nil {
		return
	}
	a.encoded = string(encoded)
	parent := qt.NewQModelIndex()
	runtime.SetFinalizer(parent, nil)
	defer parent.Delete()
	index := a.model.Index(0, 0, parent)
	runtime.SetFinalizer(index, nil)
	defer index.Delete()
	a.model.DataChanged(index, index)
}

func (a *Adapter) dispatch(request command) {
	if request.Action == "copy-diagnostics" {
		qt.QGuiApplication_Clipboard().SetText(a.value.Diagnostics)
		a.notify("Diagnostics copied", "", nil, notifications.Ephemeral, notifications.Success)
		return
	}
	if a.coordinator == nil || a.initialErr != nil {
		a.setError(a.initialErr)
		return
	}
	switch request.Action {
	case "refresh":
		a.refresh()
	case "automatic":
		a.start("automatic", func(ctx context.Context) (string, error) {
			return "", a.coordinator.SetAutomatic(ctx, request.Enabled)
		})
	case "collect":
		a.start("collect", func(ctx context.Context) (string, error) {
			result, err := a.coordinator.Collect(ctx)
			if err != nil {
				return "", err
			}
			if result.Bytes == 0 {
				return "No unused images to remove.", nil
			}
			return fmt.Sprintf("Removed %s of unused images.", formatBytes(result.Bytes)), nil
		})
	case "compact":
		a.confirmCompact()
	case "optimize":
		a.optimize()
	}
}

func (a *Adapter) setError(err error) {
	a.value.Error, a.value.ErrorOperation, a.value.Feedback = errorText(err), "storage", ""
	a.notify("Could not read storage", "", err, notifications.Persistent, notifications.Error)
	a.publish()
}

func (a *Adapter) refresh() {
	if a.coordinator == nil || a.initialErr != nil {
		a.setError(a.initialErr)
		return
	}
	a.start("refresh", func(context.Context) (string, error) { return "", nil })
}

func (a *Adapter) finish(name, message string, err error, report *datamaintenance.Report) {
	mainthread.Start(func() {
		if a.stopped.Load() {
			return
		}
		a.busy.Store(false)
		a.value.Busy, a.value.Operation = false, ""
		a.value.Error, a.value.ErrorOperation = errorText(err), name
		if name != "refresh" && name != "automatic" {
			a.value.Feedback, a.value.FeedbackOperation = message, name
		}
		a.value.Status, a.value.Automatic = a.coordinator.Status(), a.coordinator.Automatic()
		if report != nil {
			a.value.Stats, a.value.StatsReady, a.value.StatsStale = report.Database, true, false
		} else {
			a.value.StatsStale = a.value.StatsReady
		}
		if err != nil {
			a.notify(failureTitle(name), message, err, notifications.Persistent, notifications.Error)
		} else if message != "" {
			a.notify(message, "", nil, notifications.Persistent, notifications.Success)
		}
		a.publish()
	})
}

type operation func(context.Context) (string, error)

func (a *Adapter) start(name string, work operation) {
	if !a.busy.CompareAndSwap(false, true) {
		if name != "refresh" {
			a.notify("Storage maintenance is already running.", "", nil, notifications.Ephemeral, notifications.Info)
		}
		return
	}
	a.value.Busy, a.value.Operation, a.value.Error = true, name, ""
	a.value.StatusText = ""
	a.publish()
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		message, err := work(a.ctx)
		var report *datamaintenance.Report
		if value, snapErr := a.coordinator.Snapshot(a.ctx); snapErr == nil {
			report = &value
		} else {
			err = errors.Join(err, snapErr)
		}
		a.finish(name, message, err, report)
	}()
}

func (a *Adapter) progress(text string) {
	mainthread.Start(func() {
		if !a.stopped.Load() {
			a.value.StatusText = text
			a.publish()
		}
	})
}

func (a *Adapter) watch() {
	changes, unsubscribe := a.coordinator.Subscribe()
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		defer unsubscribe()
		for {
			select {
			case <-a.ctx.Done():
				return
			case _, ok := <-changes:
				if !ok {
					return
				}
				mainthread.Start(func() {
					if a.stopped.Load() {
						return
					}
					status := a.coordinator.Status()
					if a.value.Busy && status.Pending && status.Operation == "Compacting database…" {
						a.value.StatusText = status.Operation
					}
					a.value.Status = status
					a.publish()
					if !status.Pending && !a.value.Busy {
						a.refresh()
					}
				})
			}
		}
	}()
}

func (a *Adapter) notify(title, message string, err error, persistence notifications.Persistence,
	severity notifications.Severity,
) {
	if a.publisher == nil || a.stopped.Load() {
		return
	}
	if err != nil {
		severity = notifications.Error
		message = messageWithReason(message, errorText(err))
	}
	a.publisher.Create(notifications.Message{
		Source: "storage", Title: title, Message: message, Severity: severity, Persistence: persistence,
	})
}

func (a *Adapter) Stop() {
	if !a.stopped.CompareAndSwap(false, true) {
		return
	}
	a.cancel()
	a.workers.Wait()
}

func (a *Adapter) Delete() {
	if a.model != nil {
		a.model.Delete()
		a.model = nil
	}
}
