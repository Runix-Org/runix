package usage

import (
	"context"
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
	rankingSupported         bool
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
}

type pendingLearningDelete struct {
	id       uint64
	identity launchable.Identity
}

// NewSession starts one background owner for loading and serialized writes.
func NewSession(env Environment, changed func()) *Session {
	return newSession(changed, func(ctx context.Context) (sessionStore, error) { return Open(ctx, env) })
}

func newSession(changed func(), open func(context.Context) (sessionStore, error)) *Session {
	return newSessionAt(changed, open, time.Now)
}

func newSessionAt(changed func(), open func(context.Context) (sessionStore, error), now func() time.Time) *Session {
	root, cancel := context.WithCancel(context.Background())
	s := &Session{
		counts: make(map[string]int64), lastSuccess: make(map[string]int64),
		frecencyValues: make(map[string]frecency.Value),
		loading:        true,
		queue:          make(chan SuccessEvent, sessionQueueSize),
		stop:           make(chan struct{}), done: make(chan struct{}), changed: changed, cancel: cancel, now: now,
	}
	s.publishLocked()
	s.preferencesView.Store(&PreferenceSnapshot{})
	s.learningView.Store(&LearningSnapshot{preferences: &QueryPreferences{}})
	s.rankingView.Store(&RankingResetSnapshot{})
	go s.run(root, open)
	return s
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
	defer s.cancel()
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
	var learning *Learning
	if storeWithLearning, ok := store.(learningStore); ok {
		s.attachLearning(storeWithLearning)
		s.mu.Lock()
		learning = s.learning
		s.mu.Unlock()
	} else {
		s.mu.Lock()
		pendingDeletes := len(s.learningDeletes)
		s.learningDeletes = nil
		s.learningUnavailable = true
		s.mu.Unlock()
		if pendingDeletes > 0 {
			s.setLearningWarning(
				"Query preferences could not be cleared because storage does not support learning.", nil)
		}
	}
	var preferences *Preferences
	if storeWithPreferences, ok := store.(preferenceStore); ok {
		s.mu.Lock()
		s.preferencesLoading = true
		s.mu.Unlock()
		preferencesReady := make(chan struct{})
		preferences = newPreferences(storeWithPreferences, func() {
			<-preferencesReady
			snapshot := preferences.Snapshot()
			s.preferencesView.Store(snapshot)
			s.mu.Lock()
			if snapshot.Known() || snapshot.Err() != nil {
				s.preferencesLoading = false
			}
			if snapshot.Operation().Err != nil {
				s.preferenceWarning = "Favorites could not be saved. Check the state database and try again. " +
					snapshot.Operation().Err.Error()
			} else if snapshot.Err() != nil {
				s.preferenceWarning = "Favorites could not be loaded. Check the state database and restart runix. " +
					snapshot.Err().Error()
			} else {
				s.preferenceWarning = ""
			}
			if aliasWarning := aliasPreferenceWarning(snapshot.Aliases()); aliasWarning != "" {
				if s.preferenceWarning != "" {
					s.preferenceWarning += " "
				}
				s.preferenceWarning += aliasWarning
			}
			s.publishLocked()
			cb := s.changed
			s.mu.Unlock()
			if cb != nil {
				cb()
			}
		})
		s.mu.Lock()
		if !s.closed {
			s.preferences = preferences
		}
		s.mu.Unlock()
		close(preferencesReady)
	}
	defer func() {
		if learning != nil {
			closeLearning(learning)
		}
		if preferences != nil {
			if closeErr := preferences.Close(context.Background()); closeErr != nil {
				<-preferences.done
			}
		}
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
		_, s.rankingSupported = store.(rankingResetStore)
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
	select {
	case <-s.done:
	case <-timer.C:
		s.setWarning("Launch statistics could not be fully saved during shutdown. Some statistics remain unsaved.",
			context.DeadlineExceeded)
		s.cancel()
		<-s.done
	}
}
