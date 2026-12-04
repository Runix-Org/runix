package product

/*
#cgo CXXFLAGS: -std=c++17
#cgo pkg-config: Qt6Gui wayland-client
#include "native_dialog.h"
*/
import "C"

import (
	"runtime/cgo"
	"sync"
)

type hotkeyDialogCallback func(parentWindow, activationToken string, release func())

type hotkeyDialogCall struct {
	callback hotkeyDialogCallback
	once     sync.Once
	token    C.uintptr_t
}

// beginHotkeyDialog asynchronously collects the focused Wayland window and activation
// context on Qt's GUI thread. Parent export uses the actual surface returned by the
// public QWindow::winId() API; activation tokens use xdg_activation_v1 when available.
func beginHotkeyDialog(callback func(parent, activationToken string, release func())) func() {
	call := &hotkeyDialogCall{callback: callback}
	handle := cgo.NewHandle(call)
	token := C.runix_hotkey_dialog_begin(C.uintptr_t(handle))
	call.token = token
	if token == 0 {
		handle.Delete()
		call.finish("", "", func() {})
		return func() {}
	}
	var cancelled sync.Once
	return func() {
		cancelled.Do(func() { C.runix_hotkey_dialog_cancel(token) })
	}
}

func (call *hotkeyDialogCall) finish(parent, activationToken string, releaseNative func()) {
	call.once.Do(func() {
		var releaseOnce sync.Once
		call.callback(parent, activationToken, func() {
			releaseOnce.Do(releaseNative)
		})
	})
}

//export runixHotkeyDialogReady
func runixHotkeyDialogReady(handle C.uintptr_t, parent, activationToken *C.char) {
	goHandle := cgo.Handle(handle)
	call, ok := goHandle.Value().(*hotkeyDialogCall)
	if !ok {
		return
	}
	call.finish(C.GoString(parent), C.GoString(activationToken), func() {
		C.runix_hotkey_dialog_release(call.token)
	})
	goHandle.Delete()
}
