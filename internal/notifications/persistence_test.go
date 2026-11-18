package notifications

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
)

type memoryRepository struct {
	mu           sync.Mutex
	base         uint64
	entries      map[uint64]PersistentEntry
	loads        int
	applies      []Mutation
	applyErr     error
	block        chan struct{}
	loadBlock    chan struct{}
	loadStarted  chan struct{}
	applyStarted chan struct{}
	applied      chan struct{}
}

func (r *memoryRepository) Reserve(context.Context) (uint64, error) { return r.base, nil }
func (r *memoryRepository) LoadNotifications(ctx context.Context, _ Retention) ([]PersistentEntry, error) {
	if r.loadStarted != nil {
		select {
		case r.loadStarted <- struct{}{}:
		default:
		}
	}
	if r.loadBlock != nil {
		select {
		case <-r.loadBlock:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.loads++
	out := make([]PersistentEntry, 0, len(r.entries))
	for _, e := range r.entries {
		out = append(out, e)
	}
	return out, nil
}

func (r *memoryRepository) Apply(ctx context.Context, m Mutation, _ Retention) error {
	if r.applyStarted != nil {
		select {
		case r.applyStarted <- struct{}{}:
		default:
		}
	}
	if r.block != nil {
		select {
		case <-r.block:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.applies = append(r.applies, m)
	if r.applyErr != nil {
		return r.applyErr
	}
	if m.Clear {
		clear(r.entries)
	}
	for _, id := range m.Delete {
		delete(r.entries, id)
	}
	for _, e := range m.Upserts {
		r.entries[e.ID] = e
	}
	if r.applied != nil {
		select {
		case r.applied <- struct{}{}:
		default:
		}
	}
	return nil
}

type persistenceSuite struct{ suite.Suite }

func TestPersistenceSuite(t *testing.T) { suite.Run(t, new(persistenceSuite)) }
func (s *persistenceSuite) TestNamespaceLoadCoalescingAndClearBarrier() {
	repo := &memoryRepository{
		base: 100,
		entries: map[uint64]PersistentEntry{
			9: {ID: 9, Persistence: Persistent, Severity: Progress, Title: "foreign", Count: 1},
		},
	}
	service := NewPersistent(repo, nil)
	ctx := context.Background()
	s.NoError(service.WaitLoaded(ctx))
	foreign, ok := service.Get(9)
	s.True(ok)
	s.Equal(Progress, foreign.Severity)
	s.False(service.Update(9, Message{Severity: Progress}))
	id, ok := service.Create(Message{Persistence: Persistent, Severity: Progress, Title: "safe"})
	s.True(ok)
	s.Equal(uint64(101), id)
	s.True(service.Update(id, Message{Persistence: Persistent, Severity: Progress, Message: "later"}))
	service.Clear()
	s.True(service.Update(id, Message{Persistence: Persistent, Severity: Progress, Message: "must not return"}))
	s.NoError(service.Flush(ctx))
	repo.mu.Lock()
	_, exists := repo.entries[id]
	s.False(exists)
	applied := append([]Mutation(nil), repo.applies...)
	repo.mu.Unlock()
	s.NotEmpty(applied)
	s.NoError(service.Shutdown(ctx))
}

func (s *persistenceSuite) TestSafeProjectionReadStateAndLiteralQuery() {
	repo := &memoryRepository{base: 200, entries: map[uint64]PersistentEntry{}}
	service := NewPersistent(repo, nil)
	s.NoError(service.WaitLoaded(context.Background()))
	id, _ := service.Create(Message{
		Persistence: Persistent, Severity: Warning, Title: "[literal]", Message: "safe",
		Details: "safe details", SessionDetails: "private",
	})
	service.MarkRead(id)
	s.NoError(service.Flush(context.Background()))
	matches := service.Query(Filter{Search: "[literal]", Severity: Warning})
	s.Len(matches, 1)
	s.True(matches[0].Read)
	repo.mu.Lock()
	stored := repo.entries[id]
	repo.mu.Unlock()
	s.Equal("safe details", stored.Details)
	service.Clear()
	s.NoError(service.Flush(context.Background()))
	s.NoError(service.Shutdown(context.Background()))
}

func (s *persistenceSuite) TestFailureIsUnsavedAndShutdownIsBounded() {
	repo := &memoryRepository{base: 300, entries: map[uint64]PersistentEntry{}, block: make(chan struct{})}
	service := NewPersistent(repo, nil)
	s.NoError(service.WaitLoaded(context.Background()))
	id, _ := service.Create(Message{Persistence: Persistent, Severity: Info, Message: "durable"})
	service.MarkRead(id)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	s.Error(service.Shutdown(ctx))
	close(repo.block)
	s.Error(service.Shutdown(context.Background()))

	failedRepo := &memoryRepository{
		base: 400, entries: map[uint64]PersistentEntry{}, applyErr: errors.New("write secret"),
	}
	failed := NewPersistent(failedRepo, nil)
	s.NoError(failed.WaitLoaded(context.Background()))
	failedID, _ := failed.Create(Message{Persistence: Persistent, Severity: Info})
	failed.MarkRead(failedID)
	s.Error(failed.Flush(context.Background()))
	s.Error(failed.Flush(context.Background()))
	s.True(failed.Unsaved())
	s.Error(failed.Shutdown(context.Background()))

	openFailure := NewPersistent(nil, errors.New("open secret"))
	s.True(openFailure.Unsaved())
	s.NotEmpty(openFailure.Snapshot())
	s.ErrorContains(openFailure.Flush(context.Background()), "notification history is unsaved")
	s.ErrorContains(openFailure.WaitLoaded(context.Background()), "notification history is unsaved")
	memoryOnly := New()
	s.NoError(memoryOnly.Flush(context.Background()))
	s.NoError(memoryOnly.WaitLoaded(context.Background()))
}

func (s *persistenceSuite) TestPendingWriteAutoCommits() {
	repo := &memoryRepository{base: 500, entries: map[uint64]PersistentEntry{}, applied: make(chan struct{}, 1)}
	service := NewPersistent(repo, nil)
	s.NoError(service.WaitLoaded(context.Background()))
	id, _ := service.Create(Message{Persistence: Persistent, Severity: Info, Message: "auto commit"})
	select {
	case <-repo.applied:
	case <-time.After(time.Second):
		s.FailNow("pending write did not auto-commit")
	}
	repo.mu.Lock()
	_, ok := repo.entries[id]
	repo.mu.Unlock()
	s.True(ok)
	s.NoError(service.Shutdown(context.Background()))
}

func (s *persistenceSuite) TestClearBeforeLoadSuppressesRestoredRows() {
	repo := &memoryRepository{
		base: 600,
		entries: map[uint64]PersistentEntry{
			17: {ID: 17, Persistence: Persistent, Severity: Info, Title: "old"},
		},
		loadBlock: make(chan struct{}), loadStarted: make(chan struct{}, 1),
	}
	service := NewPersistent(repo, nil)
	<-repo.loadStarted
	service.Clear()
	close(repo.loadBlock)
	s.NoError(service.WaitLoaded(context.Background()))
	s.Empty(service.Query(Filter{}))
	s.NoError(service.Flush(context.Background()))
	repo.mu.Lock()
	count := len(repo.entries)
	repo.mu.Unlock()
	s.Zero(count)
	s.NoError(service.Shutdown(context.Background()))
}

func (s *persistenceSuite) TestQueueOverflowDoesNotDeadlockServiceLock() {
	repo := &memoryRepository{
		base: 700, entries: map[uint64]PersistentEntry{},
		block: make(chan struct{}), applyStarted: make(chan struct{}, 1),
	}
	service := NewPersistent(repo, nil)
	s.NoError(service.WaitLoaded(context.Background()))
	for range persistenceQueueLimit / 2 {
		service.Create(Message{Persistence: Persistent, Severity: Info})
	}
	<-repo.applyStarted
	finished := make(chan struct{})
	go func() {
		for range persistenceQueueLimit + 1 {
			service.Create(Message{Persistence: Persistent, Severity: Info})
		}
		close(finished)
	}()
	select {
	case <-finished:
	case <-time.After(time.Second):
		s.FailNow("queue overflow deadlocked notification mutation")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	s.Error(service.Shutdown(ctx))
}
