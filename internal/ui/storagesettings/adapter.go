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
	Stats             datadb.Snapshot        `json:"stats"`
	StatsReady        bool                   `json:"statsReady"`
	Plan              datadb.CompactionPlan  `json:"plan"`
	PlanReady         bool                   `json:"planReady"`
	Status            datamaintenance.Status `json:"status"`
}
type command struct {
	Action  string `json:"action"`
	Enabled bool   `json:"enabled"`
}

// Adapter owns its model and operation workers; stop it before tearing down the coordinator.
type Adapter struct {
	coordinator   *datamaintenance.Coordinator
	confirmations *confirmation.Service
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
		Error: errorText(initialErr), ErrorOperation: "storage", Status: datamaintenance.Status{},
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

func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func (a *Adapter) publish() {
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
	if a.coordinator == nil || a.initialErr != nil {
		a.setError(a.initialErr)
		return
	}
	switch request.Action {
	case "refresh":
		a.refresh()
	case "automatic":
		a.setAutomatic(request.Enabled)
	case "collect":
		a.start("collect", func(ctx context.Context) (string, error) {
			result, err := a.coordinator.Collect(ctx)
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("Removed %s of unused media. Trash and Undo-held images were kept.",
				formatBytes(result.Bytes)), nil
		})
	case "compact":
		a.confirmCompact()
	}
}

func (a *Adapter) setError(err error) {
	a.value.Error, a.value.ErrorOperation, a.value.Feedback = errorText(err), "storage", ""
	a.publish()
}

func (a *Adapter) refresh() {
	if a.coordinator == nil || a.initialErr != nil {
		a.setError(a.initialErr)
		return
	}
	a.start("refresh", func(context.Context) (string, error) { return "", nil })
}

func (a *Adapter) setAutomatic(enabled bool) {
	a.start("automatic", func(ctx context.Context) (string, error) {
		err := a.coordinator.SetAutomatic(ctx, enabled)
		mainthread.Start(func() {
			if a.stopped.Load() {
				return
			}
			a.value.Automatic = a.coordinator.Automatic()
			a.value.Error = errorText(err)
			a.value.Status = a.coordinator.Status()
			a.publish()
		})
		return "", err
	})
}

func (a *Adapter) confirmCompact() {
	if a.confirmations == nil || !a.busy.CompareAndSwap(false, true) {
		return
	}
	a.value.Busy, a.value.Operation, a.value.Error = true, "Checking free space", ""
	a.publish()
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		plan, err := a.coordinator.Preflight(a.ctx)
		if err != nil {
			a.finish("compact", "", err, nil)
			return
		}
		mainthread.Start(func() {
			if !a.stopped.Load() {
				a.value.Plan, a.value.PlanReady = plan, true
				a.publish()
			}
		})
		message := "Compaction may need substantial temporary free space. " +
			"DATA will be unavailable to editors while it runs, and interruption can leave the operation unfinished. " +
			"This is not a secure erase. If needed, an existing database changes to incremental mode " +
			"during this same compaction. Estimated free space needed: " + formatBytes(plan.RequiredBytes) +
			". DATA filesystem free: " + formatBytes(plan.DBFreeBytes) +
			". Temporary filesystem free: " + formatBytes(plan.TempFreeBytes) + "."
		ctx, cancel := context.WithCancel(a.ctx)
		ticket, submitErr := a.confirmations.Submit(ctx, confirmation.Request{
			Kind: confirmation.Warning, Title: "Compact the DATA database?", Message: message,
			ConfirmLabel: "Compact database", CancelLabel: "Cancel", Source: "settings:storage",
			InitialAction: confirmation.CancelAction,
		})
		if submitErr != nil {
			cancel()
			a.finish("compact", "", submitErr, nil)
			return
		}
		select {
		case outcome := <-ticket.Result:
			if outcome != confirmation.Confirmed {
				cancel()
				a.finish("compact", "", nil, nil)
				return
			}
		case <-ctx.Done():
			cancel()
			return
		}
		cancel()
		mainthread.Start(func() {
			if !a.stopped.Load() {
				a.value.Operation = "Compacting database"
				a.publish()
			}
		})
		result, err := a.coordinator.Compact(a.ctx)
		feedback := ""
		if err == nil {
			if result.NoGain {
				feedback = fmt.Sprintf("Compaction completed with no measured size reduction (%s before, %s after).",
					formatBytes(result.Before.PhysicalBytes()), formatBytes(result.After.PhysicalBytes()))
			} else {
				feedback = fmt.Sprintf("Compaction reduced DATA main plus WAL from %s to %s (%s saved).",
					formatBytes(result.Before.PhysicalBytes()), formatBytes(result.After.PhysicalBytes()),
					formatBytes(result.SavedBytes))
			}
		}
		var report *datamaintenance.Report
		if value, snapErr := a.coordinator.Snapshot(a.ctx); snapErr == nil {
			report = &value
		} else if err == nil {
			err = snapErr
		}
		a.finish("compact", feedback, err, report)
	}()
}

func (a *Adapter) finish(name, message string, err error, report *datamaintenance.Report) {
	mainthread.Start(func() {
		if a.stopped.Load() {
			return
		}
		a.busy.Store(false)
		a.value.Busy, a.value.Operation = false, ""
		a.value.Error, a.value.ErrorOperation = errorText(err), name
		a.value.Feedback, a.value.FeedbackOperation = message, name
		a.value.Status = a.coordinator.Status()
		if report != nil {
			a.value.Stats, a.value.StatsReady = report.Database, true
		}
		if name == "compact" {
			a.value.PlanReady = false
		}
		a.publish()
	})
}

type operation func(context.Context) (string, error)

func (a *Adapter) start(name string, work operation) {
	if !a.busy.CompareAndSwap(false, true) {
		return
	}
	a.value.Busy, a.value.Operation, a.value.Error = true, name, ""
	a.publish()
	a.run(name, work)
}

func (a *Adapter) run(name string, work operation) {
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		message, err := work(a.ctx)
		var report *datamaintenance.Report
		if name == "collect" || name == "refresh" || name == "compact" {
			if value, snapErr := a.coordinator.Snapshot(a.ctx); snapErr == nil {
				report = &value
			} else if err == nil {
				err = snapErr
			}
		}
		a.finish(name, message, err, report)
	}()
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

func formatBytes(value int64) string {
	if value < 1024 {
		return fmt.Sprintf("%d B", value)
	}
	units := []string{"KiB", "MiB", "GiB", "TiB"}
	amount := float64(value)
	for _, unit := range units {
		amount /= 1024
		if amount < 1024 {
			return fmt.Sprintf("%.1f %s", amount, unit)
		}
	}
	return fmt.Sprintf("%.1f PiB", amount)
}
