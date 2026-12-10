package hotkeysettings

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"

	"github.com/stretchr/testify/suite"
	"runix/internal/datadb"
	"runix/internal/preferences"
	"runix/internal/waylandhotkey"
)

type controllerSuite struct{ suite.Suite }

func TestControllerSuite(t *testing.T) { suite.Run(t, new(controllerSuite)) }

type testBinding struct {
	id                uint64
	valid             bool
	closed            int
	activated         int
	reconfigures      []Assignment
	reconfigureErr    error
	reconfigureErrors []error
	afterReconfigure  func()
}

func (b *testBinding) ID() uint64  { return b.id }
func (b *testBinding) Valid() bool { return b.valid }
func (b *testBinding) Activate()   { b.activated++ }
func (b *testBinding) Close()      { b.closed++; b.valid = false }

func (b *testBinding) Reconfigure(ctx context.Context, assignment Assignment) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	b.reconfigures = append(b.reconfigures, assignment)
	if b.afterReconfigure != nil {
		b.afterReconfigure()
	}
	if len(b.reconfigureErrors) > 0 {
		err := b.reconfigureErrors[0]
		b.reconfigureErrors = b.reconfigureErrors[1:]
		return err
	}
	return b.reconfigureErr
}

type requestResult struct {
	binding Binding
	err     error
}

type testBackend struct {
	mu                 sync.Mutex
	results            []requestResult
	requests           []waylandhotkey.Combination
	requestAssignments []Assignment
	afterRequest       func()
	events             chan Event
	atomicRebind       bool
}

func (b *testBackend) Request(ctx context.Context, assignment Assignment) (Binding, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if assignment.Preferred != nil {
		b.requests = append(b.requests, assignment.Preferred.Keyboard)
	}
	b.requestAssignments = append(b.requestAssignments, assignment)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(b.results) == 0 {
		return nil, errors.New("unexpected native request")
	}
	if b.afterRequest != nil {
		b.afterRequest()
	}
	r := b.results[0]
	b.results = b.results[1:]
	return r.binding, r.err
}

func (b *testBackend) Capabilities() Capabilities {
	return Capabilities{
		Ownership: ApplicationManaged, Keyboard: true, PressRelease: true,
		StructuredConflict: true, RecorderSuspends: true, AtomicRebind: b.atomicRebind,
	}
}

func (b *testBackend) Events() <-chan Event { return b.events }

func testValues(t *testing.T) preferences.Values {
	t.Helper()
	root := t.TempDir()
	data, err := datadb.Open(context.Background(), datadb.Environment{DataHome: root, Home: root})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = data.Close(context.Background()) })
	return preferences.NewDatabase(data)
}

func newTestController(t *testing.T) (*Controller, *testBackend) {
	t.Helper()
	root := t.TempDir()
	data, err := datadb.Open(context.Background(), datadb.Environment{DataHome: root, Home: root})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = data.Close(context.Background()) })
	values := preferences.NewDatabase(data)
	backend := &testBackend{events: make(chan Event, 8)}
	c := NewController(backend, values)
	t.Cleanup(c.Close)
	c.refresh()
	return c, backend
}

type updateFault struct {
	preferences.Values
	err       error
	after     bool
	readErr   error
	beforeUse func(map[string]json.RawMessage)
	afterUse  func()
}

func (f updateFault) Read() (map[string]json.RawMessage, error) {
	if f.readErr != nil {
		return nil, f.readErr
	}
	return f.Values.Read()
}

func (f updateFault) Update(change func(map[string]json.RawMessage) error) error {
	if f.beforeUse != nil {
		values, err := f.Values.Read()
		if err != nil {
			return err
		}
		f.beforeUse(values)
	}
	if !f.after {
		return f.err
	}
	if err := f.Values.Update(change); err != nil {
		return err
	}
	if f.afterUse != nil {
		f.afterUse()
	}
	return f.err
}

func rawAssignments(t *testing.T, values preferences.Values) json.RawMessage {
	t.Helper()
	all, err := values.Read()
	if err != nil {
		t.Fatal(err)
	}
	return append(json.RawMessage(nil), all[AssignmentsKey]...)
}

