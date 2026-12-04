package product

import (
	"context"
	"errors"
	"time"

	"runix/internal/hotkeysettings"
	"runix/internal/portalhotkey"
)

var recoveryDelays = [...]time.Duration{250 * time.Millisecond, time.Second, 2 * time.Second}

type hotkeyRecovery struct {
	selection hotkeySelection
	code      string
	accepted  chan struct{}
}

type hotkeySelection struct {
	backend       hotkeysettings.Backend
	name          string
	status        string
	xxAvailable   bool
	portalVersion uint32
	code          string
	message       string
	retryBlocked  bool
}

type hotkeyDiscovery struct {
	xx     func(context.Context) (hotkeysettings.Backend, error)
	portal func(context.Context) (hotkeysettings.Backend, uint32, error)
}

func nativeDiscovery(native *nativeHotkeys) hotkeyDiscovery {
	return hotkeyDiscovery{
		xx: native.Discover,
		portal: func(ctx context.Context) (hotkeysettings.Backend, uint32, error) {
			backend, err := portalhotkey.New(ctx)
			if err != nil {
				return nil, 0, err
			}
			return backend, backend.Version(), nil
		},
	}
}

// selectHotkeyBackend elects one working backend. Only confirmed XX absence permits Portal.
func selectHotkeyBackend(ctx context.Context, native *nativeHotkeys) hotkeySelection {
	return selectHotkeyBackendWith(ctx, nativeDiscovery(native))
}

func selectHotkeyBackendWith(ctx context.Context, discovery hotkeyDiscovery) hotkeySelection {
	backend, err := discovery.xx(ctx)
	if err == nil {
		return hotkeySelection{backend: backend, name: "xx", status: "connected", xxAvailable: true}
	}
	var operation *hotkeysettings.OperationError
	if !errors.As(err, &operation) || operation.Result != hotkeysettings.ResultUnsupported {
		code := "xx_discovery_error"
		if operation != nil {
			code = operation.Code
			if code == "" {
				code = string(operation.Result)
			}
			if operation.Result == hotkeysettings.ResultUnavailable {
				code = "restart_required"
			}
		}
		return hotkeySelection{
			name: "none", status: "unavailable", code: code, message: err.Error(),
			retryBlocked: requiresExplicitRecovery(err) || code == "restart_required",
		}
	}
	portal, version, portalErr := discovery.portal(ctx)
	if portalErr != nil {
		return hotkeySelection{
			name: "none", status: "unavailable",
			code: discoveryErrorCode("portal", portalErr), message: portalErr.Error(),
			retryBlocked: requiresExplicitRecovery(portalErr),
		}
	}
	return hotkeySelection{
		backend: portal, name: "portal", status: "connected", portalVersion: version,
		code: "xx_absent", message: operation.Message,
	}
}

func discoveryErrorCode(prefix string, err error) string {
	var operation *hotkeysettings.OperationError
	if errors.As(err, &operation) {
		if operation.Code != "" {
			return operation.Code
		}
		return prefix + "_" + string(operation.Result)
	}
	return prefix + "_error"
}

func recoverHotkeyBackend(ctx context.Context, native *nativeHotkeys, current hotkeySelection) hotkeyRecovery {
	return recoverHotkeyBackendWith(ctx, nativeDiscovery(native), current, recoveryDelays)
}

