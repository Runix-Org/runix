package product

/*
#cgo CXXFLAGS: -std=c++17
#cgo pkg-config: Qt6Gui wayland-client
#include "capture.h"
#include "native_hotkey.h"
*/
import "C"

import (
	"context"
	"encoding/json"
	"os"
	"runtime"
	"runtime/cgo"
	"unsafe"

	"runix/internal/autostart"
	"runix/internal/hotkeysettings"
	"runix/internal/notifications"
	"runix/internal/waylandhotkey"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/mainthread"
	"github.com/mappu/miqt/qt6/qml"
)

type shortcutAdapter struct {
	model          *qt.QAbstractListModel
	filter         *qt.QObject
	notifications  notifications.Publisher
	lastError      string
	commands       chan hotkeysettings.UICommand
	done           chan struct{}
	value          hotkeysettings.UISnapshot
	autostart      autostart.Snapshot
	snapshot       string
	busy           bool
	refreshPending bool
	resumePending  bool
	stopped        bool
	recording      bool
	captureActive  bool
	recorderError  string
	held           map[uint]bool
	capture        unsafe.Pointer
	handle         cgo.Handle
	native         *nativeHotkeys
	hidden         bool
}

func installShortcuts(ctx context.Context, app *qt.QApplication, engine *qml.QQmlApplicationEngine,
	hidden bool, toggle func(uint32), publisher notifications.Publisher,
) *shortcutAdapter {
	a := &shortcutAdapter{
		model: qt.NewQAbstractListModel2(engine.QObject), filter: qt.NewQObject2(engine.QObject),
		notifications: publisher, commands: make(chan hotkeysettings.UICommand, 1), done: make(chan struct{}),
		held: make(map[uint]bool), hidden: hidden,
	}
	a.handle = cgo.NewHandle(a)
	a.capture = C.runix_capture_new(C.uintptr_t(a.handle))
	a.native = newNativeHotkeys(toggle)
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
		return qt.NewQVariant14(a.snapshot)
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
		var command hotkeysettings.UICommand
		if json.Unmarshal([]byte(value.ToString()), &command) != nil {
			return false
		}
		switch command.Action {
		case "cancel":
			a.cancelRecording("")
			return true
		case "record":
			if a.busy || !a.value.Available {
				return false
			}
			if len(a.held) != 0 {
				a.recorderError = "Release the held keys before recording again."
				a.publish()
				return true
			}
			return a.submit(hotkeysettings.UICommand{Action: "suspend"})
		case "startup", "refresh", "check", "apply", "remove", "skip", "autostart-on", "autostart-off":
			if command.Action == "startup" {
				command.Hidden = a.hidden
			}
			return a.submit(command)
		default:
			return false
		}
	})
	a.filter.OnEventFilter(func(super func(*qt.QObject, *qt.QEvent) bool,
		watched *qt.QObject, event *qt.QEvent,
	) bool {
		if a.stopped {
			return super(watched, event)
		}
		if event.Type() == qt.QEvent__ApplicationDeactivate || event.Type() == qt.QEvent__WindowDeactivate {
			a.cancelRecording("")
			clear(a.held)
			a.finishCapture()
		}
		if a.keyEvent(event) {
			return true
		}
		return super(watched, event)
	})
	app.InstallEventFilter(a.filter)
	a.publish()
	engine.RootContext().SetContextProperty("shortcutState", a.model.QObject)
	go func() {
		defer close(a.done)
		controller := hotkeysettings.NewController(a.native)
		executable, startupErr := os.Executable()
		var startup *autostart.Manager
		if startupErr == nil {
			startup, startupErr = autostart.New(executable)
		}
		for {
			var snapshot hotkeysettings.UISnapshot
			var command hotkeysettings.UICommand
			var startupState autostart.Snapshot
			select {
			case <-ctx.Done():
				return
			case event := <-a.native.Events():
				snapshot = controller.Observe(ctx, event)
			case command = <-a.commands:
				if command.Action == "autostart-on" || command.Action == "autostart-off" {
					if startup != nil {
						startupState, _ = startup.Set(command.Action == "autostart-on")
					}
					snapshot = controller.Run(ctx, hotkeysettings.UICommand{Action: "refresh"})
				} else {
					snapshot = controller.Run(ctx, command)
				}
			}
			if startup != nil && startupState.Error == "" {
				startupState, _ = startup.Read()
			}
			if startupErr != nil {
				startupState.Error = startupErr.Error()
			}
			if ctx.Err() != nil {
				return
			}
			mainthread.Start(func() {
				if a.stopped {
					return
				}
				// Native events do not acknowledge an unrelated in-flight command.
				if command.Action != "" {
					a.busy = false
				}
				a.value, a.autostart = snapshot, startupState
				if command.Action == "suspend" && snapshot.Suspended {
					if C.runix_capture_start(a.capture) == 0 {
						a.recorderError = "Could not record the shortcut. Focus this Wayland window and try again."
						a.resumePending = true
					} else {
						a.captureActive = false
						a.recording = true
					}
				}
				a.publish()
				a.drainPending()
			})
		}
	}()
	return a
}

func (a *shortcutAdapter) submit(command hotkeysettings.UICommand) bool {
	if a.busy || a.recording {
		if command.Action == "refresh" {
			a.refreshPending = true
		}
		return false
	}
	a.busy = true
	a.recorderError = ""
	a.value.Completed = false
	a.commands <- command
	a.publish()
	return true
}

