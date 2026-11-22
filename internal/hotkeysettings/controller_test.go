package hotkeysettings

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/suite"
	"runix/internal/waylandhotkey"
)

type controllerSuite struct{ suite.Suite }

func TestControllerSuite(t *testing.T) { suite.Run(t, new(controllerSuite)) }

type testBinding struct {
	id        uint64
	valid     bool
	closed    int
	activated int
}

func (b *testBinding) ID() uint64  { return b.id }
func (b *testBinding) Valid() bool { return b.valid }
func (b *testBinding) Activate()   { b.activated++ }
func (b *testBinding) Close()      { b.closed++; b.valid = false }

type (
	requestResult struct {
		binding Binding
		err     error
	}
	testBackend struct {
		results      []requestResult
		requests     []waylandhotkey.Combination
		afterRequest func()
		events       chan Event
	}
)

func (b *testBackend) Request(ctx context.Context, combination waylandhotkey.Combination) (Binding, error) {
	b.requests = append(b.requests, combination)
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
func (b *testBackend) Events() <-chan Event { return b.events }

func newTestController(t *testing.T) (*Controller, *testBackend) {
	t.Helper()
	root := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", root)
	backend := &testBackend{events: make(chan Event, 8)}
	c := NewController(backend)
	c.store = store{path: filepath.Join(root, "runix", "hotkeys.json"), write: durableWrite}
	c.refresh()
	return c, backend
}

func combo(key uint32) waylandhotkey.Combination {
	return waylandhotkey.Combination{Keysym: key, Modifiers: waylandhotkey.Super}
}

func saveCandidate(c *Controller, ctx context.Context, k uint32) UISnapshot {
	c.Run(ctx, UICommand{Action: "candidate", Combination: combo(k)})
	return c.Run(ctx, UICommand{Action: "apply"})
}

func (s *controllerSuite) TestReplacementRetainsOldBindingOnPersistenceFailure() {
	c, b := newTestController(s.T())
	old, replacement := &testBinding{id: 1, valid: true}, &testBinding{id: 2, valid: true}
	b.results = append(b.results, requestResult{binding: old})
	first := saveCandidate(c, context.Background(), 'p')
	s.Require().True(first.Completed)
	s.Require().NotNil(first.Saved)
	s.Equal(1, old.activated)
	c.store.write = func(string, []byte) (bool, error) { return false, errors.New("disk full") }
	b.results = append(b.results, requestResult{binding: replacement})
	failed := saveCandidate(c, context.Background(), 'q')
	s.Require().NotNil(failed.Saved)
	s.Equal(uint32('p'), failed.Saved.Keysym)
	s.Same(old, c.active)
	s.Zero(old.closed)
	s.Equal(1, replacement.closed)
	s.Zero(replacement.activated)
}

func (s *controllerSuite) TestBoundReplacementActivatesOnlyAfterCommit() {
	c, b := newTestController(s.T())
	old, replacement := &testBinding{id: 1, valid: true}, &testBinding{id: 2, valid: true}
	b.results = append(b.results, requestResult{binding: old}, requestResult{binding: replacement})
	s.Require().True(saveCandidate(c, context.Background(), 'p').Completed)
	actual := saveCandidate(c, context.Background(), 'q')
	s.True(actual.Completed)
	s.Require().NotNil(actual.Saved)
	s.Equal(uint32('q'), actual.Saved.Keysym)
	s.Equal(1, old.closed)
	s.Equal(1, replacement.activated)
	s.Same(replacement, c.active)
}

func (s *controllerSuite) TestDeniedAndStaleBindingsPreserveSavedIntent() {
	c, b := newTestController(s.T())
	old := &testBinding{id: 1, valid: true}
	b.results = append(b.results, requestResult{binding: old})
	s.Require().True(saveCandidate(c, context.Background(), 'p').Completed)
	b.results = append(b.results, requestResult{err: errors.New("conflict")})
	actual := saveCandidate(c, context.Background(), 'q')
	s.Require().NotNil(actual.Saved)
	s.Equal(uint32('p'), actual.Saved.Keysym)
	s.Same(old, c.active)
	s.Zero(old.closed)
	stale := &testBinding{id: 3, valid: false}
	b.results = append(b.results, requestResult{binding: stale})
	actual = saveCandidate(c, context.Background(), 'r')
	s.Require().NotNil(actual.Saved)
	s.Equal(uint32('p'), actual.Saved.Keysym)
	s.Same(old, c.active)
	s.Zero(old.closed)
	s.Equal(1, stale.closed)
}

func (s *controllerSuite) TestRevocationPreservesIntentUntilExplicitCheck() {
	c, b := newTestController(s.T())
	first, recovered := &testBinding{id: 1, valid: true}, &testBinding{id: 2, valid: true}
	b.results = append(b.results, requestResult{binding: first})
	s.Require().True(saveCandidate(c, context.Background(), 'p').Completed)
	c.Observe(context.Background(), Event{Kind: "revoked", Binding: first, Reason: 1})
	s.Nil(c.active)
	s.Equal(1, first.closed)
	s.Require().NotNil(c.snapshot.Saved)
	s.True(c.snapshot.CheckAgain)
	before := len(b.requests)
	c.Run(context.Background(), UICommand{Action: "refresh"})
	s.Len(b.requests, before)
	s.NotEmpty(c.snapshot.Error)
	b.results = append(b.results, requestResult{binding: recovered})
	actual := c.Run(context.Background(), UICommand{Action: "check"})
	s.Same(recovered, c.active)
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
	actual = c.Run(context.Background(), UICommand{Action: "resume"})
	s.False(actual.Suspended)
	s.Same(resumed, c.active)
	s.Equal(1, resumed.activated)
}

func (s *controllerSuite) TestUnchangedRecordingRebindsWithoutWriting() {
	c, b := newTestController(s.T())
	first, rebound := &testBinding{id: 1, valid: true}, &testBinding{id: 2, valid: true}
	b.results = append(b.results, requestResult{binding: first}, requestResult{binding: rebound})
	s.Require().True(saveCandidate(c, context.Background(), 'p').Completed)
	c.Run(context.Background(), UICommand{Action: "suspend"})
	c.store.write = func(string, []byte) (bool, error) {
		s.Fail("an unchanged recording must not rewrite the assignment")
		return false, errors.New("unexpected write")
	}
	s.True(saveCandidate(c, context.Background(), 'p').Completed)
	c.Run(context.Background(), UICommand{Action: "resume"})
	s.Same(rebound, c.active)
	s.Len(b.requests, 2)
}

func (s *controllerSuite) TestRefusedRecordingRestoresOldIntentAndReportsFailure() {
	c, b := newTestController(s.T())
	first, restored := &testBinding{id: 1, valid: true}, &testBinding{id: 2, valid: true}
	b.results = append(b.results, requestResult{binding: first},
		requestResult{err: errors.New("compositor denied this shortcut")}, requestResult{binding: restored})
	s.Require().True(saveCandidate(c, context.Background(), 'p').Completed)
	before, err := os.ReadFile(c.store.path)
	s.Require().NoError(err)
	c.Run(context.Background(), UICommand{Action: "suspend"})
	s.False(saveCandidate(c, context.Background(), 'q').Completed)
	actual := c.Run(context.Background(), UICommand{Action: "resume"})
	s.Same(restored, c.active)
	s.Equal("active", actual.Status)
	s.Contains(actual.Error, "compositor denied")
	after, err := os.ReadFile(c.store.path)
	s.Require().NoError(err)
	s.Equal(before, after)
}

func (s *controllerSuite) TestCommittedDurabilityFailureKeepsNewBinding() {
	c, b := newTestController(s.T())
	first, replacement := &testBinding{id: 1, valid: true}, &testBinding{id: 2, valid: true}
	b.results = append(b.results, requestResult{binding: first}, requestResult{binding: replacement})
	s.Require().True(saveCandidate(c, context.Background(), 'p').Completed)
	write := c.store.write
	c.store.write = func(path string, data []byte) (bool, error) {
		committed, err := write(path, data)
		s.Require().NoError(err)
		return committed, errors.New("directory sync failed")
	}
	actual := saveCandidate(c, context.Background(), 'q')
	s.True(actual.Completed)
	s.Same(replacement, c.active)
	s.Equal(uint32('q'), actual.Saved.Keysym)
	s.Contains(actual.Error, "saved, but durability")
	s.Equal(1, first.closed)
}

func (s *controllerSuite) TestCancelledConfirmationKeepsOldBytesAndBinding() {
	c, b := newTestController(s.T())
	first, candidate := &testBinding{id: 1, valid: true}, &testBinding{id: 2, valid: true}
	b.results = append(b.results, requestResult{binding: first}, requestResult{binding: candidate})
	s.Require().True(saveCandidate(c, context.Background(), 'p').Completed)
	before, err := os.ReadFile(c.store.path)
	s.Require().NoError(err)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	b.afterRequest = cancel
	actual := saveCandidate(c, ctx, 'q')
	s.False(actual.Completed)
	s.Same(first, c.active)
	s.Equal(1, candidate.closed)
	s.Zero(candidate.activated)
	after, err := os.ReadFile(c.store.path)
	s.Require().NoError(err)
	s.Equal(before, after)
}

func (s *controllerSuite) TestFailedRestorationRequiresExplicitRecovery() {
	c, b := newTestController(s.T())
	b.results = append(b.results, requestResult{binding: &testBinding{id: 1, valid: true}},
		requestResult{err: errors.New("candidate denied")}, requestResult{err: errors.New("saved binding denied")})
	s.Require().True(saveCandidate(c, context.Background(), 'p').Completed)
	c.Run(context.Background(), UICommand{Action: "suspend"})
	s.False(saveCandidate(c, context.Background(), 'q').Completed)
	actual := c.Run(context.Background(), UICommand{Action: "resume"})
	s.Equal("inactive", actual.Status)
	s.True(actual.CheckAgain)
	s.Contains(actual.Error, "candidate denied")
	s.Contains(actual.Error, "Could not restore the saved shortcut")
	s.Nil(c.active)
	s.Require().NotNil(actual.Saved)
	s.Equal(uint32('p'), actual.Saved.Keysym)
}

func (s *controllerSuite) TestExternalFileChangeBlocksReplacement() {
	c, b := newTestController(s.T())
	old := &testBinding{id: 1, valid: true}
	b.results = append(b.results, requestResult{binding: old})
	s.Require().True(saveCandidate(c, context.Background(), 'p').Completed)
	_, err := c.store.save(&Assignment{Action: "toggle", Combination: combo('x')})
	s.Require().NoError(err)
	actual := saveCandidate(c, context.Background(), 'q')
	s.Require().NotNil(actual.Saved)
	s.Equal(uint32('p'), actual.Saved.Keysym)
	s.Same(old, c.active)
	s.Zero(old.closed)
	preserved, _, readErr := c.store.read()
	s.Require().NoError(readErr)
	s.Equal(&Assignment{Action: "toggle", Combination: combo('x')}, preserved)
}
