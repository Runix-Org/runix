// Package launcher adapts bounded activation requests to a QML window.
package launcher

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/mainthread"
	"github.com/mappu/miqt/qt6/qml"
	"runix/internal/settingsnavigation"
	"runix/internal/ui/qmlasset"
)

//go:embed Lifecycle.qml.gz
var documentGzip string

var document = qmlasset.MustDecode("Lifecycle.qml", documentGzip)

// Adapter owns activation state. Stop on the GUI thread before deleting the engine.
type Adapter struct {
	engine       *qml.QQmlApplicationEngine
	object       *qt.QObject
	ctx          context.Context
	cancel       context.CancelFunc
	stopped      atomic.Bool
	pending      atomic.Bool
	workers      sync.WaitGroup
	hyprland     bool
	previousMu   sync.Mutex
	previous     client
	activeCancel context.CancelFunc
	beforeShow   func()
	prepareShow  func(context.Context) error
	navigation   func(string) bool
	operations   chan queuedOperation
	onError      func(error)
	queueMu      sync.Mutex
	quitting     atomic.Bool
}

type queuedOperation struct {
	command string
	ready   <-chan struct{}
}

// SetBeforeShow installs a GUI-thread hook called before a hidden window is shown.
func (a *Adapter) SetBeforeShow(hook func()) {
	a.beforeShow = hook
}

// SetPrepareShow installs a worker-thread hook called before a hidden window is shown.
func (a *Adapter) SetPrepareShow(hook func(context.Context) error) {
	a.prepareShow = hook
}

// SetNavigationHandler installs the GUI-thread settings navigation hook.
func (a *Adapter) SetNavigationHandler(handler func(string) bool) {
	a.navigation = handler
}

// CancelQuit reopens lifecycle admission after a guarded Quit was refused.
// Call on the GUI thread while the application and its models are still alive.
func (a *Adapter) CancelQuit() {
	a.quitting.Store(false)
}

// HideAfterLaunch synchronously hides without restoring the previously focused client.
// It cancels owned activation work so it cannot later show or refocus the window.
// Call on the GUI thread.
func (a *Adapter) HideAfterLaunch() bool {
	if a.stopped.Load() {
		return false
	}
	a.previousMu.Lock()
	a.previous = client{}
	if a.activeCancel != nil {
		a.activeCancel()
	}
	a.previousMu.Unlock()

	expression := qml.NewQQmlExpression2(a.engine.RootContext(), a.object, "applyHide()")
	defer expression.Delete()
	result := expression.Evaluate()
	runtime.SetFinalizer(result, nil)
	defer result.Delete()
	return !expression.HasError()
}

// Install exposes launcher before loading the visual tree. Hyprland focus is opt-in.
func Install(engine *qml.QQmlApplicationEngine, hyprland, hidden bool) (*Adapter, error) {
	component := qml.NewQQmlComponent2(engine.QQmlEngine)
	defer component.Delete()
	url := qt.NewQUrl3("qrc:/runix/launcher/Lifecycle.qml")
	defer url.Delete()
	component.SetData(document, url)
	if !component.IsReady() {
		return nil, fmt.Errorf("load launcher lifecycle: %s", component.ErrorString())
	}
	object := component.Create(engine.RootContext())
	if object == nil {
		return nil, errors.New("create launcher lifecycle: see Qt errors above")
	}
	object.SetParent(engine.RootContext().QObject)
	engine.RootContext().SetContextProperty("launcher", object)
	value := qt.NewQVariant8(hidden)
	engine.RootContext().SetContextProperty2("launcherStartHidden", value)
	value.Delete()
	ctx, cancel := context.WithCancel(context.Background())
	a := &Adapter{
		engine: engine, object: object, ctx: ctx, cancel: cancel, hyprland: hyprland,
		operations: make(chan queuedOperation, 32),
	}
	a.workers.Add(1)
	go a.runOperations()
	model := qt.NewQAbstractListModel2(engine.QObject)
	model.OnRowCount(func(parent *qt.QModelIndex) int {
		if parent.IsValid() {
			return 0
		}
		return 1
	})
	model.OnData(func(_ *qt.QModelIndex, _ int) *qt.QVariant { return qt.NewQVariant() })
	model.OnRoleNames(func(_ func() map[int][]byte) map[int][]byte {
		return map[int][]byte{int(qt.UserRole) + 1: []byte("command")}
	})
	model.OnFlags(func(super func(*qt.QModelIndex) qt.ItemFlag, index *qt.QModelIndex) qt.ItemFlag {
		return super(index) | qt.ItemIsEditable
	})
	model.OnSetData(func(_ func(*qt.QModelIndex, *qt.QVariant, int) bool,
		index *qt.QModelIndex, value *qt.QVariant, role int,
	) bool {
		if a.stopped.Load() || !index.IsValid() || role != int(qt.UserRole)+1 {
			return false
		}
		command := value.ToString()
		if !isActivationCommand(command) {
			return false
		}
		return a.Request(command)
	})
	engine.RootContext().SetContextProperty("launcherCommands", model.QObject)
	return a, nil
}

