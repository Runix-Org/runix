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
	"errors"
	"fmt"
	"strings"
	"sync"
	"unsafe"

	calculatordata "runix/data/calculator"
)

// Status identifies the boundary that prevented calculator initialization.
type Status string

const (
	NotLoaded         Status = "not-loaded"
	Available         Status = "available"
	MissingDependency Status = "missing-dependency"
	CacheFailure      Status = "cache-failure"
	LoadFailure       Status = "load-failure"
	IncompatibleABI   Status = "incompatible-abi"
	Initialization    Status = "initialization-failure"
	VersionMismatch   Status = "incompatible-version"
	Definitions       Status = "missing-definitions"
)

// Availability is an owned snapshot. BuildVersion is the bridge's header version,
// not a runtime version probe. An available loaded engine does not prove its package
// is still installed after a package is removed.
type Availability struct {
	Status       Status
	Detail       string
	Path         string
	BuildVersion string
}

// DescribeAvailability returns concise Settings text without filesystem, package-manager,
// or network access.
func DescribeAvailability(state Availability) (string, string) {
	status := "Calculator status unknown"
	guidance := "Check again to inspect the optional calculator library. Other runix features remain available."
	switch state.Status {
	case NotLoaded:
		status = "Calculator not checked"
	case Available:
		status = "Calculator available"
		guidance = "The calculator engine is loaded. A loaded engine can remain available " +
			"after its system package is removed."
	case MissingDependency:
		status = "libqalculate is missing"
		guidance = "Install the system libqalculate runtime and data packages, then check again. " +
			"Arch Linux: libqalculate. Debian 13: libqalculate23 and libqalculate-data. " +
			"Ubuntu 26.04: libqalculate23 and libqalculate-data. Ubuntu 24.04 uses " +
			"libqalculate22t64 and libqalculate-data; its SONAME does not match this build. " +
			"Other Ubuntu releases may use a different SONAME package; check the package " +
			"for your release. No separate runix bridge package is needed. Other runix " +
			"features remain available."
	case CacheFailure:
		status = "Calculator library cache problem"
		guidance = "Runix could not write or verify its managed calculator library. " +
			"Check that the path is writable and readable, has free space, and is not " +
			"blocked by permissions. Then check again."
	case LoadFailure:
		status = "Calculator library could not be loaded"
		guidance = "Check read access to the managed library and allow executable shared-library mappings " +
			"on its filesystem (a noexec mount can block this). The file does not need execute permission. " +
			"Check system libqalculate dependencies, then check again."
	case IncompatibleABI:
		status = "Calculator bridge is incompatible"
		guidance = "The bundled bridge ABI or required symbols are incompatible. " +
			"Install a matching runix build."
	case VersionMismatch:
		status = "libqalculate version is incompatible"
		guidance = "The installed libqalculate version is not supported by this runix build. " +
			"Install a compatible system libqalculate package."
	case Definitions:
		status = "Calculator definitions are missing"
		guidance = "The calculator engine could not load its definitions. " +
			"Install the matching libqalculate data package and check again."
	case Initialization:
		status = "Calculator initialization failed"
		guidance = "The system library was found, but the calculator engine could not " +
			"initialize. Check the system libqalculate packages and their data files."
	}
	if (state.Status == CacheFailure || state.Status == LoadFailure) && state.Path != "" &&
		!strings.Contains(state.Detail, state.Path) {
		guidance += " Path: " + state.Path + "."
	}
	if state.Detail != "" && state.Status != Available && state.Status != NotLoaded {
		guidance += " Details: " + state.Detail
	}
	return status, guidance
}

type PrintOptions struct {
	DecimalPoint         string
	ArgumentSeparator    string
	ZeroDigit            string
	TimeLocale           string
	MonetaryDecimalPoint string
	MonetaryZeroDigit    string
}

// Runtime serializes the lifetime of the process-wide Calculator instance.
// Use Shared; a zero Runtime has no embedded payload.
type Runtime struct {
	mu            sync.Mutex
	payload       []byte
	module        *C.runix_calculator_module
	state         Availability
	formatting    PrintOptions
	formattingSet bool
	probed        bool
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

// SetFormatting configures native printing before the runtime is first probed.
// Reapplying identical options is safe at any time; changing them requires restart.
func (r *Runtime) SetFormatting(options PrintOptions) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.formattingSet && r.formatting == options {
		return nil
	}
	if r.probed || r.module != nil {
		return errors.New("calculator formatting is immutable after the first probe")
	}
	r.formatting = options
	r.formattingSet = true
	return nil
}

func (r *Runtime) probeLocked() Availability {
	r.probed = true
	path, err := extractPayload(r.payload)
	if err != nil {
		r.state = Availability{Status: CacheFailure, Detail: err.Error(), Path: path}
		return r.state
	}
	if r.module == nil {
		module, status, detail := loadModule(path, r.formatting)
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

func loadModule(path string, options PrintOptions) (*C.runix_calculator_module, Status, string) {
	cpath := C.CString(path)
	defer C.free(unsafe.Pointer(cpath))
	decimal := C.CString(options.DecimalPoint)
	separator := C.CString(options.ArgumentSeparator)
	zero := C.CString(options.ZeroDigit)
	timeLocale := C.CString(options.TimeLocale)
	monetaryDecimal := C.CString(options.MonetaryDecimalPoint)
	monetaryZero := C.CString(options.MonetaryZeroDigit)
	defer C.free(unsafe.Pointer(decimal))
	defer C.free(unsafe.Pointer(separator))
	defer C.free(unsafe.Pointer(zero))
	defer C.free(unsafe.Pointer(timeLocale))
	defer C.free(unsafe.Pointer(monetaryDecimal))
	defer C.free(unsafe.Pointer(monetaryZero))
	nativeOptions := C.runix_calculator_print_options{
		decimal_point: decimal, argument_separator: separator,
		zero_digit: zero, time_locale: timeLocale,
		monetary_decimal_point: monetaryDecimal, monetary_zero_digit: monetaryZero,
	}
	var module *C.runix_calculator_module
	var message *C.char
	code := C.runix_loader_open(cpath, &nativeOptions, &module, &message)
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
	messageText := C.GoString(message)
	if code == 1 {
		status = libraryLoadStatus(messageText)
	}
	detail := fmt.Sprintf(
		"Calculator is not available: %s. Check the system libqalculate package and access to %s "+
			"(the cache must allow shared-library loading). Other runix features remain available.",
		messageText, path,
	)
	return nil, status, detail
}

func libraryLoadStatus(detail string) Status {
	if strings.Contains(detail, "libqalculate.so") && strings.Contains(detail, "cannot open shared object file") {
		return MissingDependency
	}
	if strings.Contains(detail, "undefined symbol") ||
		(strings.Contains(detail, "version") && strings.Contains(detail, "not found")) {
		return VersionMismatch
	}
	return LoadFailure
}
