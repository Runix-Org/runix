// Package browserpreference owns the committed runix browser choice, not system associations.
package browserpreference

import (
	"context"
	"sync/atomic"

	"runix/internal/usage"
)

// Preference publishes only durable choices. Readers include inheriting shortcut forms and dispatch.
type Preference struct {
	store *usage.Store
	id    atomic.Pointer[string]
}

func Open(ctx context.Context, environment usage.Environment) (*Preference, error) {
	store, err := usage.Open(ctx, environment)
	if err != nil {
		return nil, err
	}
	id, err := store.LoadDefaultBrowser(ctx)
	if err != nil {
		_ = store.Close(context.Background())
		return nil, err
	}
	p := &Preference{store: store}
	p.id.Store(&id)
	return p, nil
}

// ID is safe to read from forms and launch workers while a save is pending.
func (p *Preference) ID() string { return *p.id.Load() }

// Save runs off the GUI thread. The caller serializes saves and joins them before Close.
func (p *Preference) Save(ctx context.Context, id string) error {
	if err := p.store.SaveDefaultBrowser(ctx, id); err != nil {
		return err
	}
	p.id.Store(&id)
	return nil
}

func (p *Preference) Close(ctx context.Context) error { return p.store.Close(ctx) }
