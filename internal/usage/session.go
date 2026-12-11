package usage

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"runix/internal/frecency"
	"runix/internal/launchable"
)

const sessionQueueSize = 32

// Snapshot is immutable after publication; callers must not modify its maps.
// LastSuccess contains only known UTC Unix millisecond timestamps.
type Snapshot struct {
	// Loading covers the initial statistics and favorite reads, including failure completion.
	Loading     bool
	Counts      map[string]int64
	LastSuccess map[string]int64
	Frecency    map[string]frecency.Value
	Warning     string
}

type sessionStore interface {
	Load(context.Context) (map[launchable.Identity]Statistics, error)
	Increment(context.Context, SuccessEvent) error
	Close(context.Context) error
	learningStore
}

type Session struct {
	mu                       sync.Mutex
	loading                  bool
	preferencesLoading       bool
	counts                   map[string]int64
	lastSuccess              map[string]int64
	frecencyValues           map[string]frecency.Value
	warning                  string
	preferenceWarning        string
	learningWarning          string
	learningAdmissionWarning string
	view                     atomic.Pointer[Snapshot]
	preferencesView          atomic.Pointer[PreferenceSnapshot]
	preferences              *Preferences
	learning                 *Learning
	learningView             atomic.Pointer[LearningSnapshot]
	learningUnavailable      bool
	learningDeletes          []pendingLearningDelete
	learningNextID           uint64
	learningRevision         atomic.Uint64
	learningAdmission        sync.Mutex
	rankingWrites            sync.Mutex
	rankingKnown             bool
	rankingView              atomic.Pointer[RankingResetSnapshot]
	rankingBarrier           uint64
	rankingItemBarriers      map[launchable.Identity]uint64
	rankingPending           *pendingRankingReset
	queue                    chan SuccessEvent
	stop                     chan struct{}
	done                     chan struct{}
	closed                   bool
	changed                  func()
	cancel                   context.CancelFunc
	now                      func() time.Time
	preferencesDone          chan struct{}
	preferencesOpened        chan struct{}
}

type pendingLearningDelete struct {
	id       uint64
	identity launchable.Identity
}

// NewSession starts one background owner for loading and serialized writes.
func NewSession(
	env Environment,
	openPreferences func(context.Context) (PreferenceStorage, error),
	changed func(),
) *Session {
	return newSessionWorkers(changed,
		func(ctx context.Context) (sessionStore, error) { return Open(ctx, env) }, openPreferences)
}

func newSessionWorkers(changed func(), open func(context.Context) (sessionStore, error),
	openPreferences func(context.Context) (PreferenceStorage, error),
) *Session {
	return newSessionWorkersAt(changed, open, openPreferences, time.Now)
}

func newSessionWorkersAt(changed func(), open func(context.Context) (sessionStore, error),
	openPreferences func(context.Context) (PreferenceStorage, error), now func() time.Time,
) *Session {
	root, cancel := context.WithCancel(context.Background())
	s := &Session{
		counts: make(map[string]int64), lastSuccess: make(map[string]int64),
		frecencyValues: make(map[string]frecency.Value), loading: true,
		queue: make(chan SuccessEvent, sessionQueueSize), stop: make(chan struct{}),
		done: make(chan struct{}), preferencesDone: make(chan struct{}),
		preferencesOpened: make(chan struct{}), changed: changed,
		cancel: cancel, now: now, preferencesLoading: true,
	}
	s.publishLocked()
	s.preferencesView.Store(&PreferenceSnapshot{})
	s.learningView.Store(&LearningSnapshot{preferences: &QueryPreferences{}})
	s.rankingView.Store(&RankingResetSnapshot{})
	go s.runPreferences(root, openPreferences)
	go s.run(root, open)
	return s
}

func (s *Session) runPreferences(root context.Context,
	open func(context.Context) (PreferenceStorage, error),
) {
	defer close(s.preferencesDone)
	if open == nil {
		close(s.preferencesOpened)
		s.publishPreferenceError(errors.New("preference storage opener is unavailable"))
		return
	}
	ctx, cancel := context.WithTimeout(root, operationTimeout)
	storage, err := open(ctx)
	close(s.preferencesOpened)
	cancel()
	if err != nil {
		s.publishPreferenceError(err)
		return
	}
	ready := make(chan struct{})
	var preferences *Preferences
	preferences = NewPreferences(storage, func() {
		<-ready
		s.publishPreferences(preferences.Snapshot())
	})
	s.mu.Lock()
	if !s.closed {
		s.preferences = preferences
	}
	s.mu.Unlock()
	close(ready)
	<-s.stop
	if closeErr := preferences.Close(context.Background()); closeErr != nil {
		<-preferences.done
	}
}

func (s *Session) publishPreferenceError(err error) {
	snapshot := &PreferenceSnapshot{err: err, aliases: &AliasSnapshot{err: err}}
	s.publishPreferences(snapshot)
}

