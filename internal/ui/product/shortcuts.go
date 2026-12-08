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
	"time"
	"unsafe"

	"runix/internal/autostart"
	"runix/internal/confirmation"
	"runix/internal/hotkeysettings"
	"runix/internal/launchable"
	"runix/internal/notifications"
	"runix/internal/preferences"
	"runix/internal/waylandhotkey"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/mainthread"
	"github.com/mappu/miqt/qt6/qml"
)

type shortcutCommand struct {
	command hotkeysettings.UICommand
	ctx     context.Context
}

type shortcutAdapter struct {
	timer                *qt.QTimer
	draft                recorderDraft
	armedToken           uint64
	operationContext     context.Context
	operationCancel      context.CancelFunc
	draining             bool
	model                *qt.QAbstractListModel
	filter               *qt.QObject
	notifications        notifications.Publisher
	lastError            string
	commands             chan shortcutCommand
	done                 chan struct{}
	catalogUpdates       chan struct{}
	value                hotkeysettings.UISnapshot
	autostart            autostart.Snapshot
	snapshot             string
	busy                 bool
	refreshPending       bool
	resumePending        bool
	stopped              bool
	recording            bool
	captureActive        bool
	recorderError        string
	held                 map[uint]bool
	catalog              func() *launchable.Catalog
	capture              unsafe.Pointer
	captureWindow        unsafe.Pointer
	handle               cgo.Handle
	native               *nativeHotkeys
	hidden               bool
	lifetimeContext      context.Context
	externalDialog       bool
	dialogParentMissing  bool
	dialogCommand        *hotkeysettings.UICommand
	dialogCancel         func()
	dialogRelease        func()
	recordRevision       uint64
	recordGeneration     uint64
	recordTargetRevision uint64
}

