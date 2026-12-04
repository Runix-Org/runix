package shortcuts

import (
	"context"
	"errors"
	"fmt"
	"os"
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

// Provider owns the content store and publishes only committed shortcuts.
// Call mutations off the GUI thread. Publication callbacks must only enqueue updates.
type Provider struct {
	mu              sync.Mutex
	env             datadb.Environment
	browsers        *desktop.Browsers
	defaultBrowser  func() string
	deleted         func(launchable.Identity)
	store           *Store
	data            *datadb.Store
	publish         func(launchable.ProviderUpdate)
	current         map[string]Shortcut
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
	env datadb.Environment, browsers *desktop.Browsers, defaultBrowser func() string, deleted func(launchable.Identity),
) *Provider {
	return &Provider{env: env, browsers: browsers, defaultBrowser: defaultBrowser, deleted: deleted}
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
	data, err := datadb.Open(p.ctx, p.env)
	var store *Store
	if err == nil {
		store = &Store{owner: data}
	}
	var items []Shortcut
	if err == nil {
		items, err = store.Load(p.ctx)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || err != nil {
		if data != nil {
			p.closeStore(data)
		}
		if !p.closed && p.ctx.Err() == nil {
			p.publishLocked([]launchable.Diagnostic{{Code: "start", Message: err.Error()}})
		}
		return
	}
	p.store = store
	p.data = data
	p.current = make(map[string]Shortcut, len(items))
	for _, item := range items {
		p.current[item.ID] = item
	}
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
	if p.closed || p.store == nil {
		return Shortcut{}, errors.New("shortcut storage is unavailable")
	}
	var result Shortcut
	var err error
	switch operation {
	case createMutation:
		result, err = p.store.Create(ctx, item)
	case updateMutation:
		result, err = p.store.Update(ctx, item)
	case deleteMutation:
		err = p.store.Delete(ctx, item.ID, item.Revision)
	default:
		return Shortcut{}, errors.New("unknown shortcut mutation")
	}
	if err != nil {
		return Shortcut{}, err
	}
	if operation == deleteMutation {
		delete(p.current, item.ID)
		if p.deleted != nil {
			p.deleted(launchable.Identity{ProviderID: p.ID(), ItemID: item.ID})
		}
	} else {
		p.current[result.ID] = result
	}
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

func (p *Provider) closeStore(data *datadb.Store) {
	if err := data.Close(context.Background()); err != nil {
		fmt.Fprintf(os.Stderr, "Could not close shortcut storage: %s\n", err)
	}
}

func (p *Provider) Close() {
	p.closeOnce.Do(func() {
		p.mu.Lock()
		p.closed = true
		if p.cancel != nil {
			p.cancel()
		}
		data := p.data
		p.mu.Unlock()
		p.workers.Wait()
		if data != nil {
			p.closeStore(data)
		}
	})
}
