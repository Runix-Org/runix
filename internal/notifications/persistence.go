package notifications

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"
)

const (
	persistenceQueueLimit  = 256
	defaultShutdownTimeout = 2 * time.Second
)

type persistWork struct {
	id            uint64
	entry         PersistentEntry
	delete, clear bool
	mutation      *Mutation
	release       []uint64
	ack           chan error
}
type persistenceState struct {
	repo                 Repository
	base, counter        uint64
	work                 chan persistWork
	loaded, done         chan struct{}
	mu                   sync.Mutex
	err                  error
	unsaved, closed      bool
	clearBeforeLoad      bool
	suppressedBeforeLoad map[uint64]struct{}
	ctx                  context.Context
	cancel               context.CancelFunc
}

// NewPersistent reserves an exclusive ID namespace before returning. openErr is
// supplied by composition when opening storage failed; notifications remain usable.
func NewPersistent(repo Repository, openErr error) *Service {
	s := New()
	if openErr != nil {
		s.setPersistenceFailure(openErr)
		return s
	}
	if repo == nil {
		s.setPersistenceFailure(errors.New("notification storage is unavailable"))
		return s
	}
	base, err := repo.Reserve(context.Background())
	if err != nil {
		s.setPersistenceFailure(err)
		return s
	}
	ctx, cancel := context.WithCancel(context.Background())
	p := &persistenceState{
		repo: repo, base: base,
		work:   make(chan persistWork, persistenceQueueLimit),
		loaded: make(chan struct{}), done: make(chan struct{}), ctx: ctx, cancel: cancel,
	}
	s.persistence = p
	go s.persistenceLoop(p)
	return s
}

func (s *Service) setPersistenceFailure(err error) {
	if err == nil {
		return
	}
	fmt.Fprintf(os.Stderr, "notification history is unsaved: %s\n", safeError(err))
	s.unsaved.Store(true)
	s.unsavedWarning()
}

func safeError(err error) string {
	text := strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return ' '
		}
		return r
	}, err.Error())
	if len(text) > 240 {
		text = text[:240]
	}
	return text
}

func (s *Service) unsavedWarning() {
	_, _ = s.Create(Message{
		Source: "notifications", Severity: Warning, Title: "Notification history is unavailable",
		Message: "Notification history is available only for this session.", Persistence: Session,
	})
}

