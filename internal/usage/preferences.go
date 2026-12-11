package usage

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"

	"runix/internal/launchable"
)

var (
	ErrPreferencesUnknown = errors.New("favorites are not loaded; check storage and restart runix")
	ErrPreferencesBusy    = errors.New("a preference change is still pending")
	ErrPreferencesRetired = errors.New("this command's preferences have been retired")
)

// FavoriteOperation identifies one accepted request even after failure or shutdown.
// A failed or canceled operation is not replayed automatically.
type FavoriteOperation struct {
	ID       uint64
	Identity launchable.Identity
	Pinned   bool
	Pending  bool
	Err      error
}

// PreferenceSnapshot exposes committed favorites and aliases without mutable collection access.
type PreferenceSnapshot struct {
	order     []launchable.Identity
	pinned    map[launchable.Identity]struct{}
	known     bool
	err       error
	operation FavoriteOperation
	aliases   *AliasSnapshot
}

func (s *PreferenceSnapshot) Known() bool                  { return s.known }
func (s *PreferenceSnapshot) Err() error                   { return s.err }
func (s *PreferenceSnapshot) Len() int                     { return len(s.order) }
func (s *PreferenceSnapshot) At(i int) launchable.Identity { return s.order[i] }
func (s *PreferenceSnapshot) Operation() FavoriteOperation { return s.operation }

func (s *PreferenceSnapshot) Contains(id launchable.Identity) bool {
	_, exists := s.pinned[id]
	return exists
}

func (s *PreferenceSnapshot) setOrder(order []launchable.Identity) {
	s.order = order
	s.pinned = make(map[launchable.Identity]struct{}, len(order))
	for _, id := range order {
		s.pinned[id] = struct{}{}
	}
}

// PreferenceStorage is the durable backend borrowed by the preference worker.
type PreferenceStorage interface {
	LoadFavorites(context.Context) ([]launchable.Identity, error)
	SetFavorite(context.Context, launchable.Identity, bool) ([]launchable.Identity, error)
	aliasStore
}

type preferenceRequest struct {
	favorite   FavoriteOperation
	alias      AliasOperation
	isAlias    bool
	retirement *preferenceRetirement
}

type preferenceRetirement struct {
	ctx     context.Context
	id      launchable.Identity
	commit  func() (bool, error)
	started chan struct{}
	result  chan retirementResult
}

type retirementResult struct {
	committed bool
	err       error
}

// Preferences borrows its storage; it never opens or closes the database.
// Stop and join this worker before closing the borrowed storage. Callbacks run outside locks
// on the publishing goroutine and must not block or call Close.
type Preferences struct {
	mu       sync.Mutex
	view     atomic.Pointer[PreferenceSnapshot]
	queue    chan preferenceRequest
	refresh  chan struct{}
	done     chan struct{}
	cancel   context.CancelFunc
	closed   bool
	retiring bool
	retired  map[launchable.Identity]struct{}
	nextID   uint64
	changed  func()
}

// NewPreferences loads saved pins in background. At most one mutation may be pending.
// A failed initial load leaves mutations disabled without affecting other Store consumers.
func NewPreferences(store PreferenceStorage, changed func()) *Preferences {
	return newPreferences(store, changed)
}

func newPreferences(store PreferenceStorage, changed func()) *Preferences {
	root, cancel := context.WithCancel(context.Background())
	p := &Preferences{
		queue: make(chan preferenceRequest, 1), done: make(chan struct{}), cancel: cancel, changed: changed,
		refresh: make(chan struct{}, 1),
	}
	p.view.Store(&PreferenceSnapshot{})
	go p.run(root, store)
	return p
}

func (p *Preferences) Snapshot() *PreferenceSnapshot { return p.view.Load() }

// Retire serializes command removal after accepted preference writes and their publication.
func (p *Preferences) Retire(ctx context.Context, id launchable.Identity,
	commit func() (bool, error),
) (bool, error) {
	if !validIdentity(id) || commit == nil {
		return false, errors.New("preference retirement needs an identity and commit operation")
	}
	request := preferenceRequest{retirement: &preferenceRetirement{
		ctx: ctx, id: id, commit: commit, started: make(chan struct{}),
		result: make(chan retirementResult, 1),
	}}
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return false, ErrClosed
	}
	if p.retiring {
		p.mu.Unlock()
		return false, ErrPreferencesBusy
	}
	if p.retired != nil {
		if _, ok := p.retired[id]; ok {
			p.mu.Unlock()
			return false, ErrPreferencesRetired
		}
	}
	p.retiring = true
	p.queue <- request
	p.mu.Unlock()
	select {
	case result := <-request.retirement.result:
		return result.committed, result.err
	case <-ctx.Done():
		select {
		case <-request.retirement.started:
			result := <-request.retirement.result
			return result.committed, result.err
		default:
			return false, ctx.Err()
		}
	}
}

