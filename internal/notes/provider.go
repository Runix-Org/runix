package notes

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"sync"

	"runix/internal/launchable"
	"runix/internal/search"
)

// Provider publishes title-only active note metadata. It borrows the Notes store.
type Provider struct {
	mu              sync.Mutex
	refreshMu       sync.Mutex
	store           *Store
	initialErr      error
	publish         func(launchable.ProviderUpdate)
	current         map[string]SearchResult
	publishedItems  []launchable.Item
	diagnostics     []launchable.Diagnostic
	generation      uint64
	started, closed bool
	ctx             context.Context
	cancel          context.CancelFunc
	workers         sync.WaitGroup
}

func NewProvider(store *Store, initialErr error) *Provider {
	return &Provider{store: store, initialErr: initialErr}
}

func (p *Provider) ID() string { return "note" }

func (p *Provider) Start(ctx context.Context, publish func(launchable.ProviderUpdate)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.started || p.closed {
		return errors.New("note provider is already started or closed")
	}
	p.started = true
	p.publish = publish
	p.ctx, p.cancel = context.WithCancel(ctx)
	p.workers.Add(1)
	go func() {
		defer p.workers.Done()
		_ = p.Refresh()
	}()
	return nil
}

// Refresh reloads active title metadata after a committed DATA change. It never loads Markdown or media.
func (p *Provider) Refresh() error {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return errors.New("note provider is closed")
	}
	if !p.started {
		p.mu.Unlock()
		return errors.New("note provider is not started")
	}
	p.workers.Add(1)
	ctx, store, initialErr := p.ctx, p.store, p.initialErr
	p.mu.Unlock()
	defer p.workers.Done()

	p.refreshMu.Lock()
	defer p.refreshMu.Unlock()
	var values []SearchResult
	var err error
	switch {
	case initialErr != nil:
		err = initialErr
	case store == nil:
		err = errors.New("notes storage is unavailable; restart runix to retry")
	default:
		values, err = store.activeMetadata(ctx)
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return errors.New("note provider is closed")
	}
	if err != nil {
		diagnostic := launchable.Diagnostic{Code: "refresh", Message: err.Error()}
		p.publishLocked(p.itemsLocked(), []launchable.Diagnostic{diagnostic})
		return err
	}
	current := make(map[string]SearchResult, len(values))
	for _, value := range values {
		current[value.ID] = value
	}
	items := make([]launchable.Item, 0, len(values))
	for _, value := range values {
		items = append(items, launchable.Item{
			ID: value.ID, Title: value.Title, IconName: "runix-note", Type: "Note", PrimaryAction: "Open Note",
			Fields: []search.Field{{Kind: search.FieldName, Value: value.Title}},
		})
	}
	slices.SortFunc(items, func(a, b launchable.Item) int { return strings.Compare(a.ID, b.ID) })
	p.current = current
	p.initialErr = nil
	p.publishItemsLocked(items, nil)
	return nil
}

func (p *Provider) itemsLocked() []launchable.Item {
	items := make([]launchable.Item, 0, len(p.current))
	for _, value := range p.current {
		items = append(items, launchable.Item{
			ID: value.ID, Title: value.Title, IconName: "runix-note", Type: "Note", PrimaryAction: "Open Note",
			Fields: []search.Field{{Kind: search.FieldName, Value: value.Title}},
		})
	}
	slices.SortFunc(items, func(a, b launchable.Item) int { return strings.Compare(a.ID, b.ID) })
	return items
}

func (p *Provider) publishLocked(items []launchable.Item, diagnostics []launchable.Diagnostic) {
	for i := range diagnostics {
		diagnostics[i].ProviderID = p.ID()
	}
	p.publishItemsLocked(items, diagnostics)
}

func (p *Provider) publishItemsLocked(items []launchable.Item, diagnostics []launchable.Diagnostic) {
	if p.publish == nil || (p.generation != 0 &&
		sameProviderItems(p.publishedItems, items) && slices.Equal(p.diagnostics, diagnostics)) {
		return
	}
	p.generation++
	snapshot, err := launchable.NewSnapshot(p.generation, items, diagnostics)
	if err != nil {
		panic(err)
	}
	p.publishedItems = slices.Clone(items)
	p.diagnostics = slices.Clone(diagnostics)
	p.publish(launchable.ProviderUpdate{Snapshot: snapshot})
}

func sameProviderItems(a, b []launchable.Item) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].ID != b[i].ID || a[i].Title != b[i].Title || a[i].IconName != b[i].IconName ||
			a[i].Type != b[i].Type || a[i].PrimaryAction != b[i].PrimaryAction {
			return false
		}
	}
	return true
}

func (p *Provider) Execute(ctx context.Context, id string, generation uint64) (launchable.ExecutionResult, error) {
	if err := ctx.Err(); err != nil {
		return launchable.ExecutionResult{}, err
	}
	p.mu.Lock()
	if p.closed || generation != p.generation {
		p.mu.Unlock()
		return launchable.ExecutionResult{}, errors.New("note selection is stale")
	}
	if _, ok := p.current[id]; !ok {
		p.mu.Unlock()
		return launchable.ExecutionResult{}, errors.New("note is no longer available")
	}
	store := p.store
	p.mu.Unlock()
	if store == nil {
		return launchable.ExecutionResult{}, errors.New("notes storage is unavailable")
	}
	if err := store.activeNoteExists(ctx, id); err != nil {
		return launchable.ExecutionResult{}, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || generation != p.generation {
		return launchable.ExecutionResult{}, errors.New("note selection is stale")
	}
	if _, ok := p.current[id]; !ok {
		return launchable.ExecutionResult{}, errors.New("note is no longer available")
	}
	return launchable.ExecutionResult{Navigation: "note:" + id}, nil
}

func (p *Provider) Close() {
	p.mu.Lock()
	if !p.closed {
		p.closed = true
		if p.cancel != nil {
			p.cancel()
		}
	}
	p.mu.Unlock()
	p.workers.Wait()
}

func (s *Store) activeMetadata(ctx context.Context) ([]SearchResult, error) {
	var values []SearchResult
	err := s.data.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx,
			`SELECT id,title,created_ms,updated_ms,revision FROM notes WHERE deleted_ms IS NULL`)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var value SearchResult
			if err := rows.Scan(
				&value.ID, &value.Title, &value.CreatedMS, &value.UpdatedMS, &value.Revision,
			); err != nil {
				return err
			}
			values = append(values, value)
		}
		return rows.Err()
	})
	return values, err
}

func (s *Store) activeNoteExists(ctx context.Context, id string) error {
	if !validID(id) {
		return errors.New("invalid note ID")
	}
	var exists bool
	err := s.data.Read(ctx, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx,
			`SELECT EXISTS(SELECT 1 FROM notes WHERE id=? AND deleted_ms IS NULL)`, id).Scan(&exists)
	})
	if err != nil {
		return err
	}
	if !exists {
		return ErrNotFound
	}
	return nil
}
