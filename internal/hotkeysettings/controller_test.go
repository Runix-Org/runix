package hotkeysettings

import (
	"context"
	"errors"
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
		results  []requestResult
		requests []waylandhotkey.Combination
		events   chan Event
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