func (s *Session) publishPreferences(snapshot *PreferenceSnapshot) {
	s.preferencesView.Store(snapshot)
	s.mu.Lock()
	if (snapshot.Known() || snapshot.Err() != nil) &&
		(snapshot.Aliases().Known() || snapshot.Aliases().Err() != nil) {
		s.preferencesLoading = false
	}
	if snapshot.Operation().Err != nil {
		s.preferenceWarning = "Favorites could not be saved. Check preference storage and try again. " +
			snapshot.Operation().Err.Error()
	} else if snapshot.Err() != nil {
		s.preferenceWarning = "Favorites could not be loaded. Check preference storage and restart runix. " +
			snapshot.Err().Error()
	} else {
		s.preferenceWarning = ""
	}
	if warning := aliasPreferenceWarning(snapshot.Aliases()); warning != "" {
		if s.preferenceWarning != "" {
			s.preferenceWarning += " "
		}
		s.preferenceWarning += warning
	}
	s.publishLocked()
	cb := s.changed
	s.mu.Unlock()
	if cb != nil {
		cb()
	}
}

// NextLearningRevision orders captured choices and future ranking reset barriers.
func (s *Session) NextLearningRevision() uint64 { return s.learningRevision.Add(1) }

func (s *Session) Success(activation launchable.Activation) {
	id := activation.Target.Identity
	revision := activation.Query.EventRevision
	if revision == 0 {
		revision = s.NextLearningRevision()
	}
	event := SuccessEvent{Identity: id, UnixMS: s.now().UnixMilli(), revision: revision}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	key := id.String()
	if s.counts[key] == math.MaxInt64 {
		s.setWarningLocked("Launch statistics reached the maximum count. Some statistics remain unsaved.")
	} else {
		s.counts[key]++
		if previous, known := s.lastSuccess[key]; !known || event.UnixMS > previous {
			s.lastSuccess[key] = event.UnixMS
		}
		if !s.rankingBlockedLocked(id, revision) {
			if value, known := s.frecencyValues[key]; known {
				s.frecencyValues[key] = frecency.Add(value, event.UnixMS)
			} else {
				s.frecencyValues[key] = frecency.Value{Score: 1, ReferenceMS: event.UnixMS}
			}
			if pending := s.rankingPending; pending != nil && pending.affects(id) && revision > pending.barrier {
				if contribution, known := pending.contributions[id]; known {
					pending.contributions[id] = frecency.Add(contribution, event.UnixMS)
				} else {
					pending.contributions[id] = frecency.Value{Score: 1, ReferenceMS: event.UnixMS}
				}
			}
		}
	}
	select {
	case s.queue <- event:
	default:
		s.setWarningLocked("Launch statistics could not be saved. Some statistics remain unsaved.")
		fmt.Fprintln(os.Stderr, "usage history: pending launch queue is full")
	}
	s.publishLocked()
	cb := s.changed
	s.mu.Unlock()
	query := activation.Query
	if query.Key.Valid() && query.QueryRevision != 0 && query.ProjectionRevision != 0 &&
		query.EventRevision != 0 && query.RelevanceClass >= 3 && query.RelevanceClass <= 7 &&
		!query.Repair && query.RepairKind == "" {
		// Usage and learning are independent commits; neither failure undoes the other.
		_, _ = s.learnQuery(QuerySelection{Key: query.Key, Identity: id, TimeMS: event.UnixMS}, revision)
	}
	if cb != nil {
		cb()
	}
}

func (s *Session) Snapshot() *Snapshot { return s.view.Load() }

// Favorites returns the latest immutable committed preference snapshot.
func (s *Session) Favorites() *PreferenceSnapshot { return s.preferencesView.Load() }

// SetFavorite accepts a captured full identity and returns its operation ID, not a durability claim.
func (s *Session) SetFavorite(id launchable.Identity, pinned bool) (uint64, error) {
	s.mu.Lock()
	if s.closed || s.preferences == nil {
		s.mu.Unlock()
		return 0, ErrClosed
	}
	preferences := s.preferences
	s.mu.Unlock()
	return preferences.Set(id, pinned)
}

// RetirePreferences commits command-owned deletion after prior preference writes have finished.
// committed reports the DATA commit even when post-commit cleanup returns an error.
func (s *Session) RetirePreferences(
	ctx context.Context, id launchable.Identity, commit func() (bool, error),
) (bool, error) {
	s.mu.Lock()
	if s.closed || s.preferences == nil {
		s.mu.Unlock()
		return false, ErrClosed
	}
	preferences := s.preferences
	s.mu.Unlock()
	return preferences.Retire(ctx, id, commit)
}

func (s *Session) publishLocked() {
	warning := s.warning
	for _, detail := range []string{s.preferenceWarning, s.learningWarning, s.learningAdmissionWarning} {
		if detail != "" {
			if warning != "" {
				warning += " "
			}
			warning += detail
		}
	}
	s.view.Store(&Snapshot{
		Loading: s.loading || s.preferencesLoading,
		Counts:  maps.Clone(s.counts), LastSuccess: maps.Clone(s.lastSuccess),
		Frecency: maps.Clone(s.frecencyValues), Warning: warning,
	})
}