func seedAssignments(t *testing.T, c *Controller, assignments []Assignment) {
	t.Helper()
	_, token, err := c.store.readAll()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.store.saveAll(assignments, token); err != nil {
		t.Fatal(err)
	}
}

func combo(key uint32) waylandhotkey.Combination {
	return waylandhotkey.Combination{Keysym: key, Modifiers: waylandhotkey.Super}
}

func assigned(action, provider, item string, key uint32) Assignment {
	trigger := waylandhotkey.Trigger{Kind: waylandhotkey.TriggerKeyboard, Keyboard: combo(key)}
	assignment := Assignment{
		Action: action, ProviderID: provider, ItemID: item,
		Preferred: &trigger, Enabled: true, Activation: "press",
	}
	assignment.ID = assignment.BindingID()
	return assignment
}

func completePending(c *Controller, snapshot UISnapshot) UISnapshot {
	for len(c.pending) > 0 {
		snapshot = c.Complete(<-c.Completions())
	}
	for {
		select {
		case <-c.tail:
			return snapshot
		case completion := <-c.Completions():
			snapshot = c.Complete(completion)
		}
	}
}

func runComplete(c *Controller, ctx context.Context, command UICommand) UISnapshot {
	return completePending(c, c.Run(ctx, command))
}

func saveCandidate(c *Controller, ctx context.Context, k uint32) UISnapshot {
	c.Run(ctx, UICommand{Action: "candidate", Combination: combo(k)})
	return completePending(c, c.Run(ctx, UICommand{Action: "apply"}))
}

func (s *controllerSuite) TestStaleRevisionAndGenerationCannotSwitchSelectedTarget() {
	c, _ := newTestController(s.T())
	initial := c.Run(context.Background(), UICommand{Action: "refresh"})
	s.Require().NotZero(initial.Revision)
	s.Require().NotZero(initial.BackendGeneration)
	target := assigned("command", "runix", "settings", 's')
	for _, command := range []UICommand{
		{Action: "select", Target: target, ExpectedRevision: initial.Revision + 1},
		{Action: "select", Target: target, ExpectedGeneration: initial.BackendGeneration + 1},
	} {
		actual := c.Run(context.Background(), command)
		s.Equal("toggle", actual.SelectedTarget.Action)
		s.False(actual.Completed)
	}
	switched := c.Run(context.Background(), UICommand{
		Action: "select", Target: target, ExpectedTargetRevision: initial.TargetRevision,
	})
	s.Equal(target.ItemID, switched.SelectedTarget.ItemID)
	stale := c.Run(context.Background(), UICommand{
		Action: "select", ExpectedTargetRevision: initial.TargetRevision,
	})
	s.Equal(target.ItemID, stale.SelectedTarget.ItemID)
}

func (s *controllerSuite) TestReplacementRetainsOldBindingOnPersistenceFailure() {
	c, b := newTestController(s.T())
	old, replacement := &testBinding{id: 1, valid: true}, &testBinding{id: 2, valid: true}
	b.results = append(b.results, requestResult{binding: old})
	first := saveCandidate(c, context.Background(), 'p')
	s.Require().True(first.Completed)
	s.Require().NotNil(first.Saved)
	s.Equal(1, old.activated)
	c.store.values = updateFault{Values: c.store.values, err: errors.New("disk full")}
	b.results = append(b.results, requestResult{binding: replacement})
	failed := saveCandidate(c, context.Background(), 'q')
	s.Require().NotNil(failed.Saved)
	s.Equal(uint32('p'), failed.Saved.Preferred.Keyboard.Keysym)
	s.Same(old, c.state(Assignment{Action: "toggle"}).binding)
	s.Zero(old.closed)
	s.Equal(1, replacement.closed)
	s.Zero(replacement.activated)
}

