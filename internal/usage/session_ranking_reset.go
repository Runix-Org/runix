package usage

import (
	"context"
	"errors"

	"runix/internal/frecency"
	"runix/internal/launchable"
)

var (
	ErrRankingUnknown = errors.New("search ranking is not loaded; check storage and restart runix")
	ErrRankingBusy    = errors.New("a search ranking reset is still pending")
)

type RankingResetOperation struct {
	ID       uint64
	Identity launchable.Identity
	Pending  bool
	Err      error
}

type RankingResetSnapshot struct {
	known     bool
	operation RankingResetOperation
	revision  uint64
}

func (s *RankingResetSnapshot) Known() bool                      { return s.known }
func (s *RankingResetSnapshot) Operation() RankingResetOperation { return s.operation }
func (s *RankingResetSnapshot) Revision() uint64                 { return s.revision }

type rankingResetStore interface {
	ResetRanking(context.Context, launchable.Identity, int64) (RankingResetResult, error)
}

type pendingRankingReset struct {
	operation     RankingResetOperation
	barrier       uint64
	nowMS         int64
	done          chan struct{}
	contributions map[launchable.Identity]frecency.Value
}

func (r *pendingRankingReset) affects(id launchable.Identity) bool {
	return r.operation.Identity == (launchable.Identity{}) || r.operation.Identity == id
}

func (s *Session) RankingReset() *RankingResetSnapshot { return s.rankingView.Load() }

func (s *Session) publishRankingKnownLocked() {
	next := *s.rankingView.Load()
	next.known = s.rankingKnown && s.rankingSupported && s.learningView.Load().Known()
	s.rankingView.Store(&next)
}

// ResetRanking accepts one bounded operation. An empty identity resets all stored ranking.
func (s *Session) ResetRanking(identity launchable.Identity) (uint64, error) {
	s.learningAdmission.Lock()
	defer s.learningAdmission.Unlock()
	s.mu.Lock()
	current := s.rankingView.Load()
	var err error
	switch {
	case s.closed:
		err = ErrClosed
	case !current.Known() || s.learning == nil:
		err = ErrRankingUnknown
	case s.rankingPending != nil || current.operation.ID == ^uint64(0):
		err = ErrRankingBusy
	case identity != (launchable.Identity{}) && !validIdentity(identity):
		err = errors.New("search ranking reset needs a valid item")
	}
	if err != nil {
		s.mu.Unlock()
		return 0, err
	}
	pending := &pendingRankingReset{
		operation: RankingResetOperation{ID: current.operation.ID + 1, Identity: identity, Pending: true},
		barrier:   s.NextLearningRevision(), nowMS: s.now().UnixMilli(), done: make(chan struct{}),
		contributions: make(map[launchable.Identity]frecency.Value),
	}
	s.rankingPending = pending
	next := *current
	next.operation = pending.operation
	s.rankingView.Store(&next)
	learning := s.learning
	s.mu.Unlock()
	_, err = learning.admitWork(learningReset, QueryOperation{},
		func(ctx context.Context, store learningStore) (*QueryPreferences, error) {
			return s.commitRankingReset(ctx, store, pending)
		}, func(commitErr error) { s.finishRankingReset(pending, commitErr) })
	if err != nil {
		s.finishRankingReset(pending, err)
		return 0, err
	}
	return pending.operation.ID, nil
}

func (s *Session) commitRankingReset(ctx context.Context, store learningStore,
	pending *pendingRankingReset,
) (*QueryPreferences, error) {
	s.rankingWrites.Lock()
	defer s.rankingWrites.Unlock()
	resetStore, ok := store.(rankingResetStore)
	if !ok {
		return nil, ErrRankingUnknown
	}
	result, err := resetStore.ResetRanking(ctx, pending.operation.Identity, pending.nowMS)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	if pending.operation.Identity == (launchable.Identity{}) {
		s.rankingBarrier = pending.barrier
		clear(s.rankingItemBarriers)
	} else {
		if s.rankingItemBarriers == nil {
			s.rankingItemBarriers = make(map[launchable.Identity]uint64)
		}
		s.rankingItemBarriers[pending.operation.Identity] = pending.barrier
	}
	for key := range s.frecencyValues {
		id, parseErr := launchable.ParseIdentity(key)
		if parseErr == nil && pending.affects(id) {
			s.frecencyValues[key] = frecency.Value{ReferenceMS: pending.nowMS}
		}
	}
	for id, statistics := range result.Statistics {
		if pending.affects(id) {
			s.frecencyValues[id.String()] = statistics.Frecency
		}
	}
	for id, contribution := range pending.contributions {
		s.frecencyValues[id.String()] = frecency.Merge(s.frecencyValues[id.String()], contribution)
	}
	// Publish both ranking inputs before any subsequent success can publish a snapshot.
	learningView := *s.learningView.Load()
	learningView.preferences = result.Preferences
	learningView.revision++
	s.learningView.Store(&learningView)
	next := *s.rankingView.Load()
	next.revision++
	s.rankingView.Store(&next)
	s.publishLocked()
	s.mu.Unlock()
	return result.Preferences, nil
}

func (s *Session) finishRankingReset(pending *pendingRankingReset, err error) {
	s.mu.Lock()
	next := *s.rankingView.Load()
	next.operation.Pending, next.operation.Err = false, err
	s.rankingView.Store(&next)
	s.rankingPending = nil
	close(pending.done)
	s.publishLocked()
	cb := s.changed
	s.mu.Unlock()
	if cb != nil {
		cb()
	}
}

func (s *Session) rankingBlockedLocked(id launchable.Identity, revision uint64) bool {
	return revision <= s.rankingBarrier || revision <= s.rankingItemBarriers[id]
}

// A post-reset success waits for the reset outcome before its database write.
// Preaccepted successes still count, but cannot restore committed cleared ranking.
func (s *Session) incrementRanked(ctx context.Context, store sessionStore, event SuccessEvent) error {
	s.mu.Lock()
	pending := s.rankingPending
	wait := pending != nil && pending.affects(event.Identity) && event.revision > pending.barrier
	s.mu.Unlock()
	if wait {
		select {
		case <-pending.done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	s.rankingWrites.Lock()
	defer s.rankingWrites.Unlock()
	s.mu.Lock()
	event.SkipRanking = s.rankingBlockedLocked(event.Identity, event.revision)
	s.mu.Unlock()
	return store.Increment(ctx, event)
}
