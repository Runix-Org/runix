package product

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"runix/internal/hotkeysettings"

	"github.com/stretchr/testify/suite"
)

type nativeHotkeySuite struct{ suite.Suite }

func TestNativeHotkeySuite(t *testing.T) { suite.Run(t, new(nativeHotkeySuite)) }

func (s *nativeHotkeySuite) TestEventsUseExactBindingAndIgnoreRevokedOrClosedCallbacks() {
	n := &nativeHotkeys{
		bindings: make(map[uint64]*nativeBinding),
		events:   make(chan hotkeysettings.Event, nativeEventCapacity),
	}
	first := &nativeBinding{owner: n, id: 1, assignment: hotkeysettings.Assignment{Action: "toggle"}}
	second := &nativeBinding{owner: n, id: 2, assignment: hotkeysettings.Assignment{
		Action: "command", ProviderID: "runix", ItemID: "translate",
	}}
	first.assignment.ID = first.assignment.BindingID()
	second.assignment.ID = second.assignment.BindingID()
	first.valid.Store(true)
	second.valid.Store(true)
	n.bindings[first.id] = first
	n.bindings[second.id] = second

	nativeHotkeyEvent(n, first.id, 4, 9, "", 1)
	nativeHotkeyEvent(n, second.id, 4, 10, "", 2)
	s.Empty(n.events, "candidate presses do not activate unselected registrations")
	first.selected.Store(true)
	second.selected.Store(true)
	nativeHotkeyEvent(n, first.id, 4, 11, "", 3)
	nativeHotkeyEvent(n, second.id, 4, 12, "", 4)
	a, b := <-n.events, <-n.events
	s.Equal(first.assignment.BindingID(), a.BindingID)
	s.Equal(second.assignment.BindingID(), b.BindingID)
	s.Same(first, a.Binding)
	s.Same(second, b.Binding)
	s.Equal("pressed", a.Phase)
	s.Equal(uint32(11), a.Context.Serial)
	s.Equal(uint64(3), a.Timestamp)
	nativeHotkeyEvent(n, first.id, 5, 13, "", 5)
	release := <-n.events
	s.Equal("released", release.Phase)
	s.Equal(a.BindingID, release.BindingID)

	nativeHotkeyEvent(n, first.id, 3, 0, "revoked", 0)
	s.False(first.Valid())
	s.True(second.Valid())
	s.Equal("revoked", (<-n.events).Kind)
	nativeHotkeyEvent(n, first.id, 4, 12, "", 6)
	s.Empty(n.events, "late callbacks for a revoked registration are ignored")

	second.invalidate()
	nativeHotkeyEvent(n, second.id, 1, 0, "", 0)
	s.False(second.Valid(), "a late bound event cannot resurrect a closed registration")
	nativeHotkeyEvent(n, second.id, 4, 13, "", 7)
	s.Empty(n.events, "late callbacks for a closed registration are ignored")
	delete(n.bindings, second.id)
	n.stopped = true
	nativeHotkeyEvent(n, second.id, 4, 14, "", 8)
	s.Empty(n.events, "shutdown suppresses callbacks")
}

func (s *nativeHotkeySuite) TestBusyOwnerDoesNotQueueRepeatActivationsOrLoseRelease() {
	n := &nativeHotkeys{
		bindings: make(map[uint64]*nativeBinding),
		events:   make(chan hotkeysettings.Event, nativeEventCapacity),
	}
	binding := &nativeBinding{owner: n, id: 1, assignment: hotkeysettings.Assignment{Action: "toggle"}}
	binding.valid.Store(true)
	binding.selected.Store(true)
	n.bindings[1] = binding
	for range 1000 {
		nativeHotkeyEvent(n, 1, 4, 1, "", 1)
		nativeHotkeyEvent(n, 1, 5, 2, "", 2)
	}
	s.Require().Len(n.events, 2)
	s.Equal("pressed", (<-n.events).Phase)
	// The press has reached the owner, but its release still waits in the queue.
	nativeHotkeyEvent(n, 1, 4, 3, "", 3)
	nativeHotkeyEvent(n, 1, 5, 4, "", 4)
	s.Require().Len(n.events, 1)
	s.Equal("released", (<-n.events).Phase)
}

func (s *nativeHotkeySuite) TestRevocationsSurviveAvailabilityCoalescing() {
	n := &nativeHotkeys{
		ready:    make(chan struct{}),
		bindings: make(map[uint64]*nativeBinding),
		events:   make(chan hotkeysettings.Event, nativeEventCapacity),
	}
	for id := range 32 {
		binding := &nativeBinding{owner: n, id: uint64(id + 1)}
		binding.valid.Store(true)
		n.bindings[binding.id] = binding
	}
	for id := range 32 {
		nativeHotkeyEvent(n, uint64(id+1), 3, 7, "revoked", 0)
	}
	for availability := range 100 {
		nativeHotkeyEvent(n, 0, 0, uint32(availability%2), "", 0)
	}
	s.Len(n.events, 34, "32 revocations, capability loss and latest availability fit the bounded queue")
	for range 32 {
		s.Equal("revoked", (<-n.events).Kind)
	}
	loss := <-n.events
	s.Equal("available", loss.Kind)
	s.False(loss.Available, "rediscovery must not hide an ownership-loss transition")
	latest := <-n.events
	s.Equal("available", latest.Kind)
	s.True(latest.Available)
}