func (s *controllerSuite) TestPreviewIsHeldWithoutSaveUntilConfirm() {
	c, backend := newTestController(s.T())
	c.available = true
	binding := &testBinding{id: 7, valid: true}
	backend.results = append(backend.results, requestResult{binding: binding})
	preview := runComplete(c, context.Background(), UICommand{
		Action: "preview", Combination: combo('p'), PreviewToken: 1,
	})
	s.Equal("ready", preview.CandidateStatus)
	s.True(preview.CanSave)
	s.Zero(binding.activated)
	s.Empty(c.assignments)
	snapshot := runComplete(c, context.Background(), UICommand{
		Action: "confirm-preview", PreviewToken: preview.PreviewToken,
	})
	s.True(snapshot.Completed)
	s.Same(binding, c.state(Assignment{Action: "toggle"}).binding)
	s.Equal(1, binding.activated)
	s.Empty(backend.requestAssignments[1:])
}

func (s *controllerSuite) TestBoundReplacementActivatesOnlyAfterCommit() {
	c, b := newTestController(s.T())
	old, replacement := &testBinding{id: 1, valid: true}, &testBinding{id: 2, valid: true}
	b.results = append(b.results, requestResult{binding: old}, requestResult{binding: replacement})
	s.Require().True(saveCandidate(c, context.Background(), 'p').Completed)
	actual := saveCandidate(c, context.Background(), 'q')
	s.True(actual.Completed)
	s.Require().NotNil(actual.Saved)
	s.Equal(uint32('q'), actual.Saved.Preferred.Keyboard.Keysym)
	s.Equal(1, old.closed)
	s.Equal(1, replacement.activated)
	s.Same(replacement, c.state(Assignment{Action: "toggle"}).binding)
}

func (s *controllerSuite) TestAtomicRebindUsesSameBindingAndDeniedKeepsOldState() {
	c, backend := newTestController(s.T())
	binding := &testBinding{id: 1, valid: true}
	backend.atomicRebind = true
	backend.results = append(backend.results, requestResult{binding: binding})
	s.Require().True(saveCandidate(c, context.Background(), 'p').Completed)
	runtime := c.state(Assignment{Action: "toggle"})
	oldLease := runtime.lease
	binding.reconfigureErr = errors.New("shortcut denied")
	denied := saveCandidate(c, context.Background(), 'q')
	s.False(denied.Completed)
	s.Same(binding, c.state(Assignment{Action: "toggle"}).binding)
	s.Equal(uint32('p'), denied.Saved.Preferred.Keyboard.Keysym)
	s.Equal(1, len(binding.reconfigures))
	s.Zero(binding.closed)
	s.False(oldLease.valid.Load())
	s.NotSame(oldLease, runtime.lease)
	s.True(runtime.lease.valid.Load())
	s.Equal(uint32('p'), runtime.effective.Keyboard.Keysym)
	binding.reconfigureErr = nil
	accepted := saveCandidate(c, context.Background(), 'q')
	s.True(accepted.Completed)
	s.Same(binding, c.state(Assignment{Action: "toggle"}).binding)
	s.Equal(uint32('q'), accepted.Saved.Preferred.Keyboard.Keysym)
	s.Equal(2, len(binding.reconfigures))
	s.Equal(3, binding.activated)
}

func (s *controllerSuite) TestAtomicRebindCancellationCompensatesAcknowledgedChange() {
	c, backend := newTestController(s.T())
	binding := &testBinding{id: 1, valid: true}
	backend.atomicRebind = true
	backend.results = append(backend.results, requestResult{binding: binding})
	s.Require().True(saveCandidate(c, context.Background(), 'p').Completed)
	ctx, cancel := context.WithCancel(context.Background())
	binding.afterReconfigure = cancel
	result := saveCandidate(c, ctx, 'q')
	s.False(result.Completed)
	s.Equal(uint32('p'), result.Saved.Preferred.Keyboard.Keysym)
	s.Same(binding, c.state(Assignment{Action: "toggle"}).binding)
	s.Equal(uint32('q'), binding.reconfigures[0].Preferred.Keyboard.Keysym)
	s.Contains(result.Error, "previous trigger was restored")
	s.Equal(ResultActive, result.Targets[0].State)
	s.Equal(uint32('p'), binding.reconfigures[1].Preferred.Keyboard.Keysym)
	s.Zero(binding.closed)
}

