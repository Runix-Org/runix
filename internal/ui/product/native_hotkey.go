package product

/*
#cgo CXXFLAGS: -std=c++17
#cgo pkg-config: Qt6Gui wayland-client xkbcommon
#include <stdlib.h>
#include "native_hotkey.h"
#include "protocols/generated/xx-hotkey-v1-client-protocol.h"
*/
import "C"

import (
	"context"
	"errors"
	"fmt"
	"runtime/cgo"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"runix/internal/hotkeysettings"

	"github.com/mappu/miqt/qt6/mainthread"
)

const nativeEventCapacity = 256

type nativeHotkeys struct {
	pointer        unsafe.Pointer
	handle         cgo.Handle
	ready          chan struct{}
	readyOnce      sync.Once
	available      bool
	stopped        bool
	next           uint64
	activationNext uint64
	bindings       map[uint64]*nativeBinding
	activations    map[uint64]*nativeActivation
	events         chan hotkeysettings.Event
}
type nativeBinding struct {
	owner      *nativeHotkeys
	id         uint64
	assignment hotkeysettings.Assignment
	reply      chan error
	opMu       sync.Mutex
	valid      atomic.Bool
	selected   atomic.Bool
	closed     atomic.Bool
}
type nativeActivation struct {
	owner    *nativeHotkeys
	id       uint64
	current  func() bool
	valid    atomic.Bool
	targeted atomic.Bool
	timer    *time.Timer
}

func newNativeHotkeys() *nativeHotkeys {
	n := &nativeHotkeys{
		ready: make(chan struct{}), bindings: make(map[uint64]*nativeBinding),
		activations: make(map[uint64]*nativeActivation),
		events:      make(chan hotkeysettings.Event, nativeEventCapacity),
	}
	n.handle = cgo.NewHandle(n)
	n.pointer = C.runix_hotkey_new(C.uintptr_t(n.handle))
	return n
}

// Discover waits for Qt's registry round trip, never a desktop-name heuristic.
func (n *nativeHotkeys) Discover(ctx context.Context) (hotkeysettings.Backend, error) {
	bounded, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	select {
	case <-bounded.Done():
		return nil, bounded.Err()
	case <-n.ready:
	}
	result := make(chan int, 1)
	mainthread.Start(func() {
		if n.stopped || n.pointer == nil {
			result <- -1
			return
		}
		result <- int(C.runix_hotkey_status(n.pointer))
	})
	select {
	case <-bounded.Done():
		return nil, bounded.Err()
	case status := <-result:
		switch status {
		case 1:
			return n, nil
		case 0:
			return nil, &hotkeysettings.OperationError{
				Result: hotkeysettings.ResultUnsupported, Message: "This session does not provide XX hotkeys.",
			}
		default:
			return nil, &hotkeysettings.OperationError{
				Result: hotkeysettings.ResultUnavailable, Code: "restart_required",
				Message: "The Wayland connection stopped. Restart runix.",
			}
		}
	}
}

// Retire is a GUI barrier: no old native registration survives successful return.
func (n *nativeHotkeys) Retire(ctx context.Context) error {
	result := make(chan error, 1)
	mainthread.Start(func() {
		if ctx.Err() != nil {
			result <- ctx.Err()
			return
		}
		if !n.stopped && n.pointer != nil {
			for _, binding := range n.bindings {
				binding.invalidate()
			}
			C.runix_hotkey_retire(n.pointer)
			clear(n.bindings)
		}
		result <- nil
	})
	select {
	case <-ctx.Done():
		return ctx.Err()
	case err := <-result:
		return err
	}
}

func (n *nativeHotkeys) PrepareActivation(activation hotkeysettings.ActivationContext, appID string) *nativeActivation {
	if opaque, handled := n.nativeActivationFromContext(activation.Opaque); handled {
		return opaque
	}
	if token, ok := activation.Opaque.(string); ok {
		return n.PrepareExternalActivation(token)
	}
	if activation.Serial == 0 || appID == "" || n.stopped || n.pointer == nil {
		return nil
	}
	a := n.newActivation()
	if a == nil {
		return nil
	}
	app := C.CString(appID)
	defer C.free(unsafe.Pointer(app))
	if C.runix_hotkey_activation_prepare(n.pointer, C.uint64_t(a.id), C.uint32_t(activation.Serial), app) == 0 {
		a.Cancel()
		return nil
	}
	return a
}