func recoverHotkeyBackendWith(ctx context.Context, discovery hotkeyDiscovery, current hotkeySelection,
	delays [3]time.Duration,
) hotkeyRecovery {
	var lastErr error
	for attempt, delay := range delays {
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return hotkeyRecovery{}
		case <-timer.C:
		}
		switch current.name {
		case "xx", "none":
			backend, err := discovery.xx(ctx)
			if err == nil {
				return hotkeyRecovery{selection: hotkeySelection{
					backend: backend, name: "xx", status: "connected", xxAvailable: true,
				}, code: "xx_recovered"}
			}
			lastErr = err
			if requiresExplicitRecovery(err) {
				return stoppedRecovery(err, current)
			}
			var operation *hotkeysettings.OperationError
			if errors.As(err, &operation) && operation.Result == hotkeysettings.ResultUnsupported {
				portal, version, portalErr := discovery.portal(ctx)
				if portalErr == nil {
					return hotkeyRecovery{selection: hotkeySelection{
						backend: portal, name: "portal", status: "connected", portalVersion: version,
					}, code: "portal_selected"}
				}
				lastErr = portalErr
				if requiresExplicitRecovery(portalErr) {
					return stoppedRecovery(portalErr, current)
				}
			}
		case "portal":
			portal, version, err := discovery.portal(ctx)
			if err == nil {
				return hotkeyRecovery{selection: hotkeySelection{
					backend: portal, name: "portal", status: "connected", portalVersion: version,
				}, code: "portal_recovered"}
			}
			lastErr = err
			if requiresExplicitRecovery(err) {
				return stoppedRecovery(err, current)
			}
			if attempt == len(delays)-1 {
				var portalError *hotkeysettings.OperationError
				if errors.As(err, &portalError) &&
					(portalError.Result == hotkeysettings.ResultUnavailable ||
						portalError.Result == hotkeysettings.ResultUnsupported) {
					backend, nativeErr := discovery.xx(ctx)
					if nativeErr == nil {
						return hotkeyRecovery{selection: hotkeySelection{
							backend: backend, name: "xx", status: "connected", xxAvailable: true,
						}, code: "xx_fallback"}
					}
					if requiresExplicitRecovery(nativeErr) {
						return stoppedRecovery(nativeErr, current)
					}
					lastErr = nativeErr
				}
			}
		}
	}
	message := "Shortcut recovery stopped after three attempts."
	if lastErr != nil {
		message += " " + lastErr.Error()
	}
	return hotkeyRecovery{
		selection: hotkeySelection{
			name: "none", status: "unavailable", code: "recovery_exhausted", message: message,
		},
		code: "recovery_exhausted",
	}
}

func requiresExplicitRecovery(err error) bool {
	var operation *hotkeysettings.OperationError
	return errors.As(err, &operation) &&
		(operation.Result == hotkeysettings.ResultDenied || operation.Result == hotkeysettings.ResultCancelled ||
			operation.Result == hotkeysettings.ResultRevoked || operation.Code == "restart_required")
}

func stoppedRecovery(err error, current hotkeySelection) hotkeyRecovery {
	current.backend = nil
	current.retryBlocked = true
	current.status = "unavailable"
	current.code = "recovery_refused"
	var operation *hotkeysettings.OperationError
	if errors.As(err, &operation) && operation.Code == "restart_required" {
		current.code = "restart_required"
		current.xxAvailable = false
	}
	current.message = err.Error()
	return hotkeyRecovery{selection: current, code: current.code}
}

func closeHotkeyBackend(backend hotkeysettings.Backend) {
	if closer, ok := backend.(interface{ Close() error }); ok {
		_ = closer.Close()
	}
}

func sendRecoveryResult(ctx context.Context, results chan<- hotkeyRecovery, result hotkeyRecovery) {
	if result.selection.backend == nil {
		select {
		case results <- result:
		case <-ctx.Done():
		}
		return
	}
	result.accepted = make(chan struct{})
	select {
	case results <- result:
		select {
		case <-result.accepted:
		case <-ctx.Done():
			select {
			case <-result.accepted:
			default:
				closeHotkeyBackend(result.selection.backend)
			}
		}
	case <-ctx.Done():
		closeHotkeyBackend(result.selection.backend)
	}
}

func shouldRecoverBackendLoss(event hotkeysettings.Event) bool {
	if event.Kind != "available" || event.Available {
		return false
	}
	switch event.Code {
	case "xx_absent", "xx_seat_lost", "portal_lost":
		return true
	default:
		return false
	}
}