func (s *controllerSuite) TestAtomicRebindCommittedDurabilityFailureKeepsNewTrigger() {
	c, backend := newTestController(s.T())
	binding := &testBinding{id: 1, valid: true}
	backend.atomicRebind = true
	backend.results = append(backend.results, requestResult{binding: binding})
	s.Require().True(saveCandidate(c, context.Background(), 'p').Completed)
	c.store.values = updateFault{Values: c.store.values, err: errors.New("directory sync failed"), after: true}
	result := saveCandidate(c, context.Background(), 'q')
	s.False(result.Completed)
	s.Equal(uint32('q'), result.Saved.Preferred.Keyboard.Keysym)
	s.Equal(uint32('q'), c.state(Assignment{Action: "toggle"}).effective.Keyboard.Keysym)
	s.Contains(result.Error, "saved, but durability")
	s.Equal(1, len(binding.reconfigures))
}

func (s *controllerSuite) TestAmbiguousCommitClosesBindingsAndRequiresRepair() {
	c, backend := newTestController(s.T())
	old := &testBinding{id: 1, valid: true}
	backend.atomicRebind = true
	backend.results = append(backend.results, requestResult{binding: old})
	s.Require().True(saveCandidate(c, context.Background(), 'p').Completed)
	fault := &updateFault{
		Values: c.store.values, err: errors.New("commit acknowledgement lost"), after: true,
	}
	fault.afterUse = func() { fault.readErr = errors.New("read unavailable") }
	c.store.values = fault
	actual := saveCandidate(c, context.Background(), 'q')
	s.False(actual.Completed)
	s.True(actual.RepairRequired)
	s.Equal(1, old.closed)
	s.Equal(1, old.activated)
	s.Len(old.reconfigures, 1)
	s.Nil(c.state(Assignment{Action: "toggle"}).binding)
	s.Contains(actual.Error, "Could not confirm saved shortcut assignments")
}

func (s *controllerSuite) TestAtomicRebindSaveFailureCompensatesOldTrigger() {
	c, backend := newTestController(s.T())
	binding := &testBinding{id: 1, valid: true}
	backend.atomicRebind = true
	backend.results = append(backend.results, requestResult{binding: binding})
	s.Require().True(saveCandidate(c, context.Background(), 'p').Completed)
	c.store.values = updateFault{Values: c.store.values, err: errors.New("disk full")}
	result := saveCandidate(c, context.Background(), 'q')
	s.False(result.Completed)
	s.Equal(uint32('p'), result.Saved.Preferred.Keyboard.Keysym)
	s.Same(binding, c.state(Assignment{Action: "toggle"}).binding)
	s.Equal(uint32('q'), binding.reconfigures[0].Preferred.Keyboard.Keysym)
	s.Contains(result.Error, "previous trigger was restored")
	s.Equal(ResultActive, result.Targets[0].State)
	s.Equal(uint32('p'), binding.reconfigures[1].Preferred.Keyboard.Keysym)
	s.Zero(binding.closed)
}

func (s *controllerSuite) TestAtomicRebindCompensationFailureDisablesBinding() {
	c, backend := newTestController(s.T())
	binding := &testBinding{id: 1, valid: true}
	backend.atomicRebind = true
	backend.results = append(backend.results, requestResult{binding: binding})
	s.Require().True(saveCandidate(c, context.Background(), 'p').Completed)
	c.store.values = updateFault{Values: c.store.values, err: errors.New("disk full")}
	binding.reconfigureErrors = []error{nil, errors.New("restore denied")}
	result := saveCandidate(c, context.Background(), 'q')
	s.False(result.Completed)
	s.Contains(result.Error, "active trigger could not be restored")
	s.Contains(result.Error, "restore denied")
	s.False(binding.Valid())
	s.Equal(1, binding.closed)
	s.True(c.state(Assignment{Action: "toggle"}).retry)
	s.Equal(ResultError, result.Targets[0].State)
	s.Equal(uint32('p'), result.Saved.Preferred.Keyboard.Keysym)
}

