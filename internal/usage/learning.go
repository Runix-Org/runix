package usage

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"runix/internal/launchable"
	"runix/internal/querykey"
)

const learningQueueSize = 32

var (
	ErrLearningUnknown = errors.New("query preferences are not loaded; check storage and restart runix")
	ErrLearningBusy    = errors.New("a query preference change is still pending")
)

type QueryOperation struct {
	ID        uint64
	Identity  launchable.Identity
	Selection QuerySelection
	Pending   bool
	Err       error
}

type LearningSnapshot struct {
	preferences *QueryPreferences
	known       bool
	err         error
	loadErr     error
	writeErr    error
	operation   QueryOperation
	revision    uint64
}

func (s *LearningSnapshot) Known() bool { return s.known }
func (s *LearningSnapshot) Err() error  { return s.err }
func (s *LearningSnapshot) Len() int    { return s.preferences.Len() }
func (s *LearningSnapshot) Lookup(key querykey.Key, id launchable.Identity) (QueryPreference, bool) {
	return s.preferences.Lookup(key, id)
}
func (s *LearningSnapshot) Operation() QueryOperation { return s.operation }

// Revision advances only when a new committed preference collection is published.
func (s *LearningSnapshot) Revision() uint64 { return s.revision }

type learningStore interface {
	LoadQueryPreferences(context.Context, int64) (*QueryPreferences, error)
	SelectQueryPreference(context.Context, QuerySelection) (*QueryPreferences, error)
	DeleteQueryPreferences(context.Context, launchable.Identity) (*QueryPreferences, error)
	ClearQueryPreferences(context.Context) (*QueryPreferences, error)
	rankingResetStore
}

type learningRequest struct {
	operation QueryOperation
	kind      learningRequestKind
	work      func(context.Context, learningStore) (*QueryPreferences, error)
	done      func(error)
}

type learningRequestKind uint8

const (
	learningSelect learningRequestKind = iota
	learningDelete
	learningClear
	learningReset
)

// Learning borrows the state Store. Close and join it before closing that Store.
// A bounded request queue accepts deletion while startup is loading, but selection
// requires a known snapshot so a failed load cannot silently overwrite saved state.
type Learning struct {
	mu      sync.Mutex
	view    atomic.Pointer[LearningSnapshot]
	queue   chan learningRequest
	done    chan struct{}
	cancel  context.CancelFunc
	closed  bool
	nextID  uint64
	changed func()
}

func NewLearning(store *Store, changed func()) *Learning { return newLearning(store, changed) }

func newLearning(store learningStore, changed func()) *Learning {
	root, cancel := context.WithCancel(context.Background())
	l := &Learning{
		queue: make(chan learningRequest, learningQueueSize), done: make(chan struct{}),
		cancel: cancel, changed: changed,
	}
	l.view.Store(&LearningSnapshot{preferences: &QueryPreferences{}})
	go l.run(root, store)
	return l
}

func (l *Learning) Snapshot() *LearningSnapshot { return l.view.Load() }

func (l *Learning) Select(selection QuerySelection) (uint64, error) {
	return l.admit(learningSelect, QueryOperation{Selection: selection, Identity: selection.Identity})
}

func (l *Learning) Delete(id launchable.Identity) (uint64, error) {
	return l.admit(learningDelete, QueryOperation{Identity: id})
}

func (l *Learning) deleteWithID(operationID uint64, id launchable.Identity) (uint64, error) {
	return l.admit(learningDelete, QueryOperation{ID: operationID, Identity: id})
}

func (l *Learning) Clear() (uint64, error) { return l.admit(learningClear, QueryOperation{}) }

func (l *Learning) admit(kind learningRequestKind, op QueryOperation) (uint64, error) {
	return l.admitWork(kind, op, nil, nil)
}

