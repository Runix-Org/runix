package product

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"runix/internal/hotkeysettings"
	"runix/internal/waylandhotkey"

	"github.com/stretchr/testify/suite"
)

type nativeHotkeySuite struct{ suite.Suite }

func TestNativeHotkeySuite(t *testing.T) { suite.Run(t, new(nativeHotkeySuite)) }

func (s *nativeHotkeySuite) TestDispatchUsesExactBindingAndIgnoresRevokedOrClosedCallbacks() {
	var dispatched []hotkeysettings.Assignment
	var serials []uint32
	var guards []func() bool
	n := &nativeHotkeys{
		bindings: make(map[uint64]*nativeBinding),
		events:   make(chan hotkeysettings.Event, 64),
		dispatch: func(a hotkeysettings.Assignment, serial uint32, guard func() bool) {
			dispatched = append(dispatched, a)
			serials = append(serials, serial)
			guards = append(guards, guard)
		},
	}
	first := &nativeBinding{owner: n, id: 1, assignment: hotkeysettings.Assignment{
		Action: "toggle", Combination: waylandhotkey.Combination{Keysym: 'x'},
	}}
	second := &nativeBinding{owner: n, id: 2, assignment: hotkeysettings.Assignment{
		Action: "command", ProviderID: "runix", ItemID: "translate",
		Combination: waylandhotkey.Combination{Keysym: 'y'},
	}}
	first.valid.Store(true)
	second.valid.Store(true)
	n.bindings[first.id] = first
	n.bindings[second.id] = second

	nativeHotkeyEvent(n, first.id, 4, 9, "")
	nativeHotkeyEvent(n, second.id, 4, 10, "")
	s.Empty(dispatched, "candidate presses do not activate unselected registrations")
	first.selected.Store(true)
	second.selected.Store(true)
	nativeHotkeyEvent(n, first.id, 4, 11, "")
	nativeHotkeyEvent(n, second.id, 4, 12, "")
	s.Equal([]hotkeysettings.Assignment{first.assignment, second.assignment}, dispatched)
	s.Equal([]uint32{11, 12}, serials)
	s.True(guards[0]())
	s.True(guards[1]())

	nativeHotkeyEvent(n, first.id, 3, 0, "revoked")
	s.False(guards[0](), "revocation invalidates only the revoked registration")
	s.True(guards[1]())
	count := len(dispatched)
	nativeHotkeyEvent(n, first.id, 4, 12, "")
	s.Len(dispatched, count, "late callbacks for a revoked registration are ignored")

	second.invalidate() // Close invalidates synchronously before its GUI closure runs.
	nativeHotkeyEvent(n, second.id, 1, 0, "")
	s.False(second.Valid(), "a late bound event cannot resurrect a closed registration")
	nativeHotkeyEvent(n, second.id, 4, 13, "")
	s.Len(dispatched, count, "late callbacks for a closed registration are ignored")
	delete(n.bindings, second.id)

	n.stopped = true
	nativeHotkeyEvent(n, second.id, 4, 14, "")
	s.Len(dispatched, count, "shutdown suppresses callbacks")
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
		nativeHotkeyEvent(n, uint64(id+1), 3, 7, "revoked")
	}
	for availability := range 100 {
		nativeHotkeyEvent(n, 0, 0, uint32(availability%2), "")
	}
	s.Len(n.events, 33, "32 revocations and one latest availability fit the bounded queue")
	for range 32 {
		s.Equal("revoked", (<-n.events).Kind)
	}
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
		nativeHotkeyEvent(n, binding.id, 3, 5, "old revoke")
		binding.invalidate()
		delete(n.bindings, binding.id)
	}
	live := &nativeBinding{owner: n, id: 101}
	live.valid.Store(true)
	n.bindings[live.id] = live
	nativeHotkeyEvent(n, live.id, 3, 9, "live revoke")
	s.Len(n.events, 1, "closed generations do not consume the bounded event queue")
	event := <-n.events
	s.Same(live, event.Binding)
	s.Equal(uint32(9), event.Reason)
}

func (s *nativeHotkeySuite) TestMockCompositorEvents() {
	cflags, err := exec.CommandContext(s.T().Context(),
		"pkg-config", "--cflags", "--libs", "Qt6Gui", "wayland-client", "xkbcommon").Output()
	s.Require().NoError(err)
	binary := filepath.Join(s.T().TempDir(), "native-hotkey-events")
	args := []string{"-std=c++17", "-fPIC", "-no-pie", "testdata/native_hotkey_events.cpp"}
	args = append(args, strings.Fields(string(cflags))...)
	args = append(args, "-o", binary)
	output, err := exec.CommandContext(s.T().Context(), "g++", args...).CombinedOutput()
	s.Require().NoError(err, "%s", output)
	output, err = exec.CommandContext(s.T().Context(), binary).CombinedOutput()
	s.Require().NoError(err, "%s", output)
}
