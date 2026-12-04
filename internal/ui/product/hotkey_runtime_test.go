package product

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"runix/internal/hotkeysettings"
)

type hotkeyRuntimeSuite struct{ suite.Suite }

func TestHotkeyRuntimeSuite(t *testing.T) { suite.Run(t, new(hotkeyRuntimeSuite)) }

type runtimeBackend struct {
	events chan hotkeysettings.Event
	closed bool
}

func (b *runtimeBackend) Close() error {
	b.closed = true
	return nil
}

func (b *runtimeBackend) Capabilities() hotkeysettings.Capabilities {
	return hotkeysettings.Capabilities{Ownership: hotkeysettings.ApplicationManaged}
}
func (b *runtimeBackend) Events() <-chan hotkeysettings.Event { return b.events }

func (s *hotkeyRuntimeSuite) TestSelectionOrderAndRefusalBoundary() {
	backend := &runtimeBackend{events: make(chan hotkeysettings.Event)}
	unsupported := &hotkeysettings.OperationError{Result: hotkeysettings.ResultUnsupported}
	for _, test := range []struct {
		name          string
		xxErr         error
		portalErr     error
		want          string
		wantPortalTry int
	}{
		{name: "XX only", want: "xx"},
		{name: "Portal only", xxErr: unsupported, want: "portal", wantPortalTry: 1},
		{name: "both", want: "xx"},
		{name: "None", xxErr: unsupported, portalErr: errors.New("portal absent"), want: "none", wantPortalTry: 1},
		{name: "refused XX", xxErr: &hotkeysettings.OperationError{Result: hotkeysettings.ResultDenied}, want: "none"},
	} {
		s.Run(test.name, func() {
			portalCalls := 0
			selection := selectHotkeyBackendWith(context.Background(), hotkeyDiscovery{
				xx: func(context.Context) (hotkeysettings.Backend, error) {
					if test.xxErr != nil {
						return nil, test.xxErr
					}
					return backend, nil
				},
				portal: func(context.Context) (hotkeysettings.Backend, uint32, error) {
					portalCalls++
					if test.portalErr != nil {
						return nil, 0, test.portalErr
					}
					return backend, 2, nil
				},
			})
			s.Equal(test.want, selection.name)
			s.Equal(test.wantPortalTry, portalCalls)
			if test.want == "portal" {
				s.Equal(uint32(2), selection.portalVersion)
			}
		})
	}
}

func (s *hotkeyRuntimeSuite) TestRefusedPortalRecoveryNeverFallsBackToXX() {
	portalCalls, xxCalls := 0, 0
	result := recoverHotkeyBackendWith(context.Background(), hotkeyDiscovery{
		xx: func(context.Context) (hotkeysettings.Backend, error) {
			xxCalls++
			return nil, errors.New("must not rediscover XX")
		},
		portal: func(context.Context) (hotkeysettings.Backend, uint32, error) {
			portalCalls++
			return nil, 0, &hotkeysettings.OperationError{
				Result: hotkeysettings.ResultDenied, Message: "Access refused.",
			}
		},
	}, hotkeySelection{name: "portal", backend: &runtimeBackend{}}, [3]time.Duration{})
	s.Equal("recovery_refused", result.code)
	s.Equal("portal", result.selection.name)
	s.Nil(result.selection.backend)
	s.True(result.selection.retryBlocked)
	s.Equal(1, portalCalls)
	s.Zero(xxCalls)
}

func (s *hotkeyRuntimeSuite) TestPortalOwnerLossUsesBoundedRetriesBeforeFallback() {
	portalCalls, xxCalls := 0, 0
	unsupported := &hotkeysettings.OperationError{Result: hotkeysettings.ResultUnsupported}
	result := recoverHotkeyBackendWith(context.Background(), hotkeyDiscovery{
		xx: func(context.Context) (hotkeysettings.Backend, error) {
			xxCalls++
			return nil, unsupported
		},
		portal: func(context.Context) (hotkeysettings.Backend, uint32, error) {
			portalCalls++
			return nil, 0, &hotkeysettings.OperationError{Result: hotkeysettings.ResultUnavailable}
		},
	}, hotkeySelection{name: "portal"}, [3]time.Duration{})
	s.Equal("recovery_exhausted", result.code)
	s.Equal(3, portalCalls)
	s.Equal(1, xxCalls)
}

func (s *hotkeyRuntimeSuite) TestDeadDisplayRequiresRestartWithoutFallback() {
	xxCalls, portalCalls := 0, 0
	result := recoverHotkeyBackendWith(context.Background(), hotkeyDiscovery{
		xx: func(context.Context) (hotkeysettings.Backend, error) {
			xxCalls++
			return nil, &hotkeysettings.OperationError{
				Result: hotkeysettings.ResultUnavailable, Code: "restart_required",
				Message: "The Wayland connection stopped. Restart runix.",
			}
		},
		portal: func(context.Context) (hotkeysettings.Backend, uint32, error) {
			portalCalls++
			return &runtimeBackend{}, 2, nil
		},
	}, hotkeySelection{name: "xx"}, [3]time.Duration{})
	s.Equal("restart_required", result.code)
	s.Equal("xx", result.selection.name)
	s.Nil(result.selection.backend)
	s.True(result.selection.retryBlocked)
	s.Equal(1, xxCalls)
	s.Zero(portalCalls)
}

func (s *hotkeyRuntimeSuite) TestOnlyCapabilityLossTriggersRecovery() {
	s.True(shouldRecoverBackendLoss(hotkeysettings.Event{
		Kind: "available", Code: "portal_lost", Available: false,
	}))
	s.True(shouldRecoverBackendLoss(hotkeysettings.Event{
		Kind: "available", Code: "xx_seat_lost", Available: false,
	}))
	s.False(shouldRecoverBackendLoss(hotkeysettings.Event{
		Kind: "revoked", Code: "portal_session_closed", Available: false,
	}))
	s.False(shouldRecoverBackendLoss(hotkeysettings.Event{
		Kind: "available", Code: "restart_required", Available: false,
	}))
}

func (s *hotkeyRuntimeSuite) TestAcceptedRecoverySurvivesDiscoveryCancellation() {
	backend := &runtimeBackend{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	results := make(chan hotkeyRecovery)
	done := make(chan struct{})
	go func() {
		defer close(done)
		sendRecoveryResult(ctx, results, hotkeyRecovery{selection: hotkeySelection{backend: backend}})
	}()
	result := <-results
	close(result.accepted)
	cancel()
	<-done
	s.False(backend.closed, "the worker owns an accepted backend after discovery cancellation")
}
