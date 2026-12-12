// Package runixcommands supplies the statically registered internal launcher commands.
package runixcommands

import (
	"context"
	"errors"
	"slices"
	"sync"

	"runix/internal/launchable"
	"runix/internal/search"
	"runix/internal/shortcuts"
)

// Provider owns the immutable internal command catalog; GUI adapters perform navigation.
type Provider struct {
	mu       sync.Mutex
	snapshot *launchable.Snapshot
	groups   []shortcuts.Group
	closed   bool
	started  bool
	publish  func(launchable.ProviderUpdate)
	source   shortcuts.GroupCommandsSource
	cancel   context.CancelFunc
	workers  sync.WaitGroup
}

func NewProvider(source ...shortcuts.GroupCommandsSource) *Provider {
	p := &Provider{}
	if len(source) != 0 {
		p.source = source[0]
	}
	return p
}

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
	snapshot, err := commandSnapshot(nil, 1)
	if err != nil {
		p.mu.Unlock()
		return err
	}
	p.started, p.snapshot, p.publish = true, snapshot, publish
	updatesCtx, cancel := context.WithCancel(ctx)
	p.cancel = cancel
	if p.source != nil {
		p.workers.Add(1)
	}
	p.mu.Unlock()
	publish(launchable.ProviderUpdate{Snapshot: snapshot})
	if p.source != nil {
		updates, unsubscribe := p.source.SubscribeGroupCommands()
		go p.followGroups(updatesCtx, updates, unsubscribe)
	}
	return nil
}

func (p *Provider) followGroups(ctx context.Context, updates <-chan shortcuts.GroupCommands, unsubscribe func()) {
	defer p.workers.Done()
	defer unsubscribe()
	for {
		select {
		case <-ctx.Done():
			return
		case update, ok := <-updates:
			if !ok {
				return
			}
			p.mu.Lock()
			if p.closed {
				p.mu.Unlock()
				return
			}
			generation := p.snapshot.Generation() + 1
			snapshot, err := commandSnapshot(update.Groups, generation)
			if err == nil {
				p.snapshot = snapshot
				p.groups = slices.Clone(update.Groups)
			}
			publish := p.publish
			p.mu.Unlock()
			if err == nil {
				publish(launchable.ProviderUpdate{Snapshot: snapshot})
			}
		}
	}
}

func commandSnapshot(groups []shortcuts.Group, generation uint64) (*launchable.Snapshot, error) {
	items := staticCommandItems()
	for _, group := range groups {
		title := group.Name + " Shortcuts"
		items = append(items, launchable.Item{
			ID: shortcuts.GroupCommandID(group.ID), Title: title, IconName: "runix-shortcut-group-" + group.Icon,
			Type: "Command", PrimaryAction: "Open Shortcut Group",
			Fields: []search.Field{
				{Kind: search.FieldName, Value: title},
				{Kind: search.FieldKeyword, Value: "shortcuts"},
				{Kind: search.FieldKeyword, Value: "shortcut group"},
			},
		})
	}
	return launchable.NewSnapshot(generation, items, nil)
}

func staticCommandItems() []launchable.Item {
	return []launchable.Item{{
		ID: "settings", Title: "Settings", Subtitle: "runix settings", IconName: "runix-settings",
		Type: "Command", PrimaryAction: "Open Settings",
		Fields: []search.Field{
			{Kind: search.FieldName, Value: "Settings"},
			{Kind: search.FieldKeyword, Value: "Preferences"},
			{Kind: search.FieldKeyword, Value: "Настройки"},
		},
	}, {
		ID: "create-shortcut", Title: "Create shortcut", IconName: "runix-shortcut",
		Type: "Command", PrimaryAction: "Create Shortcut",
		Fields: []search.Field{{Kind: search.FieldName, Value: "Create shortcut"}},
	}, {
		ID: "notifications-history", Title: "Notifications History", IconName: "runix-notifications",
		Type: "Command", PrimaryAction: "Open Notifications History",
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
	}, {
		ID: "shortcuts-groups-manage", Title: "Manage Shortcut Groups", IconName: "folder",
		Type: "Command", PrimaryAction: "Manage Shortcut Groups",
		Fields: []search.Field{
			{Kind: search.FieldName, Value: "Manage Shortcut Groups"},
			{Kind: search.FieldKeyword, Value: "shortcut groups"},
			{Kind: search.FieldKeyword, Value: "group management"},
			{Kind: search.FieldKeyword, Value: "manage groups"},
			{Kind: search.FieldKeyword, Value: "управление группами ярлыков"},
		},
	}}
}

func (p *Provider) Execute(ctx context.Context, id string, generation uint64) (launchable.ExecutionResult, error) {
	if err := ctx.Err(); err != nil {
		return launchable.ExecutionResult{}, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.snapshot == nil || !p.snapshot.Matches(id, generation) {
		return launchable.ExecutionResult{}, errors.New("internal command selection is stale")
	}
	if groupID, ok := shortcuts.GroupIDFromCommand(id); ok {
		for _, group := range p.groups {
			if group.ID == groupID {
				return launchable.ExecutionResult{Navigation: id}, nil
			}
		}
		return launchable.ExecutionResult{}, errors.New("shortcut group command is stale")
	}
	return launchable.ExecutionResult{Navigation: id}, nil
}

func (p *Provider) Close() {
	p.mu.Lock()
	p.closed = true
	if p.cancel != nil {
		p.cancel()
	}
	p.mu.Unlock()
	p.workers.Wait()
}
