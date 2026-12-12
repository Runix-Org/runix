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
	r.mu.Lock()
	applyStarted, block := r.applyStarted, r.block
	r.mu.Unlock()
	if applyStarted != nil {
		select {
		case applyStarted <- struct{}{}:
		default:
		}
	}
	if block != nil {
		select {
		case <-block:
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

func (s *persistenceSuite) TestRestoreAllowsSettingsOnlyAndExplainsUnknownActions() {
	repo := &memoryRepository{base: 800, entries: map[uint64]PersistentEntry{
		11: {
			ID: 11, Persistence: Persistent, Severity: Info,
			Actions: []Action{
				{ID: "settings", Label: "Settings", Kind: "settings", Section: "general", Enabled: true},
				{ID: "unknown", Label: "Unknown", Kind: "shell", Section: "rm -rf", Enabled: true},
			},
		},
	}}
	service := NewPersistent(repo, nil)
	s.Require().NoError(service.WaitLoaded(context.Background()))
	entry, ok := service.Get(11)
	s.Require().True(ok)
	s.Require().Len(entry.Actions, 1)
	s.Equal("general", entry.Actions[0].Section)
	s.Equal("This action is no longer available.", entry.ActionUnavailable)
	s.NoError(service.Shutdown(context.Background()))
}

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

func (s *persistenceSuite) TestHistorySearchRepairsKeyboardLayoutWithinEligibleRows() {
	service := New()
	_, accepted := service.Create(Message{
		Persistence: Persistent, Severity: Warning, Title: "Привет", Message: "A greeting",
	})
	s.Require().True(accepted)
	_, accepted = service.Create(Message{
		Persistence: Persistent, Severity: Info, Title: "Unrelated",
		Message: "This should not admit a correction",
	})
	s.Require().True(accepted)

	matches := service.Query(Filter{Search: "ghbdtn", Severity: Warning})
	s.Require().Len(matches, 1)
	s.Equal("Привет", matches[0].Title)
	s.Empty(service.Query(Filter{Search: "ghbdtn", Severity: Error}))
	s.NoError(service.Shutdown(context.Background()))
}

func (s *persistenceSuite) TestFailureIsUnsavedAndShutdownIsBounded() {
	repo := &memoryRepository{base: 300, entries: map[uint64]PersistentEntry{}, block: make(chan struct{})}
	service := NewPersistent(repo, nil)
	defer close(repo.block)
	s.Require().NoError(service.WaitLoaded(context.Background()))
	id, accepted := service.Create(Message{Persistence: Persistent, Severity: Info, Message: "durable"})
	s.Require().True(accepted)
	service.MarkRead(id)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	s.ErrorIs(service.Shutdown(ctx), context.DeadlineExceeded)
	s.True(service.Unsaved())
	s.ErrorIs(service.Shutdown(context.Background()), context.Canceled)
}

func (s *persistenceSuite) TestWriteFailureSurvivesRepeatedFlushAndShutdown() {
	failedRepo := &memoryRepository{
		base: 400, entries: map[uint64]PersistentEntry{}, applyErr: errors.New("write secret"),
	}
	failed := NewPersistent(failedRepo, nil)
	s.Require().NoError(failed.WaitLoaded(context.Background()))
	failedID, accepted := failed.Create(Message{Persistence: Persistent, Severity: Info})
	s.Require().True(accepted)
	failed.MarkRead(failedID)
	s.ErrorIs(failed.Flush(context.Background()), failedRepo.applyErr)
	s.ErrorIs(failed.Flush(context.Background()), failedRepo.applyErr)
	s.True(failed.Unsaved())
	s.ErrorIs(failed.Shutdown(context.Background()), failedRepo.applyErr)
}

func (s *persistenceSuite) TestOpenFailureIsNotAnIntentionalMemoryOnlyService() {
	openFailure := NewPersistent(nil, errors.New("open secret"))
	s.True(openFailure.Unsaved())
	s.NotEmpty(openFailure.Snapshot())
	s.ErrorContains(openFailure.Flush(context.Background()), "notification history is unsaved")
	s.ErrorContains(openFailure.WaitLoaded(context.Background()), "notification history is unsaved")
	memoryOnly := New()
	s.NoError(memoryOnly.Flush(context.Background()))
	s.NoError(memoryOnly.WaitLoaded(context.Background()))
}

func (s *persistenceSuite) TestDeleteHistoryFailurePreservesEntryAndAllowsRetry() {
	repo := &memoryRepository{
		base: 600, entries: map[uint64]PersistentEntry{}, applyErr: errors.New("delete failed"),
	}
	service := NewPersistent(repo, nil)
	ctx := context.Background()
	s.Require().NoError(service.WaitLoaded(ctx))
	id, accepted := service.Create(Message{Persistence: Persistent, Severity: Info, Title: "keep me"})
	s.Require().True(accepted)
	s.ErrorContains(service.DeleteHistory(ctx, id), "delete failed")
	available := false
	for _, entry := range service.Snapshot() {
		available = available || entry.ID == id
	}
	s.True(available)
	repo.mu.Lock()
	repo.applyErr = nil
	repo.mu.Unlock()
	s.NoError(service.DeleteHistory(ctx, id))
	for _, entry := range service.Snapshot() {
		s.NotEqual(id, entry.ID)
	}
	s.Error(service.Shutdown(ctx))
}

func (s *persistenceSuite) TestCancelledSessionMutationKeepsHistory() {
	service := New()
	defer service.Close()
	id, accepted := service.Create(Message{Persistence: Session, Severity: Info, Title: "keep session entry"})
	s.Require().True(accepted)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s.ErrorIs(service.DeleteHistory(ctx, id), context.Canceled)
	s.ErrorIs(service.ClearHistory(ctx), context.Canceled)
	entries := service.Query(Filter{})
	s.Require().Len(entries, 1)
	s.Equal(id, entries[0].ID)
}

func (s *persistenceSuite) TestClearHistoryWaitsForRestoredEntries() {
	loadBlock := make(chan struct{})
	loadStarted := make(chan struct{}, 1)
	repo := &memoryRepository{
		base: 650,
		entries: map[uint64]PersistentEntry{
			42: {ID: 42, Persistence: Persistent, Severity: Info, Title: "restored"},
		},
		loadBlock:   loadBlock,
		loadStarted: loadStarted,
	}
	service := NewPersistent(repo, nil)
	ctx := context.Background()
	result := make(chan error, 1)
	go func() { result <- service.ClearHistory(ctx) }()
	<-loadStarted
	close(loadBlock)
	s.NoError(<-result)
	s.Empty(service.Snapshot())
	repo.mu.Lock()
	_, exists := repo.entries[42]
	repo.mu.Unlock()
	s.False(exists)
	s.NoError(service.Shutdown(ctx))
}

func (s *persistenceSuite) TestAdmittedDeleteFinishesAndSuppressesConcurrentUpdates() {
	repo := &memoryRepository{base: 700, entries: map[uint64]PersistentEntry{}}
	service := NewPersistent(repo, nil)
	ctx := context.Background()
	s.Require().NoError(service.WaitLoaded(ctx))
	id, accepted := service.Create(Message{Persistence: Persistent, Severity: Progress, Title: "working"})
	s.Require().True(accepted)
	s.Require().NoError(service.Flush(ctx))
	repo.mu.Lock()
	repo.block = make(chan struct{})
	repo.applyStarted = make(chan struct{}, 1)
	started, block := repo.applyStarted, repo.block
	repo.mu.Unlock()
	mutationCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- service.DeleteHistory(mutationCtx, id) }()
	select {
	case <-started:
	case <-time.After(time.Second):
		s.FailNow("delete did not reach storage")
	}
	progress := 0.5
	s.True(service.Update(id, Message{Severity: Progress, Title: "still working", Progress: &progress}))
	cancel()
	close(block)
	s.NoError(<-done)
	s.True(service.Complete(id, Message{Severity: Success, Title: "finished"}))
	s.NoError(service.Flush(ctx))
	repo.mu.Lock()
	_, exists := repo.entries[id]
	repo.mu.Unlock()
	s.False(exists)
	s.NoError(service.Shutdown(ctx))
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
