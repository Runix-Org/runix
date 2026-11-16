// Package calculator owns the optional, lazily loaded native calculator runtime.
// It has no Qt dependency. Missing native dependencies are availability results,
// not launcher startup errors.
package calculator

/*
#cgo LDFLAGS: -ldl
#include <stdlib.h>
#include "loader.h"
*/
import "C"

import (
	"fmt"
	"sync"
	"unsafe"

	calculatordata "runix/data/calculator"
)

// Status identifies the boundary that prevented calculator initialization.
type Status string

const (
	NotLoaded       Status = "not-loaded"
	Available       Status = "available"
	CacheFailure    Status = "cache-failure"
	LoadFailure     Status = "load-failure"
	IncompatibleABI Status = "incompatible-abi"
	Initialization  Status = "initialization-failure"
	VersionMismatch Status = "incompatible-version"
	Definitions     Status = "missing-definitions"
)

// Availability is an owned snapshot; Detail is simplified English loader guidance.
// Available reports an already loaded library, not whether its package is still installed.
// BuildVersion is the bridge's libqalculate header version, not a runtime version probe.
type Availability struct {
	Status       Status
	Detail       string
	Path         string
	BuildVersion string
}

// Runtime serializes the lifetime of the process-wide Calculator instance.
// Use Shared; a zero Runtime has no embedded payload.
type Runtime struct {
	mu      sync.Mutex
	payload []byte
	module  *C.runix_calculator_module
	state   Availability
}

var processRuntime = Runtime{payload: calculatordata.Source, state: Availability{Status: NotLoaded}}

// Shared returns the one lazy runtime. It does not access the cache or load a library.
func Shared() *Runtime { return &processRuntime }

// State returns the last probe result without loading or accessing the filesystem.
func (r *Runtime) State() Availability {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.state
}

// Probe verifies or restores the cache and initializes the native engine if needed.
// A loaded engine stays loaded across probes; failures can be retried without restarting.
func (r *Runtime) Probe() Availability {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.probeLocked()
}

func (r *Runtime) probeLocked() Availability {
	path, err := extractPayload(r.payload)
	if err != nil {
		r.state = Availability{Status: CacheFailure, Detail: err.Error(), Path: path}
		return r.state
	}
	if r.module == nil {
		module, status, detail := loadModule(path)
		if status != Available {
			r.state = Availability{Status: status, Detail: detail, Path: path}
			return r.state
		}
		r.module = module
	}
	r.state = Availability{
		Status: Available, Path: path, BuildVersion: C.GoString(C.runix_loader_version(r.module)),
	}
	return r.state
}

// Close destroys the Calculator before unloading its bridge. A later Probe may reopen it.
func (r *Runtime) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	C.runix_loader_close(r.module)
	r.module = nil
	r.state = Availability{Status: NotLoaded}
}

func loadModule(path string) (*C.runix_calculator_module, Status, string) {
	cpath := C.CString(path)
	defer C.free(unsafe.Pointer(cpath))
	var module *C.runix_calculator_module
	var message *C.char
	code := C.runix_loader_open(cpath, &module, &message)
	defer C.runix_loader_release(message)
	if code == 0 {
		return module, Available, ""
	}
	status := Initialization
	switch code {
	case 1:
		status = LoadFailure
	case 2:
		status = IncompatibleABI
	case 4:
		status = VersionMismatch
	case 5:
		status = Definitions
	}
	detail := fmt.Sprintf(
		"Calculator is not available: %s. Check the system libqalculate package and access to %s "+
			"(the cache must allow shared-library loading). Other runix features remain available.",
		C.GoString(message), path,
	)
	return nil, status, detail
}
