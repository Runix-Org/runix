package product

/*
#cgo CXXFLAGS: -std=c++17
#cgo pkg-config: Qt6Gui wayland-client xkbcommon
#include <stdlib.h>
#include "native_hotkey.h"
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
	pointer   unsafe.Pointer
	handle    cgo.Handle
	ready     chan struct{}
	readyOnce sync.Once
	available bool
	stopped   bool
	next      uint64
	bindings  map[uint64]*nativeBinding
	events    chan hotkeysettings.Event
}

type nativeBinding struct {
	owner      *nativeHotkeys
	id         uint64
	assignment hotkeysettings.Assignment
	reply      chan error
	valid      atomic.Bool
	selected   atomic.Bool
	closed     atomic.Bool
}

func newNativeHotkeys() *nativeHotkeys {
	n := &nativeHotkeys{
		ready: make(chan struct{}), bindings: make(map[uint64]*nativeBinding),
		events: make(chan hotkeysettings.Event, nativeEventCapacity),
	}
	n.handle = cgo.NewHandle(n)
	n.pointer = C.runix_hotkey_new(C.uintptr_t(n.handle))
	return n
}

func (n *nativeHotkeys) Events() <-chan hotkeysettings.Event { return n.events }

func (n *nativeHotkeys) Capabilities() hotkeysettings.Capabilities {
	return hotkeysettings.Capabilities{
		Ownership: hotkeysettings.ApplicationManaged,
		Keyboard:  true, PressRelease: true, StructuredConflict: true, RecorderSuspends: true,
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
		return nil, errors.New("global shortcuts are unavailable: this Wayland session must support vicinae-hotkey-v1")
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
	C.runix_hotkey_delete(n.pointer)
	n.pointer = nil
	clear(n.bindings)
	n.readyOnce.Do(func() { close(n.ready) })
	n.handle.Delete()
}

// enqueueEvent keeps one pending phase per binding and the latest availability.
// A busy owner never blocks Qt or builds a queue of repeated command executions.
func (n *nativeHotkeys) enqueueEvent(event hotkeysettings.Event) {
	var pending [nativeEventCapacity]hotkeysettings.Event
	count := 0
	var available hotkeysettings.Event
	hasAvailability := false
	retain := func(candidate hotkeysettings.Event) {
		if candidate.Kind == "available" {
			available, hasAvailability = candidate, true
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
		n.enqueueEvent(hotkeysettings.Event{Kind: "available", Available: n.available})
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
		labels := []string{"Already in use", "Not allowed by the compositor", "Unsupported key combination"}
		label := "Unknown denial reason"
		if int(reason) < len(labels) {
			label = labels[int(reason)]
		}
		result := hotkeysettings.ResultError
		switch reason {
		case 0:
			result = hotkeysettings.ResultConflict
		case 1:
			result = hotkeysettings.ResultDenied
		case 2:
			result = hotkeysettings.ResultUnsupported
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
		n.enqueueEvent(hotkeysettings.Event{
			Kind: "activation", BindingID: b.assignment.ID, Binding: b, Phase: phase,
			Timestamp: uint64(timestamp),
			Context:   hotkeysettings.ActivationContext{Serial: reason, Timestamp: uint64(timestamp)},
		})
	}
}