func (a *shortcutAdapter) publish() {
	message := a.value.Error
	if a.autostart.Error != "" {
		message = a.autostart.Error
	}
	if a.notifications != nil && !a.busy && (a.value.ErrorEvent || a.autostart.Error != "") &&
		message != "" && message != a.lastError {
		a.notifications.Create(notifications.Message{
			Source: "shortcuts", Group: "settings", Severity: notifications.Error,
			Title: "Shortcut settings need attention", SessionDetails: message,
		})
	}
	a.lastError = message
	value := struct {
		hotkeysettings.UISnapshot
		Autostart     autostart.Snapshot `json:"autostart"`
		Busy          bool               `json:"busy"`
		Recording     bool               `json:"recording"`
		CaptureActive bool               `json:"capture_active"`
		RecorderError string             `json:"recorder_error"`
	}{a.value, a.autostart, a.busy, a.recording, a.captureActive, a.recorderError}
	data, _ := json.Marshal(value)
	a.snapshot = string(data)
	parent := qt.NewQModelIndex()
	defer parent.Delete()
	index := a.model.Index(0, 0, parent)
	runtime.SetFinalizer(index, nil)
	defer index.Delete()
	a.model.DataChanged(index, index)
}

func (a *shortcutAdapter) drainPending() {
	if a.busy || a.recording {
		return
	}
	if a.resumePending && len(a.held) == 0 {
		a.resumePending = false
		a.submit(hotkeysettings.UICommand{Action: "resume"})
	} else if a.refreshPending {
		a.refreshPending = false
		a.submit(hotkeysettings.UICommand{Action: "refresh"})
	}
}

func (a *shortcutAdapter) finishCapture() {
	C.runix_capture_stop(a.capture)
	a.captureActive = false
	if a.value.Suspended {
		a.resumePending = true
		a.drainPending()
	}
}

func (a *shortcutAdapter) cancelRecording(message string) {
	if !a.recording {
		return
	}
	a.recording = false
	a.recorderError = message
	if len(a.held) == 0 {
		a.finishCapture()
	}
	a.publish()
}

func (a *shortcutAdapter) keyEvent(event *qt.QEvent) bool {
	switch event.Type() {
	case qt.QEvent__ShortcutOverride:
		if a.recording || len(a.held) != 0 {
			event.Accept()
			return true
		}
	case qt.QEvent__KeyPress, qt.QEvent__KeyRelease:
		key := qt.UnsafeNewQKeyEvent(event.UnsafePointer())
		scan := key.NativeScanCode()
		if !a.recording && !a.held[scan] {
			return false
		}
		if key.IsAutoRepeat() {
			return true
		}
		if event.Type() == qt.QEvent__KeyRelease {
			delete(a.held, scan)
			if !a.recording && len(a.held) == 0 {
				a.finishCapture()
			}
			return true
		}
		a.held[scan] = true
		if !a.recording || !a.captureActive {
			return true
		}
		if qt.Key(key.Key()) == qt.Key_Escape {
			a.cancelRecording("")
			return true
		}
		var symbol uint32
		if uint64(scan) <= uint64(^uint32(0)) {
			symbol = uint32(C.runix_hotkey_symbol(a.native.pointer, C.uint32_t(scan)))
		}
		combination, message := recordedCombination(symbol, qt.Key(key.Key()), key.Modifiers())
		if message != "" {
			a.recorderError = message
			a.publish()
			return true
		}
		a.recording = false
		a.submit(hotkeysettings.UICommand{Action: "candidate", Combination: combination})
		return true
	}
	return false
}

func recordedCombination(symbol uint32, key qt.Key, modifiers qt.KeyboardModifier) (waylandhotkey.Combination, string) {
	switch key {
	case qt.Key_Shift, qt.Key_Control, qt.Key_Alt, qt.Key_Meta, qt.Key_Super_L, qt.Key_Super_R,
		qt.Key_Hyper_L, qt.Key_Hyper_R, qt.Key_AltGr, qt.Key_CapsLock, qt.Key_NumLock, qt.Key_ScrollLock:
		return waylandhotkey.Combination{}, "Press a regular key. Press Escape to cancel."
	}
	if modifiers & ^(qt.ShiftModifier|qt.ControlModifier|qt.AltModifier|qt.MetaModifier|qt.KeypadModifier) != 0 {
		return waylandhotkey.Combination{}, "This modifier is not supported. Use Ctrl, Alt, Shift, or Super."
	}
	combination := waylandhotkey.Combination{Keysym: symbol}
	if modifiers&qt.ShiftModifier != 0 {
		combination.Modifiers |= 1
	}
	if modifiers&qt.ControlModifier != 0 {
		combination.Modifiers |= 2
	}
	if modifiers&qt.AltModifier != 0 {
		combination.Modifiers |= 4
	}
	if modifiers&qt.MetaModifier != 0 {
		combination.Modifiers |= 8
	}
	if err := combination.Validate(); err != nil {
		return waylandhotkey.Combination{}, err.Error()
	}
	return combination, ""
}

//export runixCaptureChanged
func runixCaptureChanged(handle C.uintptr_t, active C.int) {
	a, ok := cgo.Handle(handle).Value().(*shortcutAdapter)
	if !ok {
		panic("invalid shortcut capture handle")
	}
	if a.stopped {
		return
	}
	a.captureActive = active != 0
	if active == 0 {
		a.cancelRecording("Shortcut capture stopped. Focus the window and try again.")
	}
	if active != 0 {
		a.publish()
	}
}

func (a *shortcutAdapter) stop(app *qt.QApplication) {
	a.stopped = true
	app.RemoveEventFilter(a.filter)
	C.runix_capture_delete(a.capture)
	a.native.stop()
	a.handle.Delete()
	<-a.done
}

func (a *shortcutAdapter) activate(serial uint32) {
	if !a.stopped {
		C.runix_hotkey_activate(a.native.pointer, C.uint32_t(serial))
	}
}
