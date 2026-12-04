// Package traycolorview adapts the persisted tray color preference to QML.
package traycolorview

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"sync"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/mainthread"
	"github.com/mappu/miqt/qt6/qml"
	"runix/internal/notifications"
	"runix/internal/traycolor"
)

const (
	snapshotRole = int(qt.UserRole) + 1
	commandRole  = snapshotRole + 1
)

type snapshot struct {
	Mode  traycolor.Mode `json:"mode"`
	Index int            `json:"index"`
	Busy  bool           `json:"busy"`
	Ready bool           `json:"ready"`
	Error string         `json:"error"`
}

func modeIndex(mode traycolor.Mode) int {
	switch mode {
	case traycolor.UniversalColored:
		return 0
	case traycolor.ColoredDark:
		return 1
	case traycolor.ColoredLight:
		return 2
	case traycolor.MonochromeDark:
		return 3
	case traycolor.MonochromeLight:
		return 4
	default:
		return -1
	}
}

// Adapter owns asynchronous storage work and the GUI-thread model.
type Adapter struct {
	store   *traycolor.Store
	ctx     context.Context
	cancel  context.CancelFunc
	worker  sync.WaitGroup
	model   *qt.QAbstractListModel
	value   snapshot
	stopped bool
	changed func()
	color   func(string)
	publish notifications.Publisher
}

// Install starts a background load and exposes trayColorState to QML.
func Install(engine *qml.QQmlApplicationEngine, store *traycolor.Store, publisher notifications.Publisher,
	applyColor func(string),
) *Adapter {
	ctx, cancel := context.WithCancel(context.Background())
	a := &Adapter{
		store: store, ctx: ctx, cancel: cancel, value: snapshot{Mode: traycolor.Default},
		color: applyColor, publish: publisher,
	}
	a.model = qt.NewQAbstractListModel2(engine.QObject)
	a.model.OnRowCount(func(parent *qt.QModelIndex) int {
		if parent.IsValid() {
			return 0
		}
		return 1
	})
	a.model.OnRoleNames(func(_ func() map[int][]byte) map[int][]byte {
		return map[int][]byte{snapshotRole: []byte("snapshot"), commandRole: []byte("command")}
	})
	a.model.OnFlags(func(super func(*qt.QModelIndex) qt.ItemFlag, index *qt.QModelIndex) qt.ItemFlag {
		return super(index) | qt.ItemIsEditable
	})
	a.model.OnData(func(index *qt.QModelIndex, role int) *qt.QVariant {
		if !index.IsValid() || index.Row() != 0 || role != snapshotRole {
			return qt.NewQVariant()
		}
		encoded, _ := json.Marshal(a.value)
		return qt.NewQVariant14(string(encoded))
	})
	a.model.OnSetData(func(_ func(*qt.QModelIndex, *qt.QVariant, int) bool,
		index *qt.QModelIndex, value *qt.QVariant, role int,
	) bool {
		if a.stopped || a.value.Busy || !a.value.Ready || !index.IsValid() || index.Row() != 0 || role != commandRole {
			return false
		}
		mode := traycolor.Mode(value.ToString())
		if !mode.Valid() || mode == a.value.Mode {
			a.refresh()
			return mode.Valid()
		}
		a.value.Busy = true
		a.value.Error = ""
		a.refresh()
		a.worker.Add(1)
		go func() {
			defer a.worker.Done()
			err := store.Save(ctx, mode)
			mainthread.Start(func() {
				if a.stopped {
					return
				}
				a.value.Busy = false
				if err != nil {
					a.value.Error = "Could not save tray icon color. Try again."
					fmt.Fprintf(os.Stderr, "Could not save tray icon color: %v\n", err)
					if publisher != nil {
						publisher.Create(notifications.Message{
							Source: "tray-color", Group: "preference",
							Severity: notifications.Error, Title: "Could not save tray icon color",
							SessionDetails: err.Error(),
						})
					}
				} else {
					a.value.Mode = mode
					a.value.Error = ""
					if a.color != nil {
						a.color(mode.Color())
					}
				}
				a.refresh()
			})
		}()
		return true
	})
	engine.RootContext().SetContextProperty("trayColorState", a.model.QObject)
	if store == nil {
		a.value.Error = "Tray icon color storage is unavailable."
		return a
	}
	a.worker.Add(1)
	go func() {
		defer a.worker.Done()
		mode, err := store.Load(ctx)
		mainthread.Start(func() {
			if a.stopped {
				return
			}
			a.value.Ready = true
			if err != nil {
				a.value.Error = "Could not load tray icon color. The default is shown."
				fmt.Fprintf(os.Stderr, "Could not load tray icon color: %v\n", err)
				if publisher != nil {
					publisher.Create(notifications.Message{
						Source: "tray-color", Group: "preference-load",
						Severity: notifications.Error, Title: "Could not load tray icon color",
						SessionDetails: err.Error(),
					})
				}
			} else {
				a.value.Mode = mode
				if a.color != nil {
					a.color(mode.Color())
				}
			}
			a.refresh()
		})
	}()
	return a
}

// Color returns the last confirmed color; call it on the GUI thread.
func (a *Adapter) Color() string { return a.value.Mode.Color() }

func (a *Adapter) refresh() {
	a.value.Index = modeIndex(a.value.Mode)
	if a.stopped {
		return
	}
	parent := qt.NewQModelIndex()
	defer parent.Delete()
	index := a.model.Index(0, 0, parent)
	runtime.SetFinalizer(index, nil)
	defer index.Delete()
	a.model.DataChanged(index, index)
	if a.changed != nil {
		a.changed()
	}
}

// Stop cancels and joins store operations before shared DATA and Qt teardown.
func (a *Adapter) Stop() {
	if a.stopped {
		return
	}
	a.stopped = true
	a.cancel()
	a.worker.Wait()
}