// SetErrorHandler installs a GUI-thread callback for accepted operations that fail.
func (a *Adapter) SetErrorHandler(handler func(error)) {
	a.onError = handler
}

// Enqueue accepts an operation without waiting for GUI execution.
func (a *Adapter) Enqueue(operation string) error {
	return a.enqueue(operation, nil)
}

// EnqueueAfterReply reserves a bounded queue slot and returns a release function.
func (a *Adapter) EnqueueAfterReply(operation string) (func(), error) {
	gate := make(chan struct{})
	if err := a.enqueue(operation, gate); err != nil {
		return nil, err
	}
	return func() { close(gate) }, nil
}

func (a *Adapter) enqueue(operation string, gate <-chan struct{}) error {
	a.queueMu.Lock()
	defer a.queueMu.Unlock()
	if a.stopped.Load() || a.quitting.Load() {
		return errors.New("launcher is stopping")
	}
	select {
	case a.operations <- queuedOperation{command: operation, ready: gate}:
		if operation == "quit" {
			a.quitting.Store(true)
		}
		return nil
	default:
		return errors.New("launcher activation queue is full")
	}
}

func (a *Adapter) runOperations() {
	defer a.workers.Done()
	for {
		select {
		case <-a.ctx.Done():
			return
		case queued := <-a.operations:
			if queued.ready != nil {
				select {
				case <-a.ctx.Done():
					return
				case <-queued.ready:
				}
			}
			if a.ctx.Err() != nil {
				return
			}
			if queued.command == "quit" {
				mainthread.Start(func() {
					if !a.stopped.Load() {
						qt.QCoreApplication_Quit()
					}
				})
				continue
			}
			if err := a.Handle(a.ctx, queued.command); err != nil && a.ctx.Err() == nil {
				fmt.Fprintln(os.Stderr, err)
				if a.onError != nil {
					mainthread.Start(func() {
						if !a.stopped.Load() {
							a.onError(err)
						}
					})
				}
			}
		}
	}
}

// Request submits a GUI-originated operation without blocking the event loop.
// Call only on the GUI thread, including during shutdown.
func (a *Adapter) Request(command string) bool {
	return a.requestGuarded(command, nil, nil)
}

// RequestGuarded revalidates a hotkey before each GUI operation. The visibility
// hook runs on the GUI thread immediately before the accepted show or hide.
func (a *Adapter) RequestGuarded(command string, valid func() bool, visibility func(bool)) bool {
	if valid == nil || !valid() {
		return false
	}
	return a.requestGuarded(command, valid, visibility)
}

func (a *Adapter) requestGuarded(command string, valid func() bool, visibility func(bool)) bool {
	if command != "show" && command != "hide" && command != "toggle" &&
		command != "focus-settings" && !isSettingsCommand(command) {
		return false
	}
	ctx, cancel := context.WithTimeout(a.ctx, 1500*time.Millisecond)
	a.previousMu.Lock()
	if a.stopped.Load() || a.quitting.Load() || !a.pending.CompareAndSwap(false, true) {
		a.previousMu.Unlock()
		cancel()
		return false
	}
	a.activeCancel = cancel
	a.workers.Add(1)
	a.previousMu.Unlock()
	go func() {
		defer a.workers.Done()
		defer a.finishActivation()
		if err := a.handleGuarded(ctx, command, valid, visibility); err != nil && ctx.Err() == nil {
			fmt.Fprintln(os.Stderr, err)
		}
	}()
	return true
}