func (s *controllerSuite) TestDeniedAndStaleBindingsPreserveSavedIntent() {
	c, b := newTestController(s.T())
	old := &testBinding{id: 1, valid: true}
	b.results = append(b.results, requestResult{binding: old})
	s.Require().True(saveCandidate(c, context.Background(), 'p').Completed)
	b.results = append(b.results, requestResult{err: errors.New("conflict")})
	actual := saveCandidate(c, context.Background(), 'q')
	s.Require().NotNil(actual.Saved)
	s.Equal(uint32('p'), actual.Saved.Preferred.Keyboard.Keysym)
	s.Same(old, c.state(Assignment{Action: "toggle"}).binding)
	s.Zero(old.closed)
	stale := &testBinding{id: 3, valid: false}
	b.results = append(b.results, requestResult{binding: stale})
	actual = saveCandidate(c, context.Background(), 'r')
	s.Require().NotNil(actual.Saved)
	s.Equal(uint32('p'), actual.Saved.Preferred.Keyboard.Keysym)
	s.Same(old, c.state(Assignment{Action: "toggle"}).binding)
	s.Zero(old.closed)
	s.Equal(1, stale.closed)
}

func (s *controllerSuite) TestRevocationPreservesIntentUntilExplicitCheck() {
	c, b := newTestController(s.T())
	first, recovered := &testBinding{id: 1, valid: true}, &testBinding{id: 2, valid: true}
	b.results = append(b.results, requestResult{binding: first})
	s.Require().True(saveCandidate(c, context.Background(), 'p').Completed)
	c.Observe(context.Background(), Event{Kind: "revoked", BindingID: c.assignments[0].ID, Binding: first, Reason: 1})
	s.Nil(c.state(Assignment{Action: "toggle"}).binding)
	s.Equal(1, first.closed)
	s.Require().NotNil(c.snapshot.Saved)
	s.True(c.snapshot.CheckAgain)
	before := len(b.requests)
	c.Run(context.Background(), UICommand{Action: "refresh"})
	s.Len(b.requests, before)
	s.NotEmpty(c.snapshot.Error)
	b.results = append(b.results, requestResult{binding: recovered})
	actual := runComplete(c, context.Background(), UICommand{Action: "check"})
	s.Same(recovered, c.state(Assignment{Action: "toggle"}).binding)
	s.False(actual.CheckAgain)
	s.Equal("active", actual.Status)
}

func (s *controllerSuite) TestRecorderSuspensionAndResume() {
	c, b := newTestController(s.T())
	first, resumed := &testBinding{id: 1, valid: true}, &testBinding{id: 2, valid: true}
	b.results = append(b.results, requestResult{binding: first})
	s.Require().True(saveCandidate(c, context.Background(), 'p').Completed)
	actual := c.Run(context.Background(), UICommand{Action: "suspend"})
	s.True(actual.Suspended)
	s.Equal(1, first.closed)
	b.results = append(b.results, requestResult{binding: resumed})
	actual = runComplete(c, context.Background(), UICommand{Action: "resume"})
	s.False(actual.Suspended)
	s.Same(resumed, c.state(Assignment{Action: "toggle"}).binding)
	s.Equal(1, resumed.activated)
}

func (s *controllerSuite) TestUnchangedRecordingRebindsWithoutWriting() {
	c, b := newTestController(s.T())
	first, rebound := &testBinding{id: 1, valid: true}, &testBinding{id: 2, valid: true}
	b.results = append(b.results, requestResult{binding: first}, requestResult{binding: rebound})
	s.Require().True(saveCandidate(c, context.Background(), 'p').Completed)
	c.Run(context.Background(), UICommand{Action: "suspend"})
	c.store.values = updateFault{Values: c.store.values, err: errors.New("unexpected write")}
	s.True(saveCandidate(c, context.Background(), 'p').Completed)
	runComplete(c, context.Background(), UICommand{Action: "resume"})
	s.Same(rebound, c.state(Assignment{Action: "toggle"}).binding)
	s.Len(b.requests, 2)
}