func (l *Learning) admitWork(kind learningRequestKind, op QueryOperation,
	work func(context.Context, learningStore) (*QueryPreferences, error), done func(error),
) (uint64, error) {
	l.mu.Lock()
	current := l.view.Load()
	var err error
	switch {
	case l.closed:
		err = ErrClosed
	case kind == learningSelect && !current.known:
		err = ErrLearningUnknown
	case len(l.queue) == cap(l.queue):
		err = ErrLearningBusy
	case kind != learningClear && kind != learningReset && !validIdentity(op.Identity):
		err = errors.New("query preferences need a provider and a nonempty item ID")
	case kind == learningSelect && !op.Selection.Key.Valid():
		err = errors.New("query preference selection is invalid")
	}
	if err != nil {
		l.mu.Unlock()
		return 0, err
	}
	if op.ID == 0 {
		if l.nextID == ^uint64(0) {
			err = ErrLearningBusy
		} else {
			l.nextID++
			op.ID = l.nextID
		}
	} else if op.ID > l.nextID {
		l.nextID = op.ID
	}
	if err != nil {
		l.mu.Unlock()
		return 0, err
	}

	op.Pending = true
	next := *current
	next.operation = op
	l.view.Store(&next)
	l.queue <- learningRequest{operation: op, kind: kind, work: work, done: done}
	l.mu.Unlock()
	l.notify()
	return op.ID, nil
}

func (l *Learning) notify() {
	if l.changed != nil {
		l.changed()
	}
}

func (l *Learning) run(root context.Context, store learningStore) {
	defer close(l.done)
	defer l.cancel()
	ctx, cancel := context.WithTimeout(root, operationTimeout)
	preferences, err := store.LoadQueryPreferences(ctx, time.Now().UnixMilli())
	cancel()
	if preferences == nil {
		preferences = &QueryPreferences{}
	}
	l.mu.Lock()
	initial := *l.view.Load()
	initial.preferences, initial.known, initial.err, initial.loadErr = preferences, err == nil, err, err
	if err == nil {
		initial.revision++
	}
	l.view.Store(&initial)
	l.mu.Unlock()
	l.notify()
	for {
		select {
		case request := <-l.queue:
			l.apply(root, store, request)
		case <-root.Done():
			for {
				select {
				case request := <-l.queue:
					l.finish(request.operation, nil, root.Err(), request.kind == learningReset)
					if request.done != nil {
						request.done(root.Err())
					}
				default:
					return
				}
			}
		}
	}
}

func (l *Learning) apply(root context.Context, store learningStore, request learningRequest) {
	ctx, cancel := context.WithTimeout(root, operationTimeout)
	var preferences *QueryPreferences
	var err error
	if request.work != nil {
		preferences, err = request.work(ctx, store)
	} else {
		switch request.kind {
		case learningSelect:
			preferences, err = store.SelectQueryPreference(ctx, request.operation.Selection)
		case learningDelete:
			preferences, err = store.DeleteQueryPreferences(ctx, request.operation.Identity)
		case learningClear:
			preferences, err = store.ClearQueryPreferences(ctx)
		}
	}
	cancel()
	l.finish(request.operation, preferences, err, request.kind == learningReset)
	if request.done != nil {
		request.done(err)
	}
}

func (l *Learning) finish(op QueryOperation, preferences *QueryPreferences, err error, rankingReset bool) {
	l.mu.Lock()
	next := *l.view.Load()
	if err == nil && preferences != nil {
		next.preferences = preferences
		next.known = true
		next.revision++
	}
	// Reset failures have their own operation feedback; do not misreport a failed selection.
	if !rankingReset || err == nil {
		next.err, next.writeErr = err, err
	}
	if err == nil && preferences != nil {
		next.loadErr = nil
	}
	if next.operation.ID == op.ID {
		op.Pending, op.Err = false, err
		next.operation = op
	}
	l.view.Store(&next)
	l.mu.Unlock()
	l.notify()
}

// Close cancels outstanding work and joins the worker. A committed Store operation
// that wins a cancellation race is published with its committed snapshot.
func (l *Learning) Close(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	l.mu.Lock()
	l.closed = true
	l.cancel()
	l.mu.Unlock()
	select {
	case <-l.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