func (n *nativeHotkeys) PrepareExternalActivation(token string) *nativeActivation {
	if token == "" || n.stopped || n.pointer == nil {
		return nil
	}
	a := n.newActivation()
	if a == nil {
		return nil
	}
	value := C.CString(token)
	defer C.free(unsafe.Pointer(value))
	if C.runix_hotkey_activation_external(n.pointer, C.uint64_t(a.id), value) == 0 {
		a.Cancel()
		return nil
	}
	return a
}

func (n *nativeHotkeys) nativeActivationFromContext(opaque any) (*nativeActivation, bool) {
	a, ok := opaque.(*nativeActivation)
	if !ok {
		return nil, false
	}
	if a.owner != n || !a.valid.Load() {
		return nil, true
	}
	return a, true
}

func (n *nativeHotkeys) newActivation() *nativeActivation {
	for _, previous := range n.activations {
		previous.Cancel()
	}
	n.activationNext++
	a := &nativeActivation{owner: n, id: n.activationNext}
	a.valid.Store(true)
	n.activations[a.id] = a
	a.timer = time.AfterFunc(2*time.Second, a.Cancel)
	return a
}

func (a *nativeActivation) claimWindow(objectName string, current func() bool) bool {
	if a == nil || a.owner == nil || !a.valid.Load() || objectName == "" ||
		!a.targeted.CompareAndSwap(false, true) {
		return false
	}
	a.current = current
	if current != nil && !current() {
		a.Cancel()
		return false
	}
	return true
}

func (a *nativeActivation) ActivateWindow(objectName string, current func() bool) bool {
	if !a.claimWindow(objectName, current) {
		return false
	}
	name := C.CString(objectName)
	defer C.free(unsafe.Pointer(name))
	if C.runix_hotkey_activation_target(a.owner.pointer, C.uint64_t(a.id), name) == 0 {
		a.Cancel()
		return false
	}
	return true
}

func (a *nativeActivation) Cancel() {
	if a == nil || !a.valid.CompareAndSwap(true, false) {
		return
	}
	if a.timer != nil {
		a.timer.Stop()
	}
	mainthread.Start(func() {
		n := a.owner
		if n.activations[a.id] != a {
			return
		}
		if !n.stopped && n.pointer != nil {
			C.runix_hotkey_activation_cancel(n.pointer, C.uint64_t(a.id))
		}
		delete(n.activations, a.id)
	})
}

func (n *nativeHotkeys) Events() <-chan hotkeysettings.Event { return n.events }

func (n *nativeHotkeys) Capabilities() hotkeysettings.Capabilities {
	return hotkeysettings.Capabilities{
		Ownership: hotkeysettings.ApplicationManaged,
		Keyboard:  true, PressRelease: true, AtomicRebind: true, StructuredConflict: true, RecorderSuspends: true,
	}
}

// Request waits outside the serial owner while Qt dispatches its own display.
func (n *nativeHotkeys) Request(
	ctx context.Context, assignment hotkeysettings.Assignment,
) (hotkeysettings.Binding, error) {
	if err := assignment.Validate(); err != nil {
		return nil, err
	}
	if assignment.Preferred == nil {
		return nil, errors.New("choose a keyboard shortcut before registering it")
	}
	if err := assignment.Preferred.Validate(); err != nil {
		return nil, err
	}
	if assignment.Preferred.Kind != "keyboard" {
		return nil, errors.New("the native Wayland backend supports keyboard shortcuts only")
	}
	combination := assignment.Preferred.Keyboard
	bounded, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	select {
	case <-bounded.Done():
		return nil, bounded.Err()
	case <-n.ready:
	}
	created := make(chan *nativeBinding, 1)
	mainthread.Start(func() {
		if n.stopped || !n.available || bounded.Err() != nil {
			created <- nil
			return
		}
		n.next++
		b := &nativeBinding{owner: n, id: n.next, assignment: assignment, reply: make(chan error, 1)}
		n.bindings[b.id] = b
		description := C.CString(nativeDescription(assignment))
		defer C.free(unsafe.Pointer(description))
		if C.runix_hotkey_bind(n.pointer, C.uint64_t(b.id), C.uint32_t(combination.Keysym),
			C.uint32_t(combination.Modifiers), description) == 0 {
			delete(n.bindings, b.id)
			created <- nil
			return
		}
		created <- b
	})
	var b *nativeBinding
	select {
	case b = <-created:
	case <-bounded.Done():
		mainthread.Start(func() {
			select {
			case abandoned := <-created:
				if abandoned != nil {
					abandoned.closeOnGUI()
				}
			default:
			}
		})
		return nil, bounded.Err()
	}
	if b == nil {
		return nil, errors.New("global shortcuts are unavailable: " +
			"this Wayland session must support xx_hotkey_manager_v1")
	}
	select {
	case err := <-b.reply:
		if err == nil && bounded.Err() == nil {
			return b, nil
		}
		b.Close()
		if err != nil {
			return nil, err
		}
		return nil, bounded.Err()
	case <-bounded.Done():
		b.Close()
		return nil, fmt.Errorf("the compositor did not confirm the shortcut: %w", bounded.Err())
	}
}

