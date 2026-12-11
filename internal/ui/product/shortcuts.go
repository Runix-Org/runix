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
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"runtime"
	"runtime/cgo"
	"unsafe"

	"runix/internal/autostart"
	"runix/internal/confirmation"
	"runix/internal/hotkeysettings"
	"runix/internal/launchable"
	"runix/internal/notifications"
	"runix/internal/preferences"
	"runix/internal/search"
	"runix/internal/waylandhotkey"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/mainthread"
	"github.com/mappu/miqt/qt6/qml"
)

type shortcutRetirement struct {
	identity launchable.Identity
	commit   func(func(context.Context, *sql.Tx) error) error
	result   chan shortcutRetirementResult
}

type shortcutRetirementResult struct {
	committed bool
	err       error
}

type shortcutCommand struct {
	command          hotkeysettings.UICommand
	ctx              context.Context
	sourceGeneration uint64
	title            string
	recovery         bool
	retirement       *shortcutRetirement
}

type shortcutUICommand struct {
	hotkeysettings.UICommand
	SourceInstance   string `json:"source_instance"`
	SourceGeneration uint64 `json:"source_generation"`
	Query            string `json:"query"`
}
type shortcutAdapter struct {
	draft                    recorderDraft
	operationContext         context.Context
	operationCancel          context.CancelFunc
	draining                 bool
	model                    *qt.QAbstractListModel
	filter                   *qt.QObject
	notifications            notifications.Publisher
	lastError                string
	commands                 chan shortcutCommand
	done                     chan struct{}
	catalogUpdates           chan struct{}
	queuedPreview            shortcutCommand
	previewQueued            bool
	value                    hotkeysettings.UISnapshot
	autostart                autostart.Snapshot
	snapshot                 string
	busy                     bool
	refreshPending           bool
	resumePending            bool
	stopped                  bool
	recording                bool
	captureActive            bool
	recorderError            string
	recorderTitle            string
	recorderItemTitle        string
	recorderSource           string
	recordSourceGeneration   uint64
	recordTarget             hotkeysettings.Assignment
	recordChanged            bool
	previewToken             uint64
	previewCancel            context.CancelFunc
	previewPending           bool
	previewReady             bool
	successMessage           string
	held                     map[uint]bool
	catalog                  func() *launchable.Catalog
	capture                  unsafe.Pointer
	captureWindow            unsafe.Pointer
	handle                   cgo.Handle
	native                   *nativeHotkeys
	hidden                   bool
	lifetimeContext          context.Context
	externalDialog           bool
	dialogParentMissing      bool
	dialogCommand            *hotkeysettings.UICommand
	dialogCancel             func()
	dialogRelease            func()
	recordRevision           uint64
	recordGeneration         uint64
	recordTargetRevision     uint64
	recoverySource           string
	recoverySourceGeneration uint64
	recoveryInstanceCurrent  func(string) bool
	recoveryFeedback         hotkeyRecoveryNotifications
	recoveryQuery            string
	recoveryIndex            *search.Index
	recoveryIndexedRows      []hotkeyRecoveryRow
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
	a.recoveryFeedback.publisher = publisher
	a.installRecoveryGuard(engine)
	a.handle = cgo.NewHandle(a)
	a.capture = C.runix_capture_new(C.uintptr_t(a.handle))
	a.native = newNativeHotkeys()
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
		var envelope shortcutUICommand
		if json.Unmarshal([]byte(value.ToString()), &envelope) != nil {
			return false
		}
		command := envelope.UICommand
		if command.Action != "cancel" &&
			(command.ExpectedRevision != 0 && command.ExpectedRevision != a.value.Revision ||
				command.ExpectedGeneration != 0 && command.ExpectedGeneration != a.value.BackendGeneration ||
				command.ExpectedTargetRevision != 0 && command.ExpectedTargetRevision != a.value.TargetRevision) {
			return false
		}
		if command.Action == "cancel" && envelope.SourceInstance != "" && envelope.SourceInstance != a.recorderSource {
			return false
		}
		if (command.Action == "record-item" || command.Action == "remove-item") && envelope.SourceInstance != "" &&
			!a.sourceCurrent(command.Target, envelope.SourceGeneration, true) {
			return false
		}
		if accepted, handled := a.recoveryCommand(envelope); handled {
			return accepted
		}
		switch command.Action {
		case "confirm":
			if envelope.SourceInstance != a.recorderSource {
				return false
			}
			return a.confirmRecording()
		case "cancel":
			a.cancelRecording("")
			a.recorderSource = ""
			if a.operationCancel != nil {
				a.operationCancel()
				a.operationCancel = nil
			}
			a.cancelExternalDialog()
			return true
		case "record-item", "record":
			if a.busy || a.value.Pending || a.recording || a.draining || a.value.RepairRequired ||
				command.Target.ValidateTarget() != nil {
				return false
			}
			if command.Action == "record" && !sameHotkeyTarget(command.Target, a.value.SelectedTarget) {
				return false
			}
			a.recorderSource = envelope.SourceInstance
			a.recordSourceGeneration = envelope.SourceGeneration
			if a.recordSourceGeneration == 0 {
				a.recordSourceGeneration, _ = a.sourceGeneration(command.Target)
			}
			a.recordTarget = command.Target
			a.recorderTitle, a.recorderItemTitle = "Assign Hotkey", a.targetTitle(command.Target)
			a.recorderError, a.successMessage = "", ""
			a.recordChanged = false
			a.draft.reset(len(a.held) != 0)
			for _, saved := range a.value.Assignments {
				if sameHotkeyTarget(saved, command.Target) {
					a.recordChanged, a.recorderTitle = true, "Change Hotkey"
					if saved.Preferred != nil && saved.Preferred.Kind == waylandhotkey.TriggerKeyboard {
						a.draft.candidate(saved.Preferred.Keyboard)
					}
					break
				}
			}
			a.captureWindow = C.runix_capture_focus_window()
			command.Action = "record-start"
			a.busy, a.recording = true, true
			a.commands <- shortcutCommand{
				command: command, ctx: a.lifetimeContext,
				sourceGeneration: a.recordSourceGeneration,
			}
			a.publish()
			return true
		case "remove-item":
			if a.busy || a.value.Pending || a.recording || a.draining || a.value.RepairRequired ||
				command.Target.ValidateTarget() != nil {
				return false
			}
			command.Action = "remove"
			a.operationContext, a.operationCancel = context.WithCancel(a.lifetimeContext)
			a.busy = true
			a.value.Completed = false
			a.recorderSource = envelope.SourceInstance
			a.commands <- shortcutCommand{
				command: command, ctx: a.operationContext,
				sourceGeneration: envelope.SourceGeneration, title: a.targetTitle(command.Target),
			}
			a.publish()
			return true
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
		if !a.externalDialog && (event.Type() == qt.QEvent__ApplicationDeactivate ||
			event.Type() == qt.QEvent__WindowDeactivate &&
				((!a.recording && !a.draining) || watched.UnsafePointer() == a.captureWindow)) {
			a.cancelRecording("")
			clear(a.held)
			a.draining = false
			a.finishCapture()
		}
		if event.Type() == qt.QEvent__WindowActivate && a.recording && !a.busy && !a.externalDialog &&
			!a.captureActive && a.value.Suspended && watched.UnsafePointer() == a.captureWindow {
			C.runix_capture_start(a.capture)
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
		var pendingPreviewToken uint64
		var pendingSourceGeneration uint64
		var pendingTarget hotkeysettings.Assignment
		var pendingRetirement *shortcutRetirement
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
				if pendingAction == "apply" && !a.sourceCurrent(pendingTarget, pendingSourceGeneration, false) {
					controller.Run(ctx, hotkeysettings.UICommand{Action: "cancel", Target: pendingTarget})
				}
				snapshot = controller.Complete(completion)
				if pendingRetirement != nil && !snapshot.Pending {
					pendingRetirement.result <- shortcutRetirementResult{
						committed: true,
						err:       retirementCleanupError(snapshot),
					}
					pendingRetirement = nil
				}
				completionDone := !snapshot.Pending ||
					pendingAction == "preview" && snapshot.CandidateStatus != "pending"
				if pendingAction != "" && completionDone {
					command.Action = pendingAction
					if pendingAction == "preview" {
						command.PreviewToken = pendingPreviewToken
						pendingPreviewToken = 0
					}
					pendingAction = ""
				}
			case <-a.catalogUpdates:
				snapshot = controller.TargetsChanged()
				if pendingAction == "startup" && !snapshot.Pending {
					command.Action, pendingAction = pendingAction, ""
				}
			case request := <-a.commands:
				command = request.command
				if request.retirement != nil {
					committed, retireErr := controller.Retire(request.ctx, request.retirement.identity,
						request.retirement.commit)
					snapshot = controller.Snapshot()
					if committed && snapshot.Pending {
						pendingRetirement = request.retirement
					} else {
						var cleanupErr error
						if committed {
							cleanupErr = retirementCleanupError(snapshot)
						}
						request.retirement.result <- shortcutRetirementResult{
							committed: committed, err: errors.Join(retireErr, cleanupErr),
						}
					}
					command.Action = ""
				}
				switch command.Action {
				case "":
				case "autostart-on", "autostart-off":
					if startup != nil {
						startupState, _ = startup.Set(command.Action == "autostart-on")
					}
					snapshot = controller.Run(ctx, hotkeysettings.UICommand{Action: "refresh", Target: command.Target})
				case "record-start":
					selectCommand := command
					selectCommand.Action = "select"
					snapshot = controller.Run(request.ctx, selectCommand)
					if snapshot.Error == "" && sameHotkeyTarget(snapshot.SelectedTarget, command.Target) {
						if !a.sourceCurrent(command.Target, request.sourceGeneration, false) {
							snapshot.Error = "This item changed or is unavailable. Cancel and select it again."
						} else if !snapshot.Available || !snapshot.Capabilities.Keyboard {
							snapshot.Error = "Global shortcuts are unavailable. Saved assignments were not changed."
						} else {
							snapshot = controller.Run(request.ctx, hotkeysettings.UICommand{Action: "suspend"})
						}
					}
				case "remove":
					snapshot = removeShortcut(request.ctx, controller, decisions, command, request.title, func() bool {
						return a.sourceCurrent(command.Target, request.sourceGeneration, true)
					})
				default:
					commandContext := request.ctx
					if (command.Action == "record-apply" || command.Action == "preview" ||
						command.Action == "confirm-preview") &&
						!a.sourceCurrent(command.Target, request.sourceGeneration, false) {
						controller.Run(commandContext, hotkeysettings.UICommand{Action: "discard-preview"})
						snapshot = controller.Run(commandContext, hotkeysettings.UICommand{
							Action: "refresh", Target: command.Target,
						})
						snapshot.Error = "This item changed or is unavailable. Cancel and select it again."
						if command.Action == "record-apply" || command.Action == "confirm-preview" {
							command.Action = "apply"
						}
						break
					}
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
					if request.recovery && controller.Capabilities().Ownership == hotkeysettings.SystemManaged &&
						(command.Action == "check" || command.Action == "retry-all") &&
						!confirmHotkeyRecoveryRetry(commandContext, decisions) {
						snapshot = controller.Run(commandContext, hotkeysettings.UICommand{
							Action: "select", Target: command.Target,
						})
						break
					}
					if request.recovery && command.Action != "retry-all" &&
						!a.sourceCurrent(command.Target, request.sourceGeneration, true) {
						snapshot = controller.Run(commandContext, hotkeysettings.UICommand{
							Action: "select", Target: command.Target,
						})
						snapshot.Error, snapshot.ErrorEvent = "This item changed. Review its shortcut again.", true
						break
					}
					requestAction := command.Action
					snapshot = controller.Run(commandContext, command)
					if requestAction == "confirm-preview" {
						command.Action = "apply"
					}
					pending := snapshot.Pending
					switch requestAction {
					case "preview":
						pending = snapshot.CandidateStatus == "pending"
					case "confirm-preview":
						pending = false
					}
					if pending {
						pendingSourceGeneration, pendingTarget = request.sourceGeneration, command.Target
						pendingAction = command.Action
						if requestAction == "preview" {
							pendingPreviewToken = command.PreviewToken
						}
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
				if command.Action == "preview" && command.PreviewToken != a.draft.token {
					a.flushPreview()
					return
				}
				// Preview results do not acknowledge an unrelated command.
				if command.Action != "" && command.Action != "preview" && command.Action != "discard-preview" {
					a.busy = false
				}
				if a.recording && a.previewToken != 0 && (snapshot.PreviewToken == a.previewToken ||
					command.Action == "preview" && command.PreviewToken == a.previewToken) {
					a.previewPending = snapshot.CandidateStatus == "pending"
					a.previewReady = snapshot.PreviewToken == a.draft.token &&
						snapshot.CandidateStatus == "ready" && snapshot.CanSave
					if !a.previewPending && !a.previewReady && snapshot.CandidateStatus != "active" {
						a.recorderError = snapshot.CandidateError
						if a.recorderError == "" {
							a.recorderError = snapshot.Error
						}
					}
				}
				a.value, a.autostart = snapshot, startupState
				previewOutstanding := a.previewPending || a.previewReady || a.previewToken != 0
				if a.recording && previewOutstanding &&
					(!a.sourceCurrent(a.recordTarget, a.recordSourceGeneration, false) || !snapshot.Available ||
						snapshot.BackendGeneration != a.recordGeneration ||
						snapshot.PreviewToken == 0 && a.previewReady) {
					a.discardPreview()
					a.previewPending = false
					a.recorderError = snapshot.CandidateError
					if a.recorderError == "" {
						a.recorderError = snapshot.Error
					}
					if a.recorderError == "" {
						a.recorderError = "This item changed or is unavailable. Cancel and select it again."
					}
				}
				if a.recoveryFeedback.observe(snapshot) {
					a.value.ErrorEvent = false
				}
				if command.Action == "record-start" {
					a.recordRevision, a.recordGeneration = snapshot.Revision, snapshot.BackendGeneration
					a.recordTargetRevision = snapshot.TargetRevision
					if snapshot.Error != "" {
						a.recorderError = snapshot.Error
					}
					if a.recording && snapshot.Suspended && snapshot.Error == "" {
						a.captureActive = false
						if C.runix_capture_start(a.capture) == 0 {
							a.recorderError = "Could not capture keys. Focus this window or cancel and try again."
						}
					} else if !a.recording && snapshot.Suspended {
						a.resumePending = true
					}
				}
				if command.Action == "apply" {
					if a.externalDialog {
						a.finishExternalDialog()
					} else if a.operationCancel != nil {
						a.operationCancel()
						a.operationCancel, a.operationContext = nil, nil
					}
					if snapshot.Completed && snapshot.Error == "" && a.recording {
						a.successMessage = "Hotkey assigned"
						if a.recordChanged {
							a.successMessage = "Hotkey changed"
						}
						a.recording = false
						a.draft.reset(false)
						a.discardPreview()
						a.draining = len(a.held) != 0
						if !a.draining {
							a.finishCapture()
						}
					} else if a.recording {
						a.recorderError = snapshot.Error
						if a.recorderError == "" {
							a.recorderError = "The shortcut was not confirmed. Try another combination or cancel."
						}
						if !snapshot.Suspended {
							a.busy, a.resumePending = true, false
							a.commands <- shortcutCommand{command: hotkeysettings.UICommand{
								Action: "record-start", Target: a.recordTarget,
							}, ctx: a.lifetimeContext, sourceGeneration: a.recordSourceGeneration}
						}
					}
				} else if command.Action != "" && a.externalDialog {
					a.finishExternalDialog()
				}
				if command.Action == "remove" {
					if a.operationCancel != nil {
						a.operationCancel()
						a.operationCancel, a.operationContext = nil, nil
					}
					if snapshot.Completed && snapshot.Error == "" {
						a.successMessage = "Hotkey removed"
					}
				}
				if command.Action != "" && a.recoverySource != "" {
					if a.operationCancel != nil {
						a.operationCancel()
						a.operationCancel, a.operationContext = nil, nil
					}
					a.recoverySource = ""
				}
				if a.successMessage != "" && !a.busy && !snapshot.Pending && !snapshot.Suspended {
					if snapshot.Error == "" && (a.successMessage == "Hotkey removed" ||
						snapshot.State == hotkeysettings.ResultActive) && a.notifications != nil {
						a.notifications.Create(notifications.Message{
							Source: "shortcuts", Group: "assignment",
							Severity: notifications.Success, Title: a.successMessage,
							Persistence: notifications.Ephemeral,
						})
					}
					a.successMessage = ""
				}
				a.publish()
				a.drainPending()
				a.flushPreview()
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
		if !a.value.Available || a.value.RepairRequired ||
			(command.Action != "retry-all" && !a.targetAvailable(command.Target)) ||
			(a.recoverySource == "" && !sameHotkeyTarget(command.Target, a.value.SelectedTarget)) || a.value.Pending {
			return false
		}
		if command.Action == "configure" && !a.value.Capabilities.ExternalConfigure {
			return false
		}
		return a.startExternalDialog(command)
	}
	if command.Action == "check" && a.recoverySource == "" &&
		!sameHotkeyTarget(command.Target, a.value.SelectedTarget) {
		return false
	}
	if command.Action == "check" && !a.targetAvailable(command.Target) {
		return false
	}
	commandContext := a.lifetimeContext
	if a.recoverySource != "" {
		a.operationContext, a.operationCancel = context.WithCancel(a.lifetimeContext)
		commandContext = a.operationContext
	}
	a.busy = true
	a.recorderError = ""
	a.value.Completed = false
	generation, _ := a.sourceGeneration(command.Target)
	a.commands <- shortcutCommand{
		command: command, ctx: commandContext, sourceGeneration: generation,
		title: a.targetTitle(command.Target), recovery: a.recoverySource != "",
	}
	a.publish()
	return true
}

func (a *shortcutAdapter) retireCommand(ctx context.Context, identity launchable.Identity,
	commit func(func(context.Context, *sql.Tx) error) error,
) (bool, error) {
	if ctx == nil || !identity.Valid() || commit == nil {
		return false, errors.New("retire shortcut command needs a context, identity, and DATA commit")
	}
	request := &shortcutRetirement{
		identity: identity,
		commit:   commit,
		result:   make(chan shortcutRetirementResult, 1),
	}
	select {
	case a.commands <- shortcutCommand{ctx: ctx, retirement: request}:
	case <-ctx.Done():
		return false, ctx.Err()
	case <-a.done:
		return false, errors.New("shortcut controller is closed")
	}
	select {
	case result := <-request.result:
		return result.committed, result.err
	case <-a.done:
		return false, errors.New("shortcut controller stopped before command retirement completed")
	}
}

func retirementCleanupError(snapshot hotkeysettings.UISnapshot) error {
	if snapshot.Error == "" {
		return nil
	}
	return errors.New(snapshot.Error)
}

func (a *shortcutAdapter) publish() {
	message := a.value.Error
	if a.autostart.Error != "" {
		message = a.autostart.Error
	}
	if a.notifications != nil && a.value.StartupComplete && !a.busy && !a.recording &&
		(a.value.ErrorEvent || a.autostart.Error != "") &&
		message != "" && message != a.lastError {
		a.notifications.Create(notifications.Message{
			Source: "shortcuts", Group: "settings", Severity: notifications.Error,
			Title: "Shortcut settings need attention", SessionDetails: message,
		})
	}
	a.lastError = message
	recoveryRows := a.recoveryRows()
	recoveryMatches := a.matchRecoveryRows(recoveryRows)
	value := struct {
		hotkeysettings.UISnapshot
		Choices             []hotkeyChoice      `json:"choices"`
		RecoveryRows        []hotkeyRecoveryRow `json:"recovery_rows"`
		RecoveryQuery       string              `json:"recovery_query"`
		RecoveryMatches     []string            `json:"recovery_matches"`
		Autostart           autostart.Snapshot  `json:"autostart"`
		Busy                bool                `json:"busy"`
		Recording           bool                `json:"recording"`
		CaptureActive       bool                `json:"capture_active"`
		RecorderError       string              `json:"recorder_error"`
		RecorderLabel       string              `json:"recorder_label"`
		RecorderTitle       string              `json:"recorder_title"`
		RecorderItemTitle   string              `json:"recorder_item_title"`
		RecorderSource      string              `json:"recorder_source_instance"`
		RecorderPhase       string              `json:"recorder_phase"`
		ExternalDialog      bool                `json:"external_dialog"`
		DialogParentMissing bool                `json:"dialog_parent_missing"`
	}{
		UISnapshot: a.value, Autostart: a.autostart, Busy: a.busy || a.draining, Choices: a.choices(),
		RecoveryRows: recoveryRows, RecoveryQuery: a.recoveryQuery, RecoveryMatches: recoveryMatches,
		Recording: a.recording, CaptureActive: a.captureActive, RecorderError: a.recorderError,
		ExternalDialog: a.externalDialog, DialogParentMissing: a.dialogParentMissing,
		RecorderTitle: a.recorderTitle, RecorderItemTitle: a.recorderItemTitle,
		RecorderSource: a.recorderSource,
	}
	if a.draft.valid {
		value.RecorderLabel = a.draft.combination.Label()
	}
	value.RecorderPhase = "waiting"
	if a.recording && a.operationCancel != nil {
		value.RecorderPhase = "saving"
	} else if a.previewPending {
		value.RecorderPhase = "checking"
	} else if len(a.held) != 0 {
		value.RecorderPhase = "held"
	} else if a.previewReady || a.value.Capabilities.Ownership == hotkeysettings.SystemManaged &&
		a.captureActive && a.draft.ready(a.draft.token, false) {
		value.RecorderPhase = "ready"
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
	a.discardPreview()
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
			if a.recording && a.captureActive {
				a.draft.release(len(a.held) != 0)
				if len(a.held) == 0 {
					a.previewCandidate()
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
		if a.busy {
			return true
		}
		if !a.captureActive || a.draft.opening {
			return true
		}
		if (qt.Key(key.Key()) == qt.Key_Return || qt.Key(key.Key()) == qt.Key_Enter) && plain {
			// The confirming Enter itself is consumed through release, but is not part of the chord.
			delete(a.held, scan)
			a.confirmRecording()
			a.held[scan] = true
			return true
		}
		if (qt.Key(key.Key()) == qt.Key_Tab || qt.Key(key.Key()) == qt.Key_Backtab) &&
			key.Modifiers() & ^(qt.KeypadModifier|qt.ShiftModifier) == 0 ||
			qt.Key(key.Key()) == qt.Key_Space && plain {
			return false
		}
		a.discardPreview()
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
	if !a.recording || a.busy || !a.captureActive ||
		(a.value.Capabilities.Ownership != hotkeysettings.SystemManaged &&
			(!a.previewReady || a.previewToken != a.draft.token || !a.value.CanSave)) ||
		!a.draft.ready(a.draft.token, len(a.held) != 0) {
		return false
	}
	if !sameHotkeyTarget(a.value.SelectedTarget, a.recordTarget) ||
		!a.sourceCurrent(a.recordTarget, a.recordSourceGeneration, false) {
		a.recorderError = "This item changed or is unavailable. Cancel and select it again."
		a.publish()
		return false
	}
	command := hotkeysettings.UICommand{
		Action: "record-apply", Combination: a.draft.combination, Target: a.value.SelectedTarget,
		ExpectedRevision: a.recordRevision, ExpectedGeneration: a.recordGeneration,
		ExpectedTargetRevision: a.recordTargetRevision,
	}
	if a.value.Capabilities.Ownership == hotkeysettings.SystemManaged {
		C.runix_capture_stop(a.capture)
		a.captureActive = false
		a.draining = len(a.held) != 0
		a.resumePending = false
		return a.startExternalDialog(command)
	}
	command.Action = "confirm-preview"
	command.PreviewToken = a.previewToken
	a.operationContext, a.operationCancel = context.WithCancel(a.lifetimeContext)
	a.busy = true
	a.value.Completed = false
	a.commands <- shortcutCommand{
		command: command, ctx: a.operationContext,
		sourceGeneration: a.recordSourceGeneration,
	}
	a.publish()
	return true
}

func removeShortcut(ctx context.Context, controller *hotkeysettings.Controller,
	decisions *confirmation.Service, command hotkeysettings.UICommand, itemTitle string, sourceCurrent func() bool,
) hotkeysettings.UISnapshot {
	target := command.Target
	selectCommand := command
	selectCommand.Action = "select"
	snapshot := controller.Run(ctx, selectCommand)
	if snapshot.Error != "" || !sameHotkeyTarget(snapshot.SelectedTarget, target) {
		return snapshot
	}
	command.ExpectedRevision, command.ExpectedGeneration = snapshot.Revision, snapshot.BackendGeneration
	command.ExpectedTargetRevision = snapshot.TargetRevision
	if itemTitle == "" {
		itemTitle = "Show or hide runix"
		if target.Action != "toggle" {
			itemTitle = target.ItemID
		}
	}
	chord, found := "Not set", false
	for _, assignment := range snapshot.Assignments {
		if sameHotkeyTarget(assignment, target) {
			chord, found = assignment.Label(), true
			break
		}
	}
	if !found || !sourceCurrent() {
		snapshot.Error, snapshot.ErrorEvent = "This shortcut changed. Select the item again.", true
		return snapshot
	}
	title := "Remove Hotkey?"
	message := "Remove " + chord + " for " + itemTitle + "? The item and its other preferences will stay unchanged."
	if target.Action == "toggle" {
		message += " You can still open runix from a terminal or application menu."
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
		if outcome == confirmation.Confirmed && ctx.Err() == nil {
			if !sourceCurrent() {
				snapshot.Error = "This item changed. Select it again before removing its shortcut."
				snapshot.ErrorEvent = true
				return snapshot
			}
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
			a.draft.release(false)
		}
		a.previewCandidate()
		a.publish()
	}
}

func (a *shortcutAdapter) stop(app *qt.QApplication) {
	a.stopped = true
	a.discardPreview()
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
