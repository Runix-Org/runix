package shortcuts

import (
	"context"
	"database/sql"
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
	mu                sync.Mutex
	dataErr           error
	browsers          *desktop.Browsers
	defaultBrowser    func() string
	deleted           func(launchable.Identity)
	store             *Store
	data              *datadb.Store
	publish           func(launchable.ProviderUpdate)
	current           map[string]Shortcut
	groups            []Group
	groupGeneration   uint64
	groupKey          []Group
	snapshotObservers map[uint64]chan SnapshotUpdate
	groupObservers    map[uint64]chan GroupCommands
	snapshotErr       error
	nextObserver      uint64
	generation        uint64
	started, closed   bool
	ctx               context.Context
	cancel            context.CancelFunc
	workers           sync.WaitGroup
	closeOnce         sync.Once
}

// NewProvider captures a committed-deletion callback. It must not block or call back into the provider.
// The callback runs only after a successful content delete; cleanup failures cannot undo that commit.
func NewProvider(
	data *datadb.Store, dataErr error, browsers *desktop.Browsers,
	defaultBrowser func() string, deleted func(launchable.Identity),
) *Provider {
	return &Provider{
		data: data, dataErr: dataErr, browsers: browsers, defaultBrowser: defaultBrowser, deleted: deleted,
		snapshotObservers: make(map[uint64]chan SnapshotUpdate),
		groupObservers:    make(map[uint64]chan GroupCommands),
	}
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
	if p.closed {
		return
	}
	if err != nil {
		if p.ctx.Err() == nil {
			p.snapshotErr = err
			p.publishSnapshotsLocked(SnapshotUpdate{Err: err})
			p.publishLocked([]launchable.Diagnostic{{Code: "start", Message: err.Error()}})
		}
		return
	}
	p.store = store
	p.snapshotErr = nil
	p.replaceLocked(snapshot)
	p.publishSnapshotsLocked(SnapshotUpdate{Snapshot: snapshot, Ready: true})
	p.publishGroupCommandsLocked()
	p.publishLocked(nil)
}

func (p *Provider) replaceLocked(snapshot Snapshot) {
	p.groups = snapshot.Groups
	p.current = make(map[string]Shortcut, len(snapshot.Shortcuts))
	for _, item := range snapshot.Shortcuts {
		p.current[item.ID] = item
	}
}

