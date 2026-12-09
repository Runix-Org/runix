package shortcuts

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"

	"runix/internal/datadb"
	"runix/internal/desktop"
	"runix/internal/launchable"
	"runix/internal/search"
)

type mutation uint8

const (
	createMutation mutation = iota
	updateMutation
	deleteMutation
)

// Provider borrows the shared DATA owner and publishes only committed shortcuts.
// Call mutations off the GUI thread. Publication callbacks must only enqueue updates.
type Provider struct {
	mu              sync.Mutex
	dataErr         error
	browsers        *desktop.Browsers
	defaultBrowser  func() string
	deleted         func(launchable.Identity)
	store           *Store
	data            *datadb.Store
	publish         func(launchable.ProviderUpdate)
	current         map[string]Shortcut
	groups          []Group
	generation      uint64
	started, closed bool
	ctx             context.Context
	cancel          context.CancelFunc
	workers         sync.WaitGroup
	closeOnce       sync.Once
}

// NewProvider captures a committed-deletion callback. It must not block or call back into the provider.
// The callback runs only after a successful content delete; cleanup failures cannot undo that commit.
func NewProvider(
	data *datadb.Store, dataErr error, browsers *desktop.Browsers,
	defaultBrowser func() string, deleted func(launchable.Identity),
) *Provider {
	return &Provider{data: data, dataErr: dataErr, browsers: browsers, defaultBrowser: defaultBrowser, deleted: deleted}
}

func (p *Provider) ID() string { return "shortcut" }

func (p *Provider) Start(ctx context.Context, publish func(launchable.ProviderUpdate)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.started || p.closed {
		return errors.New("shortcut provider is already started or closed")
	}
	p.started = true
	p.publish = publish
	p.ctx, p.cancel = context.WithCancel(ctx)
	p.workers.Add(1)
	go p.loadInitial()
	return nil
}

func (p *Provider) loadInitial() {
	defer p.workers.Done()
	data, err := p.data, p.dataErr
	if data == nil && err == nil {
		err = errors.New("data storage is unavailable; restart runix to retry")
	}
	var store *Store
	if err == nil {
		store = &Store{owner: data}
	}
	var snapshot Snapshot
	if err == nil {
		snapshot, err = store.LoadSnapshot(p.ctx)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || err != nil {
		if !p.closed && p.ctx.Err() == nil {
			p.publishLocked([]launchable.Diagnostic{{Code: "start", Message: err.Error()}})
		}
		return
	}
	p.store = store
	p.replaceLocked(snapshot)
	p.publishLocked(nil)
}

// publishLocked serializes source replacement and delivery, including initial loading.
func (p *Provider) publishLocked(diagnostics []launchable.Diagnostic) {
	projected := make([]launchable.Item, 0, len(p.current))
	for _, item := range p.current {
		fields := []search.Field{
			{Kind: search.FieldName, Value: item.Name},
			{Kind: search.FieldComment, Value: item.Description},
		}
		projected = append(projected, launchable.Item{
			ID: item.ID, Title: item.Name, Subtitle: item.Description,
			IconName: "runix-shortcut", Type: "Shortcut", PrimaryAction: "Open", Fields: fields,
		})
	}
	slices.SortFunc(projected, func(a, b launchable.Item) int { return strings.Compare(a.ID, b.ID) })
	for i := range diagnostics {
		diagnostics[i].ProviderID = p.ID()
	}
	p.generation++
	// IDs originate from the validated store and the unique map keys above.
	snapshot, err := launchable.NewSnapshot(p.generation, projected, diagnostics)
	if err != nil {
		panic(err)
	}
	if p.publish != nil {
		p.publish(launchable.ProviderUpdate{Snapshot: snapshot})
	}
}

func (p *Provider) Execute(ctx context.Context, id string, generation uint64) (launchable.ExecutionResult, error) {
	if err := ctx.Err(); err != nil {
		return launchable.ExecutionResult{}, err
	}
	p.mu.Lock()
	if p.closed || generation != p.generation {
		p.mu.Unlock()
		return launchable.ExecutionResult{}, errors.New("shortcut selection is stale")
	}
	item, ok := p.current[id]
	if !ok {
		p.mu.Unlock()
		return launchable.ExecutionResult{}, errors.New("shortcut is no longer available")
	}
	if p.browsers == nil {
		p.mu.Unlock()
		return launchable.ExecutionResult{}, errors.New("browser catalog is unavailable")
	}
	p.workers.Add(1)
	providerContext := p.ctx
	p.mu.Unlock()
	defer p.workers.Done()
	requestContext, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(providerContext, cancel)
	defer func() { stop(); cancel() }()
	defaultID := ""
	if p.defaultBrowser != nil {
		defaultID = p.defaultBrowser()
	}
	_, err := p.browsers.Open(requestContext, desktop.URLRequest{
		URL: item.URL, BrowserID: item.BrowserID, DefaultBrowserID: defaultID,
		Private: item.Private, Generation: p.browsers.Snapshot().Generation,
	})
	return launchable.ExecutionResult{}, err
}

// Capture returns the owned shortcut represented by the current provider source generation.
// Refuse a busy owner instead of making GUI callers wait for a storage transaction.
func (p *Provider) Capture(id string, generation uint64) (Shortcut, error) {
	if !p.mu.TryLock() {
		return Shortcut{}, errors.New("shortcut storage is busy; try again")
	}
	defer p.mu.Unlock()
	if p.closed || generation != p.generation {
		return Shortcut{}, errors.New("shortcut selection is stale")
	}
	item, ok := p.current[id]
	if !ok {
		return Shortcut{}, errors.New("shortcut is no longer available")
	}
	return item, nil
}

func (p *Provider) mutate(ctx context.Context, operation mutation, item Shortcut) (Shortcut, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return Shortcut{}, ErrClosed
	}
	if p.store == nil {
		return Shortcut{}, ErrUnavailable
	}
	result, snapshot, err := p.store.mutateSnapshot(ctx, operation, item)
	if err != nil {
		return Shortcut{}, err
	}
	if operation == deleteMutation {
		// Permanent shortcut deletion alone requests STATE preference cleanup.
		if p.deleted != nil {
			p.deleted(launchable.Identity{ProviderID: p.ID(), ItemID: item.ID})
		}
	}
	p.replaceLocked(snapshot)
	p.publishLocked(nil)
	return result, nil
}