func (s *Service) WaitLoaded(ctx context.Context) error {
	p := s.persistence
	if p == nil {
		if s.Unsaved() {
			return errors.New("notification history is unsaved")
		}
		return nil
	}
	select {
	case <-p.loaded:
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Service) Flush(ctx context.Context) error {
	p := s.persistence
	if p == nil {
		if s.Unsaved() {
			return errors.New("notification history is unsaved")
		}
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ack := make(chan error, 1)
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return errors.New("notification persistence is shut down")
	}
	select {
	case p.work <- persistWork{ack: ack}:
		p.mu.Unlock()
	case <-ctx.Done():
		p.mu.Unlock()
		return ctx.Err()
	default:
		p.mu.Unlock()
		err := errors.New("notification history writer queue is full")
		s.persistenceError(err)
		return err
	}
	select {
	case err := <-ack:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Service) persistMutation(ctx context.Context, mutation Mutation) error {
	p := s.persistence
	if err := ctx.Err(); err != nil {
		return err
	}
	ack := make(chan error, 1)
	p.mu.Lock()
	if err := ctx.Err(); err != nil {
		p.mu.Unlock()
		return err
	}
	if p.closed {
		p.mu.Unlock()
		return errors.New("notification persistence is shut down")
	}
	mutation.Delete = append([]uint64(nil), mutation.Delete...)
	select {
	case p.work <- persistWork{mutation: &mutation, ack: ack}:
		p.mu.Unlock()
	case <-ctx.Done():
		p.mu.Unlock()
		return ctx.Err()
	default:
		p.mu.Unlock()
		return errors.New("notification history writer queue is full")
	}
	return <-ack
}

func (s *Service) releaseDeleted(ids []uint64) {
	p := s.persistence
	if p == nil || len(ids) == 0 {
		return
	}
	for {
		p.mu.Lock()
		if p.closed {
			p.mu.Unlock()
			return
		}
		select {
		case p.work <- persistWork{release: ids}:
			p.mu.Unlock()
			return
		default:
			p.mu.Unlock()
			select {
			case <-p.done:
				return
			case <-time.After(time.Millisecond):
			}
		}
	}
}

// Shutdown drains for up to two seconds, then cancels and joins the writer for
// up to two more seconds so the repository is not used after this method returns.
// A caller deadline may shorten the drain period.
func (s *Service) Shutdown(ctx context.Context) error {
	p := s.persistence
	s.Close()
	if p == nil {
		return nil
	}
	p.mu.Lock()
	if !p.closed {
		p.closed = true
		close(p.work)
	}
	p.mu.Unlock()
	if ctx == nil {
		ctx = context.Background()
	}
	bounded, cancel := context.WithTimeout(ctx, defaultShutdownTimeout)
	defer cancel()
	select {
	case <-p.done:
		p.mu.Lock()
		err := p.err
		p.mu.Unlock()
		return err
	case <-bounded.Done():
		p.cancel()
		joinCtx, joinCancel := context.WithTimeout(context.Background(), defaultShutdownTimeout)
		defer joinCancel()
		select {
		case <-p.done:
			return bounded.Err()
		case <-joinCtx.Done():
			return fmt.Errorf("notification writer did not stop: %w", joinCtx.Err())
		}
	}
}

func (s *Service) persistenceLoop(p *persistenceState) {
	defer close(p.done)
	entries, err := p.repo.LoadNotifications(p.ctx, s.retention())
	if err != nil {
		s.persistenceError(err)
	}
	s.mu.Lock()
	p.mu.Lock()
	clearAll := p.clearBeforeLoad
	suppressed := p.suppressedBeforeLoad
	p.mu.Unlock()
	for _, e := range entries {
		if clearAll {
			continue
		}
		if _, skip := suppressed[e.ID]; skip {
			continue
		}
		if e.Persistence != Persistent {
			continue
		}
		if _, exists := s.records[e.ID]; exists {
			continue
		}
		actions := make([]Action, 0, len(e.Actions))
		unavailable := e.ActionUnavailable != "" || e.Severity == Progress
		for _, action := range e.Actions {
			if action.Kind == "settings" && validAction(action) {
				action.Busy = false
				actions = append(actions, action)
			} else {
				unavailable = true
			}
		}
		r := &record{
			entry: Entry{
				ID: e.ID, Source: e.Source, Severity: e.Severity, Title: e.Title, Message: e.Message,
				Details: e.Details, Code: e.Code, Group: e.Group, Persistence: e.Persistence, Scope: e.Scope,
				Progress: cloneProgress(e.Progress), Duration: e.Duration, Manual: e.Manual, Count: e.Count,
				CreatedAt: e.CreatedAt, UpdatedAt: e.UpdatedAt, CompletedAt: e.CompletedAt, Read: e.Read,
				ActionRevision: 1, Actions: actions,
			},
			retained: true, operation: e.Severity == Progress, restored: e.Severity == Progress,
		}
		if unavailable {
			r.entry.ActionUnavailable = e.ActionUnavailable
			if r.entry.ActionUnavailable == "" {
				r.entry.ActionUnavailable = "This action is no longer available."
			}
		}
		s.records[e.ID] = r
		s.history = append(s.history, e.ID)
	}
	s.mu.Unlock()
	p.mu.Lock()
	p.err = err
	p.mu.Unlock()
	close(p.loaded)
	s.signal()

	deleted := make(map[uint64]struct{})
	pending := make(map[uint64]persistWork)
	order := make([]uint64, 0, persistenceQueueLimit)
	// apply reports and stores failures itself; its result is needed only by flush acknowledgements.
	apply := func() error {
		if len(order) == 0 {
			p.mu.Lock()
			err := p.err
			p.mu.Unlock()
			return err
		}
		mutation := Mutation{Upserts: make([]PersistentEntry, 0, len(pending))}
		for _, id := range order {
			w := pending[id]
			if w.clear {
				mutation.Clear = true
			}
			if w.delete {
				mutation.Delete = append(mutation.Delete, id)
			}
			if w.entry.ID != 0 {
				mutation.Upserts = append(mutation.Upserts, w.entry)
			}
		}
		err := p.repo.Apply(p.ctx, mutation, s.retention())
		clear(pending)
		order = order[:0]
		if err != nil {
			s.persistenceError(err)
		}
		if err == nil {
			p.mu.Lock()
			err = p.err
			p.mu.Unlock()
		}
		return err
	}
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case w, ok := <-p.work:
			if !ok {
				_ = apply()
				return
			}
			if w.mutation != nil {
				_ = apply()
				err := p.repo.Apply(p.ctx, *w.mutation, s.retention())
				if err != nil {
					s.persistenceError(err)
				} else {
					for _, id := range w.mutation.Delete {
						deleted[id] = struct{}{}
					}
				}
				w.ack <- err
				continue
			}
			if w.ack != nil {
				w.ack <- apply()
				continue
			}
			if w.release != nil {
				for _, id := range w.release {
					delete(deleted, id)
				}
				continue
			}
			if w.clear {
				clear(pending)
				order = order[:0]
				order = append(order, 0)
				pending[0] = w
				continue
			}
			if _, removed := deleted[w.id]; removed {
				continue
			}
			if _, exists := pending[w.id]; !exists {
				order = append(order, w.id)
			}
			pending[w.id] = w
			if len(order) >= persistenceQueueLimit/2 {
				_ = apply()
			}
		case <-ticker.C:
			_ = apply()
		}
	}
}