func (b *nativeBinding) Reconfigure(ctx context.Context, assignment hotkeysettings.Assignment) error {
	if err := assignment.Validate(); err != nil {
		return err
	}
	if assignment.Preferred == nil {
		return errors.New("choose a keyboard shortcut before changing it")
	}
	if err := assignment.Preferred.Validate(); err != nil {
		return err
	}
	if assignment.Preferred.Kind != "keyboard" {
		return errors.New("the native Wayland backend supports keyboard shortcuts only")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	b.opMu.Lock()
	defer b.opMu.Unlock()
	if !b.Valid() {
		return errors.New("the global shortcut is no longer active")
	}
	combo := assignment.Preferred.Keyboard
	marshaled := false
	var phaseMu sync.Mutex
	phase := make(chan bool, 1)
	mainthread.Start(func() {
		phaseMu.Lock()
		if ctx.Err() != nil || b.owner.stopped || b.owner.bindings[b.id] != b || !b.Valid() {
			phaseMu.Unlock()
			phase <- false
			return
		}
		description := C.CString(nativeDescription(assignment))
		ok := C.runix_hotkey_reconfigure(b.owner.pointer, C.uint64_t(b.id),
			C.uint32_t(combo.Keysym), C.uint32_t(combo.Modifiers), description) != 0
		C.free(unsafe.Pointer(description))
		marshaled = ok
		phaseMu.Unlock()
		phase <- ok
	})
	select {
	case ok := <-phase:
		if !ok {
			if err := ctx.Err(); err != nil {
				return err
			}
			return errors.New("the global shortcut could not be reconfigured")
		}
	case <-ctx.Done():
		phaseMu.Lock()
		alreadyMarshaled := marshaled
		phaseMu.Unlock()
		if !alreadyMarshaled {
			return ctx.Err()
		}
		if !<-phase {
			return errors.New("the global shortcut could not be reconfigured")
		}
	}
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	select {
	case err := <-b.reply:
		return err
	case <-timer.C:
		b.Close()
		return errors.New("the compositor did not acknowledge the shortcut change; the binding was retired")
	}
}

func nativeDescription(assignment hotkeysettings.Assignment) string {
	if assignment.Action == "command" {
		return "Open runix command"
	}
	return "Show or hide runix"
}

func (b *nativeBinding) ID() uint64  { return b.id }
func (b *nativeBinding) Valid() bool { return b.valid.Load() && !b.closed.Load() }
func (b *nativeBinding) Activate() {
	mainthread.Start(func() {
		if !b.owner.stopped && !b.closed.Load() && b.owner.bindings[b.id] == b && b.valid.Load() {
			C.runix_hotkey_select(b.owner.pointer, C.uint64_t(b.id))
			b.selected.Store(true)
		}
	})
}

func (b *nativeBinding) Close() {
	b.invalidate()
	mainthread.Start(b.closeOnGUI)
}

func (b *nativeBinding) invalidate() {
	b.closed.Store(true)
	b.valid.Store(false)
	b.selected.Store(false)
}

func (b *nativeBinding) closeOnGUI() {
	n := b.owner
	b.invalidate()
	if !n.stopped && n.bindings[b.id] == b {
		C.runix_hotkey_close(n.pointer, C.uint64_t(b.id))
		delete(n.bindings, b.id)
	}
}

func (n *nativeHotkeys) stop() {
	n.stopped = true
	for _, binding := range n.bindings {
		binding.closed.Store(true)
		binding.valid.Store(false)
		binding.selected.Store(false)
	}
	for _, activation := range n.activations {
		activation.valid.Store(false)
		if activation.timer != nil {
			activation.timer.Stop()
		}
	}
	C.runix_hotkey_delete(n.pointer)
	n.pointer = nil
	clear(n.activations)
	clear(n.bindings)
	n.readyOnce.Do(func() { close(n.ready) })
	n.handle.Delete()
}

// enqueueEvent keeps one pending phase per binding, capability loss and latest availability.
// A busy owner never blocks Qt or builds a queue of repeated command executions.
func (n *nativeHotkeys) enqueueEvent(event hotkeysettings.Event) {
	var pending [nativeEventCapacity]hotkeysettings.Event
	count := 0
	var available, lost hotkeysettings.Event
	hasAvailability, hasLoss := false, false
	retain := func(candidate hotkeysettings.Event) {
		if candidate.Kind == "available" {
			available, hasAvailability = candidate, true
			if !candidate.Available {
				lost, hasLoss = candidate, true
			}
			return
		}
		binding, ok := candidate.Binding.(*nativeBinding)
		if !ok || n.bindings[binding.id] != binding || binding.closed.Load() {
			return
		}
		if candidate.Kind == "activation" && !binding.Valid() {
			return
		}
		for i := range count {
			if pending[i].Binding == binding && pending[i].Kind == candidate.Kind &&
				(pending[i].Phase == candidate.Phase ||
					candidate.Kind == "activation" && candidate.Phase == "pressed") {
				return
			}
		}
		pending[count] = candidate
		count++
	}
	for {
		select {
		case queued := <-n.events:
			retain(queued)
		default:
			retain(event)
			for i := range count {
				n.events <- pending[i]
			}
			if hasLoss && available.Available {
				n.events <- lost
			}
			if hasAvailability {
				n.events <- available
			}
			return
		}
	}
}

//export runixHotkeyEvent
func runixHotkeyEvent(handle C.uintptr_t, id C.uint64_t, kind C.int,
	reason C.uint32_t, message *C.char, timestamp C.uint32_t,
) {
	n, ok := cgo.Handle(handle).Value().(*nativeHotkeys)
	if !ok {
		panic("invalid native hotkey handle")
	}
	nativeHotkeyEvent(n, uint64(id), int(kind), uint32(reason), C.GoString(message), uint32(timestamp))
}

//export runixHotkeyActivationCurrent
func runixHotkeyActivationCurrent(handle C.uintptr_t, id C.uint64_t) C.int {
	n, ok := cgo.Handle(handle).Value().(*nativeHotkeys)
	if !ok || n.stopped {
		return 0
	}
	a := n.activations[uint64(id)]
	if a == nil || !a.valid.Load() || a.current != nil && !a.current() {
		return 0
	}
	return 1
}

func nativeHotkeyEvent(n *nativeHotkeys, id uint64, kind int, reason uint32, message string, timestamp uint32) {
	if n.stopped {
		return
	}
	if kind == 0 {
		n.available = reason != 0
		if !n.available {
			for _, binding := range n.bindings {
				binding.valid.Store(false)
				binding.selected.Store(false)
			}
		}
		n.readyOnce.Do(func() { close(n.ready) })
		code := message
		if code == "" {
			code = "xx_absent"
			if n.available {
				code = "xx_available"
			}
		}
		n.enqueueEvent(hotkeysettings.Event{Kind: "available", Available: n.available, Code: code})
		return
	}
	b := n.bindings[id]
	if b == nil || b.closed.Load() {
		return
	}
	if !b.valid.Load() && kind != 1 && kind != 2 {
		return
	}
	switch kind {
	case 1:
		b.valid.Store(true)
		select {
		case b.reply <- nil:
		default:
		}
	case 2:
		label := "Unknown denial reason"
		result := hotkeysettings.ResultError
		switch reason {
		case uint32(C.XX_HOTKEY_V1_DENY_REASON_ALREADY_BOUND):
			label = "Already in use"
			result = hotkeysettings.ResultConflict
		case uint32(C.XX_HOTKEY_V1_DENY_REASON_NOT_PERMITTED):
			label = "Not allowed by the compositor"
			result = hotkeysettings.ResultDenied
		}
		select {
		case b.reply <- &hotkeysettings.OperationError{
			Result: result, Message: fmt.Sprintf("%s (reason %d). %s", label, reason, message),
		}:
		default:
		}
	case 3:
		b.valid.Store(false)
		b.selected.Store(false)
		// enqueueEvent discards closed generations, keeping pending work bounded.
		n.enqueueEvent(hotkeysettings.Event{
			Kind: "revoked", BindingID: b.assignment.ID, Binding: b, Reason: reason, Message: message,
		})
	case 4, 5:
		if !b.selected.Load() {
			return
		}
		phase := "pressed"
		if kind == 5 {
			phase = "released"
		}
		activation := hotkeysettings.ActivationContext{Serial: reason, Timestamp: uint64(timestamp)}
		if kind == 4 {
			activation.Opaque = n.PrepareActivation(activation, "runix")
		}
		n.enqueueEvent(hotkeysettings.Event{
			Kind: "activation", BindingID: b.assignment.ID, Binding: b, Phase: phase,
			Timestamp: uint64(timestamp), Context: activation,
		})
	}
}