func installShortcuts(ctx context.Context, app *qt.QApplication, engine *qml.QQmlApplicationEngine,
	settings preferences.Values, hidden bool,
	dispatch func(hotkeysettings.Assignment, hotkeysettings.ActivationContext, func() bool),
	publisher notifications.Publisher, decisions *confirmation.Service, catalog func() *launchable.Catalog,
) *shortcutAdapter {
	a := &shortcutAdapter{
		model: qt.NewQAbstractListModel2(engine.QObject), filter: qt.NewQObject2(engine.QObject),
		notifications: publisher, commands: make(chan shortcutCommand, 1), done: make(chan struct{}),
		catalogUpdates: make(chan struct{}, 1),
		held:           make(map[uint]bool), hidden: hidden, catalog: catalog, lifetimeContext: ctx,
	}
	a.handle = cgo.NewHandle(a)
	a.capture = C.runix_capture_new(C.uintptr_t(a.handle))
	a.native = newNativeHotkeys()
	a.timer = qt.NewQTimer2(engine.QObject)
	a.timer.OnTimeout(func() {
		if a.stopped || !a.recording || a.busy || !a.captureActive {
			return
		}
		if a.draft.due(time.Now(), a.armedToken, len(a.held) != 0) {
			a.confirmRecording()
		} else {
			a.publish()
		}
	})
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
		if command.Action != "cancel" &&
			(command.ExpectedRevision != 0 && command.ExpectedRevision != a.value.Revision ||
				command.ExpectedGeneration != 0 && command.ExpectedGeneration != a.value.BackendGeneration ||
				command.ExpectedTargetRevision != 0 && command.ExpectedTargetRevision != a.value.TargetRevision) {
			return false
		}
		switch command.Action {
		case "cancel":
			a.cancelRecording("")
			a.cancelExternalDialog()
			return true
		case "record":
			if a.busy || a.value.Pending || a.recording || a.draining || !a.value.Available ||
				!a.value.Capabilities.Keyboard || a.value.RepairRequired ||
				(command.Target.Action != "" && !sameHotkeyTarget(command.Target, a.value.SelectedTarget)) ||
				!a.targetAvailable(a.value.SelectedTarget) {
				return false
			}
			a.draft.reset(len(a.held) != 0)
			a.recordRevision, a.recordGeneration = a.value.Revision, a.value.BackendGeneration
			a.recordTargetRevision = a.value.TargetRevision
			a.captureWindow = C.runix_capture_focus_window()
			if !a.submit(hotkeysettings.UICommand{Action: "suspend", Target: a.value.SelectedTarget}) {
				return false
			}
			a.recording = true
			a.publish()
			return true
		case "confirm":
			return a.confirmRecording()
		case "select", "startup", "refresh", "check", "remove", "assign", "configure", "enable", "disable",
			"skip", "autostart-on", "autostart-off":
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
		if event.Type() == qt.QEvent__ApplicationDeactivate || event.Type() == qt.QEvent__WindowDeactivate &&
			((!a.recording && !a.draining) || watched.UnsafePointer() == a.captureWindow) {
			a.cancelRecording("")
			clear(a.held)
			a.draining = false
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
		selection := selectHotkeyBackend(ctx, a.native)
		controller := hotkeysettings.NewController(selection.backend, settings)
		controller.SetTargetResolver(a.targetReadiness)
		controller.SetBackendDiagnostics(
			selection.name, selection.status, selection.xxAvailable, selection.portalVersion,
		)
		if selection.code != "" {
			controller.Observe(ctx, hotkeysettings.Event{
				Kind: "available", Available: selection.status == "connected",
				Code: selection.code, Message: selection.message,
			})
		}
		defer controller.Close()
		defer func() { closeHotkeyBackend(selection.backend) }()
		var backendEvents <-chan hotkeysettings.Event
		if selection.backend != nil {
			backendEvents = selection.backend.Events()
		}
		var nativeEvents <-chan hotkeysettings.Event
		if selection.name != "xx" {
			nativeEvents = a.native.Events()
		}
		recoveryResults := make(chan hotkeyRecovery, 1)
		var recoveryPending bool
		var recoveryCancel context.CancelFunc
		defer func() {
			if recoveryCancel != nil {
				recoveryCancel()
			}
		}()
		controller.SetDispatcher(func(assignment hotkeysettings.Assignment,
			activation hotkeysettings.ActivationContext, current func() bool,
		) {
			if activation.Phase != "pressed" {
				return
			}
			mainthread.Start(func() {
				if !a.stopped && current() {
					dispatch(assignment, activation, current)
				}
			})
		})
		pendingAction := ""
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
			case event, open := <-backendEvents:
				if !open {
					backendEvents = nil
					continue
				}
				if recoveryPending && event.Available {
					continue
				}
				snapshot = controller.Observe(ctx, event)
				if shouldRecoverBackendLoss(event) && !recoveryPending {
					recoveryPending = true
					recoveryCtx, cancel := context.WithCancel(ctx)
					recoveryCancel = cancel
					current := selection
					go func() {
						if current.name == "xx" {
							if err := a.native.Retire(recoveryCtx); err != nil {
								current.status = "restart_required"
								current.code = "restart_required"
								current.message = err.Error()
								sendRecoveryResult(recoveryCtx, recoveryResults, hotkeyRecovery{
									selection: current, code: "restart_required",
								})
								return
							}
						}
						if current.name == "portal" {
							closeHotkeyBackend(current.backend)
						}
						result := recoverHotkeyBackend(recoveryCtx, a.native, current)
						sendRecoveryResult(recoveryCtx, recoveryResults, result)
					}()
				}
			case event, open := <-nativeEvents:
				if !open {
					nativeEvents = nil
					continue
				}
				if event.Kind != "available" {
					continue
				}
				snapshot = controller.Observe(ctx, hotkeysettings.Event{
					Kind: "xx_discovery", Available: event.Available,
				})
				if selection.name == "none" && !selection.retryBlocked && event.Available &&
					event.Code == "xx_available" && !recoveryPending {
					recoveryPending = true
					recoveryCtx, cancel := context.WithCancel(ctx)
					recoveryCancel = cancel
					current := selection
					go func() {
						result := recoverHotkeyBackend(recoveryCtx, a.native, current)
						sendRecoveryResult(recoveryCtx, recoveryResults, result)
					}()
				}
			case recovery := <-recoveryResults:
				if ctx.Err() != nil {
					closeHotkeyBackend(recovery.selection.backend)
					return
				}
				recoveryPending = false
				if recovery.accepted != nil {
					close(recovery.accepted)
				}
				if recoveryCancel != nil {
					recoveryCancel()
					recoveryCancel = nil
				}
				if recovery.code == "" {
					continue
				}
				previous := selection
				selection = recovery.selection
				nativeEvents = nil
				if selection.name != "xx" {
					nativeEvents = a.native.Events()
				}
				controller.SetBackend(selection.backend)
				controller.SetBackendDiagnostics(
					selection.name, selection.status, selection.xxAvailable, selection.portalVersion,
				)
				if previous.name == "portal" {
					if closer, ok := previous.backend.(interface{ Close() error }); ok {
						_ = closer.Close()
					}
				}
				backendEvents = nil
				if selection.backend != nil {
					backendEvents = selection.backend.Events()
					snapshot = controller.Observe(ctx, hotkeysettings.Event{
						Kind: "available", Available: selection.status == "connected", Code: recovery.code,
					})
				} else {
					snapshot = controller.Observe(ctx, hotkeysettings.Event{
						Kind: "available", Available: false, Code: recovery.code, Message: selection.message,
					})
				}
			case completion := <-controller.Completions():
				snapshot = controller.Complete(completion)
				if pendingAction != "" && !snapshot.Pending {
					command.Action = pendingAction
					pendingAction = ""
				}
			case <-a.catalogUpdates:
				snapshot = controller.TargetsChanged()
				if pendingAction == "startup" && !snapshot.Pending {
					command.Action, pendingAction = pendingAction, ""
				}
			case request := <-a.commands:
				command = request.command
				switch command.Action {
				case "autostart-on", "autostart-off":
					if startup != nil {
						startupState, _ = startup.Set(command.Action == "autostart-on")
					}
					snapshot = controller.Run(ctx, hotkeysettings.UICommand{Action: "refresh", Target: command.Target})
				case "suspend":
					controller.Run(ctx, hotkeysettings.UICommand{Action: "select", Target: command.Target})
					snapshot = controller.Run(ctx, command)
				case "remove":
					snapshot = removeShortcut(ctx, controller, decisions, command)
				default:
					commandContext := request.ctx
					if controller.Capabilities().Ownership == hotkeysettings.SystemManaged &&
						isHotkeyDialogAction(command.Action) {
						controller.Run(commandContext, hotkeysettings.UICommand{Action: "resume"})
					}
					if command.Action == "record-apply" {
						controller.Run(commandContext, hotkeysettings.UICommand{
							Action: "candidate", Combination: command.Combination, Target: command.Target,
							ExpectedRevision: command.ExpectedRevision, ExpectedGeneration: command.ExpectedGeneration,
							ExpectedTargetRevision: command.ExpectedTargetRevision,
						})
						command.Action = "apply"
					}
					snapshot = controller.Run(commandContext, command)
					if snapshot.Pending {
						pendingAction = command.Action
						command.Action = ""
					}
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
				if command.Action == "apply" {
					if a.operationCancel != nil {
						a.operationCancel()
						a.operationCancel = nil
					}
					a.operationContext = nil
					a.recording = false
					a.draft.reset(false)
					a.draining = len(a.held) != 0
					if !a.draining {
						a.finishCapture()
					}
				}
				if command.Action != "" && a.externalDialog {
					a.finishExternalDialog()
				}
				if command.Action == "suspend" && snapshot.Suspended && !a.recording {
					a.resumePending = true
				}
				if command.Action == "suspend" && snapshot.Suspended && a.recording {
					if C.runix_capture_start(a.capture) == 0 {
						a.cancelRecording("Could not record the shortcut. Focus this Wayland window and try again.")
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
	if a.busy || a.recording || a.draining {
		if command.Action == "refresh" {
			a.refreshPending = true
		}
		return false
	}
	if command.Target.Action == "" {
		command.Target = a.value.SelectedTarget
	}
	if command.Target.Action == "" {
		command.Target.Action = "toggle"
	}
	if command.Target.ValidateTarget() != nil {
		return false
	}
	if command.Action == "startup" {
		return a.startExternalDialog(command)
	}
	if a.value.Capabilities.Ownership == hotkeysettings.SystemManaged && isHotkeyDialogAction(command.Action) {
		if !a.value.Available || a.value.RepairRequired || !a.targetAvailable(command.Target) ||
			!sameHotkeyTarget(command.Target, a.value.SelectedTarget) || a.value.Pending {
			return false
		}
		if command.Action == "configure" && !a.value.Capabilities.ExternalConfigure {
			return false
		}
		return a.startExternalDialog(command)
	}
	if (command.Action == "remove" || command.Action == "check") &&
		!sameHotkeyTarget(command.Target, a.value.SelectedTarget) {
		return false
	}
	if command.Action == "check" && !a.targetAvailable(command.Target) {
		return false
	}
	a.busy = true
	a.recorderError = ""
	a.value.Completed = false
	a.commands <- shortcutCommand{command: command, ctx: a.lifetimeContext}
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
		Choices             []hotkeyChoice     `json:"choices"`
		Autostart           autostart.Snapshot `json:"autostart"`
		Busy                bool               `json:"busy"`
		Recording           bool               `json:"recording"`
		CaptureActive       bool               `json:"capture_active"`
		RecorderError       string             `json:"recorder_error"`
		RecorderLabel       string             `json:"recorder_label"`
		RecorderPhase       string             `json:"recorder_phase"`
		RecorderCountdown   int64              `json:"recorder_countdown_ms"`
		ExternalDialog      bool               `json:"external_dialog"`
		DialogParentMissing bool               `json:"dialog_parent_missing"`
	}{
		UISnapshot: a.value, Autostart: a.autostart, Busy: a.busy || a.draining, Choices: a.choices(),
		Recording: a.recording, CaptureActive: a.captureActive, RecorderError: a.recorderError,
		ExternalDialog: a.externalDialog, DialogParentMissing: a.dialogParentMissing,
	}
	if a.draft.valid {
		value.RecorderLabel = a.draft.combination.Label()
	}
	value.RecorderPhase = "waiting"
	if a.recording && a.operationCancel != nil {
		value.RecorderPhase = "saving"
	} else if len(a.held) != 0 {
		value.RecorderPhase = "held"
	} else if a.captureActive && a.draft.ready(a.draft.token, false) {
		value.RecorderPhase = "ready"
		value.RecorderCountdown = max(0, time.Until(a.draft.deadline).Milliseconds())
	}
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
	if a.externalDialog {
		if len(a.held) == 0 {
			a.startPendingDialog()
		}
		return
	}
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
	a.timer.Stop()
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
	a.timer.Stop()
	a.draft.reset(false)
	if a.operationCancel != nil {
		a.operationCancel()
	}
	a.recording = false
	a.draining = len(a.held) != 0
	a.recorderError = message
	if len(a.held) == 0 {
		a.finishCapture()
	}
	a.publish()
}

func (a *shortcutAdapter) keyEvent(event *qt.QEvent) bool {
	switch event.Type() {
	case qt.QEvent__ShortcutOverride:
		if a.recording || a.draining {
			event.Accept()
			return true
		}
	case qt.QEvent__KeyPress, qt.QEvent__KeyRelease:
		key := qt.UnsafeNewQKeyEvent(event.UnsafePointer())
		scan := key.NativeScanCode()
		consume := a.recording || a.draining
		if key.IsAutoRepeat() {
			return consume
		}
		if event.Type() == qt.QEvent__KeyRelease {
			delete(a.held, scan)
			if a.recording && !a.busy && a.captureActive {
				a.draft.release(time.Now(), len(a.held) != 0)
				if a.draft.ready(a.draft.token, len(a.held) != 0) {
					a.armedToken = a.draft.token
					a.timer.Start(50)
				}
				a.publish()
			} else if !a.recording && len(a.held) == 0 && a.draining {
				a.draining = false
				a.finishCapture()
			}
			return consume
		}
		a.held[scan] = true
		if !a.recording {
			return consume
		}
		plain := key.Modifiers() & ^qt.KeypadModifier == 0
		if qt.Key(key.Key()) == qt.Key_Escape && plain && !a.draft.opening {
			a.cancelRecording("")
			return true
		}
		if a.busy || !a.captureActive || a.draft.opening {
			return true
		}
		if (qt.Key(key.Key()) == qt.Key_Return || qt.Key(key.Key()) == qt.Key_Enter) && plain {
			// The confirming Enter itself is consumed through release, but is not part of the chord.
			delete(a.held, scan)
			a.confirmRecording()
			a.held[scan] = true
			return true
		}
		a.timer.Stop()
		a.draft.reset(false)
		if qt.Key(key.Key()) == qt.Key_Backspace && plain {
			a.recorderError = ""
			a.publish()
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
		for _, assignment := range a.value.Assignments {
			if assignment.Enabled && assignment.Preferred != nil &&
				assignment.Preferred.Kind == waylandhotkey.TriggerKeyboard &&
				assignment.Preferred.Keyboard == combination && !sameHotkeyTarget(assignment, a.value.SelectedTarget) {
				a.recorderError = "This shortcut is assigned to " + a.targetTitle(assignment) +
					". Remove it there first."
				a.publish()
				return true
			}
		}
		a.recorderError = ""
		a.draft.candidate(combination)
		a.publish()
		return true
	}
	return false
}

func (a *shortcutAdapter) confirmRecording() bool {
	if !a.recording || a.busy || !a.captureActive || !a.draft.ready(a.draft.token, len(a.held) != 0) {
		return false
	}
	if !a.targetAvailable(a.value.SelectedTarget) {
		a.cancelRecording("This command is unavailable. Cancel and select it again.")
		return false
	}
	a.timer.Stop()
	if a.value.Capabilities.Ownership == hotkeysettings.SystemManaged {
		command := hotkeysettings.UICommand{
			Action: "record-apply", Combination: a.draft.combination, Target: a.value.SelectedTarget,
			ExpectedRevision: a.recordRevision, ExpectedGeneration: a.recordGeneration,
			ExpectedTargetRevision: a.recordTargetRevision,
		}
		a.recording = false
		a.draft.reset(false)
		a.draining = len(a.held) != 0
		a.externalDialog = true
		a.finishCapture()
		a.resumePending = false
		return a.startExternalDialog(command)
	}
	a.operationContext, a.operationCancel = context.WithCancel(a.lifetimeContext)
	a.busy = true
	a.value.Completed = false
	a.commands <- shortcutCommand{
		command: hotkeysettings.UICommand{
			Action: "record-apply", Combination: a.draft.combination, Target: a.value.SelectedTarget,
			ExpectedRevision: a.recordRevision, ExpectedGeneration: a.recordGeneration,
			ExpectedTargetRevision: a.recordTargetRevision,
		},
		ctx: a.operationContext,
	}
	a.publish()
	return true
}

func removeShortcut(ctx context.Context, controller *hotkeysettings.Controller,
	decisions *confirmation.Service, command hotkeysettings.UICommand,
) hotkeysettings.UISnapshot {
	target := command.Target
	snapshot := controller.Run(ctx, hotkeysettings.UICommand{Action: "refresh", Target: target})
	title := "Remove this command shortcut?"
	message := "This shortcut will no longer open the command. Other shortcuts will stay unchanged."
	if target.Action == "toggle" {
		title = "Remove the runix shortcut?"
		message = "This shortcut will no longer open runix. " +
			"You can still open runix from a terminal or application menu."
	}
	ticket, err := decisions.Submit(ctx, confirmation.Request{
		Kind: confirmation.Destructive, Title: title, Message: message,
		ConfirmLabel: "Remove", CancelLabel: "Cancel", Icon: confirmation.DeleteIcon, Source: "hotkey-assignment",
	})
	if err != nil {
		snapshot.Error, snapshot.ErrorEvent = "Could not confirm shortcut removal: "+err.Error(), true
		return snapshot
	}
	select {
	case outcome := <-ticket.Result:
		if outcome == confirmation.Confirmed {
			return controller.Run(ctx, command)
		}
	case <-ctx.Done():
	}
	return snapshot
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
		if a.recording && len(a.held) == 0 {
			a.draft.release(time.Now(), false)
		}
		a.publish()
	}
}

func (a *shortcutAdapter) stop(app *qt.QApplication) {
	a.stopped = true
	a.timer.Stop()
	a.cancelExternalDialog()
	if a.operationCancel != nil {
		a.operationCancel()
	}
	app.RemoveEventFilter(a.filter)
	C.runix_capture_delete(a.capture)
	a.native.stop()
	a.handle.Delete()
	<-a.done
}