func (s *Service) persistenceError(err error) {
	p := s.persistence
	if p == nil {
		return
	}
	p.mu.Lock()
	first := !p.unsaved
	p.unsaved = true
	p.err = err
	p.mu.Unlock()
	if first {
		fmt.Fprintf(os.Stderr, "notification history is unsaved: %s\n", safeError(err))
		s.unsaved.Store(true)
		go s.unsavedWarning()
	}
}

func (s *Service) retention() Retention {
	return Retention{Now: s.options.Now(), Age: s.options.HistoryAge, Limit: s.options.HistoryLimit}
}

func (s *Service) persistEntry(r *record) {
	if s.persistence == nil || !r.retained {
		return
	}
	e, ok := r.entry.PersistentProjection()
	if ok {
		s.enqueue(persistWork{id: e.ID, entry: e})
	}
}

func (s *Service) persistDelete(id uint64) {
	p := s.persistence
	if p == nil {
		return
	}
	p.mu.Lock()
	if !channelClosed(p.loaded) {
		if p.suppressedBeforeLoad == nil {
			p.suppressedBeforeLoad = make(map[uint64]struct{})
		}
		p.suppressedBeforeLoad[id] = struct{}{}
	}
	p.mu.Unlock()
	s.enqueue(persistWork{id: id, delete: true})
}

func (s *Service) persistClear() {
	p := s.persistence
	if p == nil {
		return
	}
	p.mu.Lock()
	if !channelClosed(p.loaded) {
		p.clearBeforeLoad = true
		clear(p.suppressedBeforeLoad)
	}
	p.mu.Unlock()
	s.enqueue(persistWork{clear: true})
}

func channelClosed(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

func (s *Service) enqueue(w persistWork) {
	p := s.persistence
	if p == nil {
		return
	}
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	queued := false
	select {
	case p.work <- w:
		queued = true
	default:
	}
	p.mu.Unlock()
	if !queued {
		s.persistenceError(errors.New("notification history writer queue is full"))
	}
}

func (s *Service) allocateID() (uint64, bool) {
	p := s.persistence
	if p == nil {
		s.nextID++
		return s.nextID, true
	}
	if p.counter >= uint64(1<<32)-1 {
		return 0, false
	}
	p.counter++
	id := p.base + p.counter
	if id < p.base || id > uint64(1<<63-1) {
		return 0, false
	}
	return id, true
}