// RequestNavigation shows the launcher and submits one guarded internal navigation.
// Call on the GUI thread. Repeated requests are rejected rather than queued.
func (a *Adapter) RequestNavigation(valid, navigate func() bool) bool {
	if valid == nil || navigate == nil || !valid() {
		return false
	}
	ctx, cancel := context.WithTimeout(a.ctx, 1500*time.Millisecond)
	a.previousMu.Lock()
	if a.stopped.Load() || a.quitting.Load() || !a.pending.CompareAndSwap(false, true) {
		a.previousMu.Unlock()
		cancel()
		return false
	}
	a.activeCancel = cancel
	a.workers.Add(1)
	a.previousMu.Unlock()
	go func() {
		defer a.workers.Done()
		defer a.finishActivation()
		if err := a.handleGuarded(ctx, "show", valid, nil); err != nil {
			return
		}
		done := make(chan struct{}, 1)
		mainthread.Start(func() {
			if !a.stopped.Load() && !a.quitting.Load() && ctx.Err() == nil && valid() {
				navigate()
			}
			done <- struct{}{}
		})
		select {
		case <-done:
		case <-ctx.Done():
		}
	}()
	return true
}

// RequestRootNavigation prepares window policy before installing a root and mapping it.
// Installation and showing run together on the GUI thread; failed preparation keeps the old screen.
func (a *Adapter) RequestRootNavigation(valid, install func() bool, finished func(bool)) bool {
	if valid == nil || install == nil || finished == nil || !valid() {
		return false
	}
	ctx, cancel := context.WithTimeout(a.ctx, 1500*time.Millisecond)
	a.previousMu.Lock()
	if a.stopped.Load() || a.quitting.Load() || !a.pending.CompareAndSwap(false, true) {
		a.previousMu.Unlock()
		cancel()
		return false
	}
	a.activeCancel = cancel
	a.workers.Add(1)
	a.previousMu.Unlock()
	go func() {
		defer a.workers.Done()
		opened := false
		_ = a.handleNavigation(ctx, "show", valid, nil, func() bool {
			opened = install()
			return opened
		})
		a.finishActivation()
		mainthread.Start(func() {
			if !a.stopped.Load() {
				finished(opened)
			}
		})
	}()
	return true
}

func (a *Adapter) finishActivation() {
	a.previousMu.Lock()
	if a.activeCancel != nil {
		a.activeCancel()
		a.activeCancel = nil
	}
	a.pending.Store(false)
	a.previousMu.Unlock()
}

// Stop cancels requests and joins only adapter-owned workers, never GUI callbacks.
func (a *Adapter) Stop() {
	if a.stopped.Swap(true) {
		return
	}
	a.cancel()
	a.workers.Wait()
	qt.QCoreApplication_SendPostedEvents2(nil, int(qt.QEvent__MetaCall))
}

type guiReply struct {
	visible bool
	err     error
}

func (a *Adapter) gui(ctx context.Context, command string, valid func() bool, visibility func(bool)) (bool, error) {
	return a.guiNavigation(ctx, command, valid, visibility, nil)
}

func (a *Adapter) guiNavigation(ctx context.Context, command string, valid func() bool,
	visibility func(bool), install func() bool,
) (bool, error) {
	done := make(chan guiReply, 1)
	mainthread.Start(func() {
		if a.stopped.Load() || ctx.Err() != nil {
			return
		}
		if valid != nil && (a.quitting.Load() || !valid()) {
			done <- guiReply{err: errors.New("command shortcut is no longer active")}
			return
		}
		if command == "show" && a.beforeShow != nil {
			visible := qml.NewQQmlExpression2(a.engine.RootContext(), a.object, "window.visible")
			state := visible.Evaluate()
			runtime.SetFinalizer(state, nil)
			wasVisible := !visible.HasError() && state.ToBool()
			state.Delete()
			visible.Delete()
			if !wasVisible {
				a.beforeShow()
			}
		}
		if install != nil && !install() {
			done <- guiReply{err: errors.New("could not open the requested screen")}
			return
		}
		if visibility != nil && (command == "show" || command == "hide") {
			visibility(command == "show")
		}
		source := "window.visible"
		switch command {
		case "show":
			source = "applyShow()"
		case "hide":
			source = "applyHide()"
		}
		expression := qml.NewQQmlExpression2(a.engine.RootContext(), a.object, source)
		defer expression.Delete()
		result := expression.Evaluate()
		runtime.SetFinalizer(result, nil)
		defer result.Delete()
		if expression.HasError() {
			done <- guiReply{err: errors.New("cannot update launcher window")}
			return
		}
		done <- guiReply{visible: result.ToBool()}
	})
	select {
	case reply := <-done:
		return reply.visible, reply.err
	case <-ctx.Done():
		return false, ctx.Err()
	}
}