func (s *controllerSuite) TestRefusedRecordingRestoresOldIntentAndReportsFailure() {
	c, b := newTestController(s.T())
	first, restored := &testBinding{id: 1, valid: true}, &testBinding{id: 2, valid: true}
	b.results = append(b.results, requestResult{binding: first},
		requestResult{err: errors.New("compositor denied this shortcut")}, requestResult{binding: restored})
	s.Require().True(saveCandidate(c, context.Background(), 'p').Completed)
	before := rawAssignments(s.T(), c.preferences)
	c.Run(context.Background(), UICommand{Action: "suspend"})
	s.False(saveCandidate(c, context.Background(), 'q').Completed)
	actual := runComplete(c, context.Background(), UICommand{Action: "resume"})
	s.Same(restored, c.state(Assignment{Action: "toggle"}).binding)
	s.Equal("active", actual.Status)
	s.Contains(actual.Error, "compositor denied")
	after := rawAssignments(s.T(), c.preferences)
	s.Equal(before, after)
}

func (s *controllerSuite) TestCommittedDurabilityFailureKeepsNewBinding() {
	c, b := newTestController(s.T())
	first, replacement := &testBinding{id: 1, valid: true}, &testBinding{id: 2, valid: true}
	b.results = append(b.results, requestResult{binding: first}, requestResult{binding: replacement})
	s.Require().True(saveCandidate(c, context.Background(), 'p').Completed)
	c.store.values = updateFault{Values: c.store.values, err: errors.New("directory sync failed"), after: true}
	actual := saveCandidate(c, context.Background(), 'q')
	s.False(actual.Completed)
	s.Same(replacement, c.state(Assignment{Action: "toggle"}).binding)
	s.Equal(uint32('q'), actual.Saved.Preferred.Keyboard.Keysym)
	s.Contains(actual.Error, "saved, but durability")
	s.Equal(1, first.closed)
}

func (s *controllerSuite) TestCancelledConfirmationKeepsOldBytesAndBinding() {
	c, b := newTestController(s.T())
	first, candidate := &testBinding{id: 1, valid: true}, &testBinding{id: 2, valid: true}
	b.results = append(b.results, requestResult{binding: first}, requestResult{binding: candidate})
	s.Require().True(saveCandidate(c, context.Background(), 'p').Completed)
	before := rawAssignments(s.T(), c.preferences)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	b.afterRequest = cancel
	actual := saveCandidate(c, ctx, 'q')
	s.False(actual.Completed)
	s.Same(first, c.state(Assignment{Action: "toggle"}).binding)
	s.Equal(1, candidate.closed)
	s.Zero(candidate.activated)
	after := rawAssignments(s.T(), c.preferences)
	s.Equal(before, after)
}

func (s *controllerSuite) TestFailedRestorationRequiresExplicitRecovery() {
	c, b := newTestController(s.T())
	b.results = append(b.results, requestResult{binding: &testBinding{id: 1, valid: true}},
		requestResult{err: errors.New("candidate denied")}, requestResult{err: errors.New("saved binding denied")})
	s.Require().True(saveCandidate(c, context.Background(), 'p').Completed)
	c.Run(context.Background(), UICommand{Action: "suspend"})
	s.False(saveCandidate(c, context.Background(), 'q').Completed)
	actual := runComplete(c, context.Background(), UICommand{Action: "resume"})
	s.Equal("inactive", actual.Status)
	s.True(actual.CheckAgain)
	s.Contains(actual.Error, "candidate denied")
	s.Contains(actual.Error, "Could not restore the saved shortcut")
	s.Nil(c.state(Assignment{Action: "toggle"}).binding)
	s.Require().NotNil(actual.Saved)
	s.Equal(uint32('p'), actual.Saved.Preferred.Keyboard.Keysym)
}

func (s *controllerSuite) TestExternalStoreChangeBlocksReplacement() {
	c, b := newTestController(s.T())
	old := &testBinding{id: 1, valid: true}
	b.results = append(b.results, requestResult{binding: old})
	s.Require().True(saveCandidate(c, context.Background(), 'p').Completed)
	_, token, err := c.store.readAll()
	s.Require().NoError(err)
	_, err = c.store.saveAll([]Assignment{assigned("toggle", "", "", 'x')}, token)
	s.Require().NoError(err)
	actual := saveCandidate(c, context.Background(), 'q')
	s.Require().NotNil(actual.Saved)
	s.Equal(uint32('p'), actual.Saved.Preferred.Keyboard.Keysym)
	s.False(actual.Completed)
	s.NotEmpty(actual.Error)
	s.Same(old, c.state(Assignment{Action: "toggle"}).binding)
	s.Zero(old.closed)
	preserved, _, readErr := c.store.readAll()
	s.Require().NoError(readErr)
	s.Equal([]Assignment{assigned("toggle", "", "", 'x')}, preserved)
}