// Set accepts a captured full identity and returns its operation ID, not a durability claim.
// Unknown initial state and duplicate/conflicting pending requests are rejected synchronously.
func (p *Preferences) Set(id launchable.Identity, pinned bool) (uint64, error) {
	p.mu.Lock()
	current := p.view.Load()
	var err error
	switch {
	case p.closed:
		err = ErrClosed
	case p.retiring:
		err = ErrPreferencesBusy
	case p.retiredIdentityLocked(id):
		err = ErrPreferencesRetired
	case !current.known:
		err = ErrPreferencesUnknown
	case current.operation.Pending || current.Aliases().Operation().Pending:
		err = ErrPreferencesBusy
	case !validIdentity(id):
		err = errors.New("favorites need a provider and a nonempty item ID")
	}
	if err != nil {
		p.mu.Unlock()
		return 0, err
	}
	p.nextID++
	op := FavoriteOperation{ID: p.nextID, Identity: id, Pinned: pinned, Pending: true}
	next := *current
	next.operation = op
	p.view.Store(&next)
	p.queue <- preferenceRequest{favorite: op}
	p.mu.Unlock()
	p.notify()
	return op.ID, nil
}

func (p *Preferences) notify() {
	if p.changed != nil {
		p.changed()
	}
}

func (p *Preferences) run(root context.Context, store PreferenceStorage) {
	defer close(p.done)
	defer p.cancel()
	ctx, cancel := context.WithTimeout(root, operationTimeout)
	order, err := store.LoadFavorites(ctx)
	cancel()
	p.mu.Lock()
	initial := &PreferenceSnapshot{known: err == nil, err: err}
	if err == nil {
		initial.setOrder(order)
	}
	p.view.Store(initial)
	p.mu.Unlock()
	p.notify()
	p.loadAliases(root, store)
	for {
		select {
		case request := <-p.queue:
			if request.retirement != nil {
				p.retire(root, store, request.retirement)
			} else {
				p.apply(root, store, request)
			}
		case <-p.refresh:
			p.reload(root, store)
		case <-root.Done():
			// Accepted queued requests retain their operation identity through shutdown.
			select {
			case request := <-p.queue:
				if request.retirement != nil {
					p.retire(root, store, request.retirement)
				} else {
					p.failRequest(request, root.Err())
				}
			default:
			}
			return
		}
	}
}

func (p *Preferences) retiredIdentityLocked(id launchable.Identity) bool {
	_, retired := p.retired[id]
	return retired
}

func (p *Preferences) retire(root context.Context, store PreferenceStorage, retirement *preferenceRetirement) {
	result := retirementResult{}
	if err := retirement.ctx.Err(); err != nil {
		result.err = err
	} else if err := root.Err(); err != nil {
		result.err = err
	} else {
		close(retirement.started)
		result.committed, result.err = retirement.commit()
	}
	if result.committed {
		ctx, cancel := context.WithTimeout(root, operationTimeout)
		order, favoritesErr := store.LoadFavorites(ctx)
		aliases, aliasesErr := store.LoadAliases(ctx)
		cancel()
		p.mu.Lock()
		next := *p.view.Load()
		if favoritesErr == nil {
			next.setOrder(order)
			next.err = nil
		} else {
			next.err = favoritesErr
		}
		aliasSnapshot := *next.Aliases()
		if aliasesErr == nil {
			aliasSnapshot.setRecords(aliases)
			aliasSnapshot.err = nil
		} else {
			aliasSnapshot.err = aliasesErr
		}
		next.aliases = &aliasSnapshot
		p.view.Store(&next)
		if p.retired == nil {
			p.retired = make(map[launchable.Identity]struct{})
		}
		p.retired[retirement.id] = struct{}{}
		p.retiring = false
		p.mu.Unlock()
		p.notify()
	} else {
		p.mu.Lock()
		p.retiring = false
		p.mu.Unlock()
	}
	retirement.result <- result
}

func (p *Preferences) finish(op FavoriteOperation, order []launchable.Identity, err error) {
	p.mu.Lock()
	next := *p.view.Load()
	if err == nil {
		next.setOrder(order)
	}
	op.Pending = false
	op.Err = err
	next.operation = op
	next.err = err
	p.view.Store(&next)
	p.mu.Unlock()
	p.notify()
}

// Close rejects new requests and cancels outstanding work without replaying it.
// A commit that wins the cancellation race is published as committed. If waiting
// times out, call Close again to join before closing the borrowed DATA owner.
func (p *Preferences) Close(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	p.mu.Lock()
	p.closed = true
	p.cancel()
	p.mu.Unlock()
	select {
	case <-p.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