func (s *nativeHotkeySuite) TestClosedRevocationGenerationsArePruned() {
	n := &nativeHotkeys{
		bindings: make(map[uint64]*nativeBinding),
		events:   make(chan hotkeysettings.Event, nativeEventCapacity),
	}
	for id := range 100 {
		binding := &nativeBinding{owner: n, id: uint64(id + 1)}
		binding.valid.Store(true)
		n.bindings[binding.id] = binding
		nativeHotkeyEvent(n, binding.id, 3, 5, "old revoke", 0)
		binding.invalidate()
		delete(n.bindings, binding.id)
	}
	live := &nativeBinding{owner: n, id: 101}
	live.valid.Store(true)
	n.bindings[live.id] = live
	nativeHotkeyEvent(n, live.id, 3, 9, "live revoke", 0)
	s.Len(n.events, 1, "closed generations do not consume the bounded event queue")
	event := <-n.events
	s.Same(live, event.Binding)
	s.Equal(uint32(9), event.Reason)
}

func (s *nativeHotkeySuite) TestMockCompositorEvents() {
	cflags, err := exec.CommandContext(s.T().Context(),
		"pkg-config", "--cflags", "--libs", "Qt6Gui", "wayland-client", "xkbcommon").Output()
	s.Require().NoError(err)
	tempDir := s.T().TempDir()
	protocolObject := filepath.Join(tempDir, "xx-hotkey-v1-protocol.o")
	protocolArgs := []string{"-fPIC", "-c", "xx-hotkey-v1-protocol.c", "-o", protocolObject}
	protocolArgs = append(protocolArgs, strings.Fields(string(cflags))...)
	output, err := exec.CommandContext(s.T().Context(), "cc", protocolArgs...).CombinedOutput()
	s.Require().NoError(err, "%s", output)
	activationObject := filepath.Join(tempDir, "activation-protocol.o")
	activationArgs := []string{"-fPIC", "-c", "native_dialog_protocol.c", "-o", activationObject}
	activationArgs = append(activationArgs, strings.Fields(string(cflags))...)
	output, err = exec.CommandContext(s.T().Context(), "cc", activationArgs...).CombinedOutput()
	s.Require().NoError(err, "%s", output)
	binary := filepath.Join(tempDir, "native-hotkey-events")
	args := []string{
		"-std=c++17", "-fPIC", "-no-pie", "testdata/native_hotkey_events.cpp", protocolObject,
		activationObject,
	}
	args = append(args, strings.Fields(string(cflags))...)
	args = append(args, "-o", binary)
	output, err = exec.CommandContext(s.T().Context(), "g++", args...).CombinedOutput()
	s.Require().NoError(err, "%s", output)
	output, err = exec.CommandContext(s.T().Context(), binary).CombinedOutput()
	s.Require().NoError(err, "%s", output)
}

func (s *nativeHotkeySuite) TestDenialEnumsProduceTypedNoninteractiveOutcomes() {
	for reason, expected := range []hotkeysettings.OperationResult{
		hotkeysettings.ResultConflict, hotkeysettings.ResultDenied,
		hotkeysettings.ResultError,
	} {
		n := &nativeHotkeys{bindings: make(map[uint64]*nativeBinding)}
		binding := &nativeBinding{owner: n, id: 1, reply: make(chan error, 1)}
		n.bindings[1] = binding
		nativeHotkeyEvent(n, 1, 2, uint32(reason), "arbitrary advisory text", 0)
		var outcome *hotkeysettings.OperationError
		s.Require().ErrorAs(<-binding.reply, &outcome)
		s.Equal(expected, outcome.Result)
		s.False(outcome.Interactive, "native denial must not imply cancelled user consent")
	}
}

func (s *nativeHotkeySuite) TestDeniedActiveReconfigurationPreservesBindingAndSelection() {
	n := &nativeHotkeys{bindings: make(map[uint64]*nativeBinding)}
	binding := &nativeBinding{owner: n, id: 1, reply: make(chan error, 1)}
	binding.valid.Store(true)
	binding.selected.Store(true)
	n.bindings[1] = binding

	nativeHotkeyEvent(n, binding.id, 2, 0, "advisory", 0)

	s.True(binding.Valid())
	s.True(binding.selected.Load())
	var outcome *hotkeysettings.OperationError
	s.Require().ErrorAs(<-binding.reply, &outcome)
	s.Equal(hotkeysettings.ResultConflict, outcome.Result)
}

func (s *nativeHotkeySuite) TestActivationContextsExpireAndClaimOneTarget() {
	n := &nativeHotkeys{activations: make(map[uint64]*nativeActivation)}
	previous := &nativeActivation{owner: n, id: 1}
	previous.valid.Store(true)
	n.activationNext = previous.id
	n.activations[previous.id] = previous
	current := n.newActivation()
	s.False(previous.valid.Load(), "a replacement invalidates the prior activation context")
	current.timer.Stop()
	current.valid.Store(false)

	s.Nil(n.PrepareActivation(hotkeysettings.ActivationContext{
		Opaque: current, Serial: 55,
	}, "runix"), "an expired native context must not reacquire a token from its serial")
	s.Equal(uint64(2), n.activationNext)
	s.Nil(n.PrepareActivation(hotkeysettings.ActivationContext{}, "runix"), "no serial or token means no activation")

	target := &nativeActivation{owner: n, id: 3}
	target.valid.Store(true)
	n.activations[target.id] = target
	currentChecks := 0
	s.True(target.claimWindow("runix-settings-window", func() bool {
		currentChecks++
		return true
	}))
	s.False(target.claimWindow("runix-policy-window", func() bool {
		currentChecks++
		return true
	}), "a prepared context may select only one destination")
	s.Equal(1, currentChecks)
}