func (s *Session) setWarningLocked(text string) { s.warning = text }

func (s *Session) run(root context.Context, open func(context.Context) (sessionStore, error)) {
	defer close(s.done)
	<-s.preferencesOpened
	ctx, cancel := context.WithTimeout(root, operationTimeout)
	store, err := open(ctx)
	cancel()
	if err != nil {
		s.mu.Lock()
		s.loading = false
		pendingDeletes := len(s.learningDeletes)
		s.learningDeletes = nil
		s.learningUnavailable = true
		s.mu.Unlock()
		s.setWarning("Launch statistics could not be opened. Session statistics remain unsaved.", err)
		if pendingDeletes > 0 {
			s.setLearningWarning("Query preferences could not be cleared because the state database did not open.", err)
		}
		return
	}
	s.attachLearning(store)
	s.mu.Lock()
	learning := s.learning
	s.mu.Unlock()
	defer func() {
		closeLearning(learning)
		if closeErr := store.Close(context.Background()); closeErr != nil {
			s.setWarning("Launch statistics could not be closed. Some statistics may remain unsaved.", closeErr)
		}
	}()

	ctx, cancel = context.WithTimeout(root, operationTimeout)
	loaded, err := store.Load(ctx)
	cancel()
	if err != nil {
		s.mu.Lock()
		s.loading = false
		s.mu.Unlock()
		s.setWarning("Launch statistics could not be loaded. Session statistics remain unsaved.", err)
	} else {
		s.mu.Lock()
		s.loading = false
		s.rankingKnown = true
		s.publishRankingKnownLocked()
		for id, statistics := range loaded {
			key := id.String()
			if math.MaxInt64-s.counts[key] < statistics.Count {
				s.counts[key] = math.MaxInt64
			} else {
				s.counts[key] += statistics.Count
			}
			if statistics.LastSuccess.Valid {
				previous, known := s.lastSuccess[key]
				if !known || statistics.LastSuccess.Int64 > previous {
					s.lastSuccess[key] = statistics.LastSuccess.Int64
				}
			}
			if local, known := s.frecencyValues[key]; known {
				s.frecencyValues[key] = frecency.Merge(statistics.Frecency, local)
			} else {
				s.frecencyValues[key] = statistics.Frecency
			}
		}

		s.publishLocked()
		cb := s.changed
		s.mu.Unlock()
		if cb != nil {
			cb()
		}
	}
	for {
		select {
		case <-s.stop:
			s.drain(root, store)
			return
		default:
		}
		select {
		case event := <-s.queue:
			ctx, cancel = context.WithTimeout(root, operationTimeout)
			err = s.incrementRanked(ctx, store, event)
			cancel()
			if err != nil {
				s.setWarning("Launch statistics could not be saved. Some statistics remain unsaved.", err)
			}
		case <-s.stop:
			s.drain(root, store)
			return
		}
	}
}

func (s *Session) drain(root context.Context, store sessionStore) {
	deadline := time.Now().Add(operationTimeout)
	for {
		select {
		case event := <-s.queue:
			remaining := time.Until(deadline)
			if remaining <= 0 {
				s.setWarning("Launch statistics could not be fully saved during shutdown. "+
					"Some statistics remain unsaved.", nil)
				return
			}
			ctx, cancel := context.WithTimeout(root, remaining)
			err := s.incrementRanked(ctx, store, event)
			cancel()
			if err != nil {
				s.setWarning("Launch statistics could not be fully saved during shutdown. "+
					"Some statistics remain unsaved.", err)
				return
			}
		default:
			return
		}
	}
}

func (s *Session) setWarning(text string, err error) {
	fmt.Fprintf(os.Stderr, "usage history: %s", text)
	if err != nil {
		fmt.Fprintf(os.Stderr, ": %v", err)
	}
	fmt.Fprintln(os.Stderr)
	s.mu.Lock()
	s.warning = text
	s.publishLocked()
	cb := s.changed
	s.mu.Unlock()
	if cb != nil {
		cb()
	}
}

func (s *Session) Close() {
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		close(s.stop)
	}
	s.mu.Unlock()
	timer := time.NewTimer(operationTimeout)
	defer timer.Stop()
	stateDone, preferencesDone := s.done, s.preferencesDone
	for stateDone != nil || preferencesDone != nil {
		select {
		case <-stateDone:
			stateDone = nil
		case <-preferencesDone:
			preferencesDone = nil
		case <-timer.C:
			s.setWarning("Launch statistics could not be fully saved during shutdown. Some statistics remain unsaved.",
				context.DeadlineExceeded)
			s.cancel()
			<-s.done
			<-s.preferencesDone
			return
		}
	}
	s.cancel()
}
