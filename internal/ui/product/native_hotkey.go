package product

/*
#cgo CXXFLAGS: -std=c++17
#cgo pkg-config: Qt6Gui wayland-client xkbcommon
#include "native_hotkey.h"
*/
import "C"

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"runtime"
	"runtime/cgo"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"runix/internal/hotkeysettings"
	"runix/internal/waylandhotkey"

	"github.com/mappu/miqt/qt6/mainthread"
)

// Keep the protocol notices in the distributed executable as well as source.
//
//go:embed hotkey-protocol.LICENSE
var hotkeyProtocolLicense string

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
	toggle    func(uint32)
	license   string
}

type nativeBinding struct {
	owner *nativeHotkeys
	id    uint64
	reply chan error
	valid atomic.Bool
}

func newNativeHotkeys(toggle func(uint32)) *nativeHotkeys {
	n := &nativeHotkeys{
		ready: make(chan struct{}), bindings: make(map[uint64]*nativeBinding),
		events: make(chan hotkeysettings.Event, 16), toggle: toggle, license: hotkeyProtocolLicense,
	}
	n.handle = cgo.NewHandle(n)
	n.pointer = C.runix_hotkey_new(C.uintptr_t(n.handle))
	return n
}

func (n *nativeHotkeys) Events() <-chan hotkeysettings.Event { return n.events }

// Request waits on the worker while Qt continues dispatching its own display.
func (n *nativeHotkeys) Request(
	ctx context.Context, combination waylandhotkey.Combination,
) (hotkeysettings.Binding, error) {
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
		b := &nativeBinding{owner: n, id: n.next, reply: make(chan error, 1)}
		n.bindings[b.id] = b
		if C.runix_hotkey_bind(n.pointer, C.uint64_t(b.id), C.uint32_t(combination.Keysym),
			C.uint32_t(combination.Modifiers)) == 0 {
			delete(n.bindings, b.id)
			created <- nil
			return
		}
		created <- b
	})
	// The GUI creation closure is cancellation-aware. Never leave a created
	// object behind if cancellation wins before this worker receives it.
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

func (b *nativeBinding) ID() uint64  { return b.id }
func (b *nativeBinding) Valid() bool { return b.valid.Load() }
func (b *nativeBinding) Activate() {
	mainthread.Start(func() {
		if !b.owner.stopped && b.owner.bindings[b.id] == b {
			C.runix_hotkey_select(b.owner.pointer, C.uint64_t(b.id))
		}
	})
}
func (b *nativeBinding) Close() { mainthread.Start(b.closeOnGUI) }
func (b *nativeBinding) closeOnGUI() {
	n := b.owner
	b.valid.Store(false)
	if !n.stopped && n.bindings[b.id] == b {
		C.runix_hotkey_close(n.pointer, C.uint64_t(b.id))
		delete(n.bindings, b.id)
	}
}

func (n *nativeHotkeys) stop() {
	n.stopped = true
	for _, binding := range n.bindings {
		binding.valid.Store(false)
	}
	C.runix_hotkey_delete(n.pointer)
	n.pointer = nil
	clear(n.bindings)
	n.readyOnce.Do(func() { close(n.ready) })
	n.handle.Delete()
	runtime.KeepAlive(n.license)
}

//export runixHotkeyEvent
func runixHotkeyEvent(handle C.uintptr_t, id C.uint64_t, kind C.int, reason C.uint32_t, message *C.char) {
	n, ok := cgo.Handle(handle).Value().(*nativeHotkeys)
	if !ok {
		panic("invalid native hotkey handle")
	}
	if n.stopped {
		return
	}
	if kind == 0 {
		n.available = reason != 0
		if !n.available {
			for _, binding := range n.bindings {
				binding.valid.Store(false)
			}
		}
		n.readyOnce.Do(func() { close(n.ready) })
		n.events <- hotkeysettings.Event{Kind: "available", Available: n.available}
		return
	}
	b := n.bindings[uint64(id)]
	if b == nil {
		return
	}
	switch kind {
	case 1:
		b.valid.Store(true)
		b.reply <- nil
	case 2:
		labels := []string{"Already in use", "Not allowed by the compositor", "Unsupported key combination"}
		label := "Unknown denial reason"
		if int(reason) < len(labels) {
			label = labels[int(reason)]
		}
		b.reply <- fmt.Errorf("%s (reason %d). %s", label, uint32(reason), C.GoString(message))
	case 3:
		b.valid.Store(false)
		n.events <- hotkeysettings.Event{
			Kind: "revoked", Binding: b, Reason: uint32(reason), Message: C.GoString(message),
		}
	case 4:
		n.toggle(uint32(reason))
	}
}