func (s *controllerSuite) TestCollectionBindingsAreIndependentAcrossRevocationAndSuspend() {
	c, backend := newTestController(s.T())
	first := assigned("command", "runix", "settings", 'a')
	second := assigned("command", "runix", "translate", 'b')
	seedAssignments(s.T(), c, []Assignment{first, second})
	c.observedStore = false
	c.refresh()
	a, b := &testBinding{id: 10, valid: true}, &testBinding{id: 11, valid: true}
	backend.results = []requestResult{{binding: a}, {binding: b}}
	snapshot := runComplete(c, context.Background(), UICommand{Action: "startup", Hidden: true})
	s.Require().Len(backend.requestAssignments, 2)
	s.Equal(first, backend.requestAssignments[0])
	s.Equal(second, backend.requestAssignments[1])
	s.Equal(1, a.activated)
	s.Equal(1, b.activated)
	s.Len(snapshot.Targets, 2)
	c.Observe(context.Background(), Event{Kind: "revoked", BindingID: first.ID, Binding: a, Reason: 2})
	s.Equal(1, a.closed)
	s.True(c.state(first).revoked)
	s.True(b.Valid())
	restored := &testBinding{id: 12, valid: true}
	backend.results = append(backend.results, requestResult{binding: restored})
	c.Run(context.Background(), UICommand{Action: "suspend"})
	s.Equal(1, b.closed)
	runComplete(c, context.Background(), UICommand{Action: "resume"})
	s.Equal(1, restored.activated)
	s.Nil(c.state(first).binding)
	s.Same(restored, c.state(second).binding)
}

func (s *controllerSuite) TestApplyTargetPreservesOtherIntent() {
	c, backend := newTestController(s.T())
	original := assigned("command", "runix", "settings", 'a')
	seedAssignments(s.T(), c, []Assignment{original})
	c.observedStore = false
	c.refresh()
	newBinding := &testBinding{id: 30, valid: true}
	backend.results = []requestResult{{binding: newBinding}}
	target := Assignment{Action: "command", ProviderID: "runix", ItemID: "translate"}
	c.Run(context.Background(), UICommand{Action: "candidate", Combination: combo('b'), Target: target})
	result := runComplete(c, context.Background(), UICommand{Action: "apply", Target: target})
	s.True(result.Completed)
	s.Equal(1, newBinding.activated)
	assignments, _, err := c.store.readAll()
	s.Require().NoError(err)
	want := []Assignment{
		original,
		assigned("command", "runix", "translate", 'b'),
	}
	s.Equal(want, assignments)
}

func (s *controllerSuite) TestCapabilityLossPreservesCodeAndCountsErrors() {
	c, backend := newTestController(s.T())
	assignment := assigned("toggle", "", "", 'a')
	seedAssignments(s.T(), c, []Assignment{assignment})
	c.observedStore = false
	c.refresh()
	binding := &testBinding{id: 1, valid: true}
	backend.results = []requestResult{{binding: binding}}
	snapshot := runComplete(c, context.Background(), UICommand{Action: "startup", Hidden: true})
	s.Equal(1, snapshot.ActiveCount)
	snapshot = c.Observe(context.Background(), Event{
		Kind: "available", Available: false, Code: "xx_seat_lost", Message: "Seat removed.",
	})
	s.Equal("xx_seat_lost", snapshot.SessionStatus)
	s.Equal("unavailable", snapshot.ConnectionStatus)
	s.Equal(0, snapshot.ActiveCount)
	s.Equal(1, snapshot.ErrorCount)
	s.Require().Len(snapshot.RecoveryEvents, 1)
	s.Equal("xx_seat_lost", snapshot.RecoveryEvents[0].Code)
	s.Equal(1, binding.closed)
}