// Handle accepts one operation at a time; callers never wait for a previous request.
func (a *Adapter) Handle(parent context.Context, command string) error {
	if !isActivationCommand(command) && !isSettingsCommand(command) && command != "focus-settings" {
		return errors.New("unknown activation command")
	}
	if isSettingsCommand(command) && a.navigation == nil {
		return errors.New("settings navigation is unavailable")
	}
	ctx, cancel := context.WithTimeout(parent, 2*time.Second)
	a.previousMu.Lock()
	if a.stopped.Load() {
		a.previousMu.Unlock()
		cancel()
		return errors.New("launcher is stopping")
	}
	if !a.pending.CompareAndSwap(false, true) {
		a.previousMu.Unlock()
		cancel()
		return errors.New("launcher activation is busy")
	}
	a.activeCancel = cancel
	a.previousMu.Unlock()
	defer a.finishActivation()
	return a.handle(ctx, command)
}

func isActivationCommand(command string) bool {
	return command == "show" || command == "hide" || command == "toggle"
}

func isSettingsCommand(command string) bool {
	return command == "settings" || strings.HasPrefix(command, "settings:")
}

func (a *Adapter) handle(parent context.Context, command string) error {
	return a.handleGuarded(parent, command, nil, nil)
}

func (a *Adapter) handleGuarded(parent context.Context, command string,
	valid func() bool, visibility func(bool),
) error {
	return a.handleNavigation(parent, command, valid, visibility, nil)
}

func (a *Adapter) handleNavigation(parent context.Context, command string,
	valid func() bool, visibility func(bool), install func() bool,
) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	stop := context.AfterFunc(a.ctx, cancel)
	defer stop()
	if command == "focus-settings" {
		if a.hyprland {
			return focusOwnWindow(ctx, "runix Settings")
		}
		return nil
	}
	if isSettingsCommand(command) {
		if _, routeErr := settingsnavigation.ParseDestination(navigationDestination(command)); routeErr != nil {
			return fmt.Errorf("settings destination %q is unavailable", command)
		}
		if err := a.navigate(ctx, navigationDestination(command)); err != nil {
			return err
		}
		if a.hyprland {
			return focusOwnWindow(ctx, "runix Settings")
		}
		return nil
	}
	visible, err := a.gui(ctx, "state", valid, nil)
	if err != nil {
		return err
	}
	show := command == "show" || command == "toggle" && !visible
	if !show && !visible {
		return nil
	}
	var active client
	var focusErr error
	if a.hyprland {
		active, focusErr = activeClient(ctx)
		if focusErr != nil && show {
			return focusErr
		}
	}
	if show && !visible && a.prepareShow != nil {
		if err = a.prepareShow(ctx); err != nil {
			return err
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		if a.stopped.Load() || a.quitting.Load() || valid != nil && !valid() {
			return errors.New("launcher activation is no longer active")
		}
	}
	if show {
		a.previousMu.Lock()
		a.previous = active
		a.previousMu.Unlock()
		if _, err = a.guiNavigation(ctx, "show", valid, visibility, install); err != nil {
			return err
		}
		if a.hyprland {
			return focusOwn(ctx)
		}
		return nil
	}
	if _, err = a.gui(ctx, "hide", valid, visibility); err != nil {
		return err
	}
	a.previousMu.Lock()
	previous := a.previous
	a.previous = client{}
	a.previousMu.Unlock()
	if focusErr != nil {
		return focusErr
	}
	if a.hyprland && visible && active.PID == os.Getpid() && active.Title != "runix Settings" {
		return restoreFocus(ctx, previous)
	}
	return nil
}

func (a *Adapter) navigate(ctx context.Context, section string) error {
	done := make(chan bool, 1)
	mainthread.Start(func() {
		if a.stopped.Load() || ctx.Err() != nil {
			return
		}
		done <- a.navigation(section)
	})
	select {
	case ok := <-done:
		if !ok {
			return fmt.Errorf("settings section %q is unavailable", section)
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func navigationDestination(operation string) string {
	if operation == "settings" {
		return "general"
	}
	return strings.TrimPrefix(operation, "settings:")
}
