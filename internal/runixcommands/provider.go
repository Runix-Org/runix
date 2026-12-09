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
	mu       sync.Mutex
	snapshot *launchable.Snapshot
	closed   bool
}

func NewProvider() *Provider { return &Provider{} }

func (p *Provider) ID() string { return "runix" }

func (p *Provider) Start(ctx context.Context, publish func(launchable.ProviderUpdate)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	p.mu.Lock()
	if p.snapshot != nil || p.closed {
		p.mu.Unlock()
		return errors.New("internal command provider is already started or closed")
	}
	snapshot, err := commandSnapshot()
	p.snapshot = snapshot
	p.mu.Unlock()
	if err != nil {
		return err
	}
	publish(launchable.ProviderUpdate{Snapshot: snapshot})
	return nil
}

func commandSnapshot() (*launchable.Snapshot, error) {
	return launchable.NewSnapshot(1, []launchable.Item{{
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
	}, {
		ID: "notes-search", Title: "Search Notes", IconName: "runix-note",
		Type: "Command", PrimaryAction: "Search Notes",
		Fields: []search.Field{
			{Kind: search.FieldName, Value: "Search Notes"},
			{Kind: search.FieldKeyword, Value: "notes"},
			{Kind: search.FieldKeyword, Value: "заметки"},
			{Kind: search.FieldKeyword, Value: "поиск заметок"},
		},
	}, {
		ID: "notes-create", Title: "Create Note", IconName: "runix-note",
		Type: "Command", PrimaryAction: "Create Note",
		Fields: []search.Field{
			{Kind: search.FieldName, Value: "Create Note"},
			{Kind: search.FieldKeyword, Value: "new note"},
			{Kind: search.FieldKeyword, Value: "создать заметку"},
		},
	}, {
		ID: "notes-open-last", Title: "Open Last Note", IconName: "runix-note",
		Type: "Command", PrimaryAction: "Open Last Note",
		Fields: []search.Field{
			{Kind: search.FieldName, Value: "Open Last Note"},
			{Kind: search.FieldKeyword, Value: "recent note"},
			{Kind: search.FieldKeyword, Value: "последняя заметка"},
		},
	}, {
		ID: "applications-search", Title: "Search Applications", IconName: "runix-applications",
		Type: "Command", PrimaryAction: "Search Applications",
		Fields: []search.Field{
			{Kind: search.FieldName, Value: "Search Applications"},
			{Kind: search.FieldKeyword, Value: "applications"},
			{Kind: search.FieldKeyword, Value: "apps"},
		},
	}, {
		ID: "commands-search", Title: "Search Commands", IconName: "runix-commands",
		Type: "Command", PrimaryAction: "Search Commands",
		Fields: []search.Field{
			{Kind: search.FieldName, Value: "Search Commands"},
			{Kind: search.FieldKeyword, Value: "commands"},
		},
	}, {
		ID: "shortcuts-search", Title: "Search Shortcuts", IconName: "runix-shortcut",
		Type: "Command", PrimaryAction: "Search Shortcuts",
		Fields: []search.Field{
			{Kind: search.FieldName, Value: "Search Shortcuts"},
			{Kind: search.FieldKeyword, Value: "shortcuts"},
			{Kind: search.FieldKeyword, Value: "shortcut"},
			{Kind: search.FieldKeyword, Value: "ярлыки"},
			{Kind: search.FieldKeyword, Value: "ярлык"},
			{Kind: search.FieldKeyword, Value: "поиск ярлыков"},
		},
	}}, nil)
}

func (p *Provider) Execute(ctx context.Context, id string, generation uint64) (launchable.ExecutionResult, error) {
	if err := ctx.Err(); err != nil {
		return launchable.ExecutionResult{}, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || !p.snapshot.Matches(id, generation) {
		return launchable.ExecutionResult{}, errors.New("internal command selection is stale")
	}
	return launchable.ExecutionResult{Navigation: id}, nil
}

func (p *Provider) Close() {
	p.mu.Lock()
	p.closed = true
	p.mu.Unlock()
}
