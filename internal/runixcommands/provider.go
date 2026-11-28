// Package runixcommands supplies the statically registered internal launcher commands.
package runixcommands

import (
	"context"
	"errors"
	"sync"

	"runix/internal/launchable"
	"runix/internal/search"
)

// Provider owns the immutable internal command catalog; GUI adapters perform navigation.
type Provider struct {
	mu      sync.Mutex
	started bool
	closed  bool
}

func NewProvider() *Provider { return &Provider{} }

func (p *Provider) ID() string { return "runix" }

func (p *Provider) Start(ctx context.Context, publish func(launchable.ProviderUpdate)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	p.mu.Lock()
	if p.started || p.closed {
		p.mu.Unlock()
		return errors.New("internal command provider is already started or closed")
	}
	p.started = true
	p.mu.Unlock()
	snapshot, err := launchable.NewSnapshot(1, []launchable.Item{{
		ID: "settings", Title: "Settings", Subtitle: "runix settings", IconName: "runix-settings",
		Type: "Command", PrimaryAction: "Open settings",
		Fields: []search.Field{
			{Kind: search.FieldName, Value: "Settings"},
			{Kind: search.FieldKeyword, Value: "Preferences"},
			{Kind: search.FieldKeyword, Value: "Настройки"},
		},
	}, {
		ID: "create-shortcut", Title: "Create shortcut", IconName: "runix-shortcut",
		Type: "Command", PrimaryAction: "Create shortcut",
		Fields: []search.Field{{Kind: search.FieldName, Value: "Create shortcut"}},
	}, {
		ID: "notifications-history", Title: "Notifications History", IconName: "runix-notifications",
		Type: "Command", PrimaryAction: "Open history",
		Fields: []search.Field{{Kind: search.FieldName, Value: "Notifications History"}},
	}, {
		ID: "translate", Title: "Translate", Subtitle: "Translate text", IconName: "runix-translate",
		Type: "Command", PrimaryAction: "Open Translate",
		Fields: []search.Field{
			{Kind: search.FieldName, Value: "Translate"},
			{Kind: search.FieldKeyword, Value: "translator"},
			{Kind: search.FieldKeyword, Value: "перевод"},
			{Kind: search.FieldKeyword, Value: "переводчик"},
		},
	}}, nil)
	if err != nil {
		return err
	}
	publish(launchable.ProviderUpdate{Snapshot: snapshot})
	return nil
}

func (p *Provider) Execute(ctx context.Context, id string, generation uint64) (launchable.ExecutionResult, error) {
	if err := ctx.Err(); err != nil {
		return launchable.ExecutionResult{}, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	valid := id == "settings" || id == "create-shortcut" || id == "notifications-history" || id == "translate"
	if !p.started || p.closed || !valid || generation != 1 {
		return launchable.ExecutionResult{}, errors.New("internal command selection is stale")
	}
	return launchable.ExecutionResult{Navigation: id}, nil
}

func (p *Provider) Close() {
	p.mu.Lock()
	p.closed = true
	p.mu.Unlock()
}