// publishLocked serializes source replacement and delivery, including initial loading.
func (p *Provider) publishLocked(diagnostics []launchable.Diagnostic) {
	projected := make([]launchable.Item, 0, len(p.current))
	for _, item := range p.current {
		fields := []search.Field{
			{Kind: search.FieldName, Value: item.Name},
			{Kind: search.FieldComment, Value: item.Description},
		}
		var group Group
		for _, candidate := range p.groups {
			if candidate.ID == item.GroupID {
				group = candidate
				break
			}
		}
		projected = append(projected, launchable.Item{
			ID: item.ID, Title: item.Name, Subtitle: item.Description,
			IconName: "runix-shortcut", Type: "Shortcut", PrimaryAction: "Open Shortcut", Fields: fields,
			GroupID: item.GroupID, HideInRoot: !group.ShowInRoot, HideInSearch: !group.IncludeInSearch,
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
	p.replaceLocked(snapshot)
	if operation == deleteMutation {
		// Permanent shortcut deletion alone requests STATE preference cleanup.
		if p.deleted != nil {
			p.deleted(launchable.Identity{ProviderID: p.ID(), ItemID: item.ID})
		}
	}
	p.publishSnapshotsLocked(SnapshotUpdate{Snapshot: snapshot, Ready: true})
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

func cloneSnapshot(snapshot Snapshot) Snapshot {
	return Snapshot{Groups: slices.Clone(snapshot.Groups), Shortcuts: slices.Clone(snapshot.Shortcuts)}
}

// SubscribeSnapshots observes coherent committed group and shortcut state.
// The first update reports loading, success, or initial-load failure.
func (p *Provider) SubscribeSnapshots() (<-chan SnapshotUpdate, func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.nextObserver++
	id := p.nextObserver
	updates := make(chan SnapshotUpdate, 1)
	p.snapshotObservers[id] = updates
	p.publishSnapshotToObserverLocked(updates)
	var once sync.Once
	return updates, func() {
		once.Do(func() {
			p.mu.Lock()
			delete(p.snapshotObservers, id)
			close(updates)
			p.mu.Unlock()
		})
	}
}

func (p *Provider) publishSnapshotToObserverLocked(observer chan SnapshotUpdate) {
	observer <- p.currentSnapshotUpdateLocked()
}

func (p *Provider) currentSnapshotUpdateLocked() SnapshotUpdate {
	if p.store == nil {
		if p.snapshotErr != nil {
			return SnapshotUpdate{Err: p.snapshotErr}
		}
		return SnapshotUpdate{}
	}
	return SnapshotUpdate{Snapshot: p.snapshotLocked(), Ready: true}
}

func (p *Provider) sendSnapshotUpdate(observer chan SnapshotUpdate, update SnapshotUpdate) {
	update.Snapshot = cloneSnapshot(update.Snapshot)
	select {
	case observer <- update:
	default:
		select {
		case <-observer:
		default:
		}
		observer <- update
	}
}

func (p *Provider) snapshotLocked() Snapshot {
	snapshot := Snapshot{Groups: slices.Clone(p.groups), Shortcuts: make([]Shortcut, 0, len(p.current))}
	for _, item := range p.current {
		snapshot.Shortcuts = append(snapshot.Shortcuts, item)
	}
	return snapshot
}

func (p *Provider) publishSnapshotsLocked(update SnapshotUpdate) {
	for _, observer := range p.snapshotObservers {
		p.sendSnapshotUpdate(observer, update)
	}
}

// SubscribeGroupCommands observes committed group commands without exposing provider-owned memory.
// The first update arrives only after a coherent initial DATA snapshot has loaded.
func (p *Provider) SubscribeGroupCommands() (<-chan GroupCommands, func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.nextObserver++
	id := p.nextObserver
	updates := make(chan GroupCommands, 1)
	p.groupObservers[id] = updates
	if p.store != nil {
		updates <- GroupCommands{Generation: p.groupGeneration, Groups: slices.Clone(p.groups)}
	}
	var once sync.Once
	return updates, func() {
		once.Do(func() {
			p.mu.Lock()
			delete(p.groupObservers, id)
			close(updates)
			p.mu.Unlock()
		})
	}
}

func (p *Provider) publishGroupCommandsLocked() {
	groups := slices.Clone(p.groups)
	slices.SortFunc(groups, func(a, b Group) int { return strings.Compare(a.ID, b.ID) })
	if slices.EqualFunc(groups, p.groupKey, func(a, b Group) bool {
		return a.ID == b.ID && a.Name == b.Name && a.Icon == b.Icon
	}) {
		return
	}
	p.groupKey = groups
	p.groupGeneration++
	update := GroupCommands{Generation: p.groupGeneration, Groups: slices.Clone(groups)}
	for _, observer := range p.groupObservers {
		select {
		case observer <- GroupCommands{Generation: update.Generation, Groups: slices.Clone(update.Groups)}:
		default:
			select {
			case <-observer:
			default:
			}
			observer <- GroupCommands{Generation: update.Generation, Groups: slices.Clone(update.Groups)}
		}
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
	general Group, hook func(context.Context, *sql.Tx) error,
) (Group, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return Group{}, ErrClosed
	}
	if p.store == nil {
		return Group{}, ErrUnavailable
	}
	result, snapshot, err := p.store.mutateGroupSnapshot(ctx, operation, group, members, general, hook)
	if err != nil {
		return Group{}, err
	}
	p.replaceLocked(snapshot)
	if operation == deleteGroup && p.deleted != nil {
		p.deleted(launchable.Identity{ProviderID: "runix", ItemID: GroupCommandID(group.ID)})
	}
	p.publishSnapshotsLocked(SnapshotUpdate{Snapshot: snapshot, Ready: true})
	p.publishGroupCommandsLocked()
	p.publishLocked(nil)
	return result, nil
}

func (p *Provider) CreateGroup(ctx context.Context, group Group) (Group, error) {
	return p.mutateGroup(ctx, createGroup, group, nil, Group{}, nil)
}

func (p *Provider) UpdateGroup(ctx context.Context, group Group) (Group, error) {
	return p.mutateGroup(ctx, updateGroup, group, nil, Group{}, nil)
}

func (p *Provider) DeleteGroupAndMove(
	ctx context.Context, capture GroupCapture, hook func(context.Context, *sql.Tx) error,
) error {
	_, err := p.mutateGroup(ctx, deleteGroup, capture.Group, capture.Members, capture.General, hook)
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
