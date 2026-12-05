// Package browserpreference owns the committed runix browser choice, not system associations.
package browserpreference

import (
	"context"
	"errors"
	"sync/atomic"

	"runix/internal/usage"
)

// Preference publishes only durable choices. Readers include inheriting shortcut forms and dispatch.
type Preference struct {
	store *usage.PreferenceStore
	id    atomic.Pointer[string]
}

// Open loads the committed choice from borrowed DATA storage.
func Open(ctx context.Context, store *usage.PreferenceStore) (*Preference, error) {
	if store == nil {
		return nil, errors.New("browser preferences are unavailable; restart runix to retry")
	}
	id, err := store.LoadDefaultBrowser(ctx)
	if err != nil {
		return nil, err
	}
	p := &Preference{store: store}
	p.id.Store(&id)
	return p, nil
}

// ID is safe to read from forms and launch workers while a save is pending.
func (p *Preference) ID() string { return *p.id.Load() }

// Save runs off the GUI thread. Join saves before closing the shared DATA owner.
func (p *Preference) Save(ctx context.Context, id string) error {
	if err := p.store.SaveDefaultBrowser(ctx, id); err != nil {
		return err
	}
	p.id.Store(&id)
	return nil
}