func (p *Provider) Create(ctx context.Context, item Shortcut) (Shortcut, error) {
	return p.mutate(ctx, createMutation, item)
}

func (p *Provider) Update(ctx context.Context, item Shortcut) (Shortcut, error) {
	return p.mutate(ctx, updateMutation, item)
}

func (p *Provider) Delete(ctx context.Context, id string, revision int64) error {
	_, err := p.mutate(ctx, deleteMutation, Shortcut{ID: id, Revision: revision})
	return err
}

func (p *Provider) replaceLocked(snapshot Snapshot) {
	p.groups = snapshot.Groups
	p.current = make(map[string]Shortcut, len(snapshot.Shortcuts))
	for _, item := range snapshot.Shortcuts {
		p.current[item.ID] = item
	}
}

// CaptureSnapshot returns coherent owned values without reading SQL on the GUI thread.
func (p *Provider) CaptureSnapshot() (Snapshot, error) {
	if !p.mu.TryLock() {
		return Snapshot{}, ErrUnavailable
	}
	defer p.mu.Unlock()
	if p.closed {
		return Snapshot{}, ErrClosed
	}
	if p.store == nil {
		return Snapshot{}, ErrUnavailable
	}
	snapshot := Snapshot{Groups: slices.Clone(p.groups), Shortcuts: make([]Shortcut, 0, len(p.current))}
	for _, item := range p.current {
		snapshot.Shortcuts = append(snapshot.Shortcuts, item)
	}
	return snapshot, nil
}

func (p *Provider) CaptureGroup(id string) (GroupCapture, error) {
	snapshot, err := p.CaptureSnapshot()
	if err != nil {
		return GroupCapture{}, err
	}
	return snapshot.CaptureGroup(id)
}

func (p *Provider) mutateGroup(
	ctx context.Context, operation groupMutation, group Group, members []GroupMember,
) (Group, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return Group{}, ErrClosed
	}
	if p.store == nil {
		return Group{}, ErrUnavailable
	}
	result, snapshot, err := p.store.mutateGroupSnapshot(ctx, operation, group, members)
	if err != nil {
		return Group{}, err
	}
	p.replaceLocked(snapshot)
	p.publishLocked(nil)
	return result, nil
}

func (p *Provider) CreateGroup(ctx context.Context, group Group) (Group, error) {
	return p.mutateGroup(ctx, createGroup, group, nil)
}

func (p *Provider) UpdateGroup(ctx context.Context, group Group) (Group, error) {
	return p.mutateGroup(ctx, updateGroup, group, nil)
}

func (p *Provider) DeleteGroupAndMove(ctx context.Context, capture GroupCapture) error {
	_, err := p.mutateGroup(ctx, deleteGroup, capture.Group, capture.Members)
	return err
}

func (p *Provider) Close() {
	p.closeOnce.Do(func() {
		p.mu.Lock()
		p.closed = true
		if p.cancel != nil {
			p.cancel()
		}
		p.mu.Unlock()
		p.workers.Wait()
	})
}
