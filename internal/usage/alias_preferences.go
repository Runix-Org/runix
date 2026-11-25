package usage

import (
	"context"
	"errors"
	"slices"
	"strings"

	"runix/internal/launchable"
)

var ErrAliasesUnknown = errors.New("aliases are not loaded; check storage and restart runix")

// AliasOperation is one admitted change, not a durability guarantee.
// Remove distinguishes deletion from invalid empty input.
type AliasOperation struct {
	ID       uint64
	Identity launchable.Identity
	Alias    Alias
	Remove   bool
	Pending  bool
	Err      error
}

// AliasEntry retains the structural owner and its precomputed normalized text/key.
type AliasEntry struct {
	Identity launchable.Identity
	Alias    Alias
}

// AliasSnapshot has no mutable collection access. Entries and indexes are built only after load or commit.
type AliasSnapshot struct {
	entries    []AliasEntry
	byIdentity map[launchable.Identity]int
	byKey      map[string]int
	known      bool
	err        error
	operation  AliasOperation
}

var unknownAliasSnapshot AliasSnapshot

func (s *AliasSnapshot) Known() bool               { return s.known }
func (s *AliasSnapshot) Err() error                { return s.err }
func (s *AliasSnapshot) Len() int                  { return len(s.entries) }
func (s *AliasSnapshot) At(index int) AliasEntry   { return s.entries[index] }
func (s *AliasSnapshot) Operation() AliasOperation { return s.operation }

func (s *AliasSnapshot) Get(id launchable.Identity) (Alias, bool) {
	index, exists := s.byIdentity[id]
	if !exists {
		return Alias{}, false
	}
	return s.entries[index].Alias, true
}

// LookupKey uses an already normalized comparison key; it does not normalize or allocate per saved entry.
func (s *AliasSnapshot) LookupKey(key string) (AliasEntry, bool) {
	index, exists := s.byKey[key]
	if !exists {
		return AliasEntry{}, false
	}
	return s.entries[index], true
}

func (s *AliasSnapshot) setRecords(records map[launchable.Identity]Alias) {
	s.entries = make([]AliasEntry, 0, len(records))
	for id, alias := range records {
		s.entries = append(s.entries, AliasEntry{Identity: id, Alias: alias})
	}
	slices.SortFunc(s.entries, func(a, b AliasEntry) int {
		if order := strings.Compare(a.Identity.ProviderID, b.Identity.ProviderID); order != 0 {
			return order
		}
		return strings.Compare(a.Identity.ItemID, b.Identity.ItemID)
	})
	s.byIdentity = make(map[launchable.Identity]int, len(records))
	s.byKey = make(map[string]int, len(records))
	for index, entry := range s.entries {
		s.byIdentity[entry.Identity] = index
		s.byKey[entry.Alias.Key] = index
	}
}

func (s *PreferenceSnapshot) Aliases() *AliasSnapshot {
	if s.aliases == nil {
		return &unknownAliasSnapshot
	}
	return s.aliases
}

func (p *Preferences) Aliases() *AliasSnapshot { return p.Snapshot().Aliases() }

type aliasStore interface {
	LoadAliases(context.Context) (map[launchable.Identity]Alias, error)
	SetAlias(context.Context, launchable.Identity, string) (map[launchable.Identity]Alias, error)
	RemoveAlias(context.Context, launchable.Identity) (map[launchable.Identity]Alias, error)
}

// SetAlias validates before admission; storage repeats validation authoritatively inside its own operation.
func (p *Preferences) SetAlias(id launchable.Identity, text string) (uint64, error) {
	alias, err := NormalizeAlias(text)
	if err != nil {
		return 0, err
	}
	return p.changeAlias(id, alias, false)
}

func (p *Preferences) RemoveAlias(id launchable.Identity) (uint64, error) {
	return p.changeAlias(id, Alias{}, true)
}

func (p *Preferences) changeAlias(id launchable.Identity, alias Alias, remove bool) (uint64, error) {
	p.mu.Lock()
	current := p.view.Load()
	var err error
	switch {
	case p.closed:
		err = ErrClosed
	case !current.Aliases().Known():
		err = ErrAliasesUnknown
	case current.operation.Pending || current.Aliases().Operation().Pending:
		err = ErrPreferencesBusy
	case !validIdentity(id):
		err = errors.New("aliases need a provider and a nonempty item ID")
	}
	if err != nil {
		p.mu.Unlock()
		return 0, err
	}
	p.nextID++
	op := AliasOperation{ID: p.nextID, Identity: id, Alias: alias, Remove: remove, Pending: true}
	nextAlias := *current.Aliases()
	nextAlias.operation = op
	next := *current
	next.aliases = &nextAlias
	p.view.Store(&next)
	p.queue <- preferenceRequest{alias: op, isAlias: true}
	p.mu.Unlock()
	p.notify()
	return op.ID, nil
}

func (p *Preferences) loadAliases(root context.Context, store preferenceStore) {
	aliases, ok := store.(aliasStore)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(root, operationTimeout)
	records, err := aliases.LoadAliases(ctx)
	cancel()
	loaded := &AliasSnapshot{known: err == nil, err: err}
	if err == nil {
		loaded.setRecords(records)
	}
	p.mu.Lock()
	next := *p.view.Load()
	next.aliases = loaded
	p.view.Store(&next)
	p.mu.Unlock()
	p.notify()
}

func (p *Preferences) apply(root context.Context, store preferenceStore, request preferenceRequest) {
	ctx, cancel := context.WithTimeout(root, operationTimeout)
	defer cancel()
	if !request.isAlias {
		order, err := store.SetFavorite(ctx, request.favorite.Identity, request.favorite.Pinned)
		p.finish(request.favorite, order, err)
		return
	}
	aliases, ok := store.(aliasStore)
	if !ok {
		p.finishAlias(request.alias, nil, ErrAliasesUnknown)
		return
	}
	var records map[launchable.Identity]Alias
	var err error
	if request.alias.Remove {
		records, err = aliases.RemoveAlias(ctx, request.alias.Identity)
	} else {
		records, err = aliases.SetAlias(ctx, request.alias.Identity, request.alias.Alias.Text)
	}
	p.finishAlias(request.alias, records, err)
}

func (p *Preferences) finishAlias(op AliasOperation, records map[launchable.Identity]Alias, err error) {
	p.mu.Lock()
	next := *p.view.Load()
	aliases := *next.Aliases()
	if err == nil {
		aliases.setRecords(records)
	}
	op.Pending = false
	op.Err = err
	aliases.operation = op
	aliases.err = err
	next.aliases = &aliases
	p.view.Store(&next)
	p.mu.Unlock()
	p.notify()
}

func (p *Preferences) failRequest(request preferenceRequest, err error) {
	if request.isAlias {
		p.finishAlias(request.alias, nil, err)
	} else {
		p.finish(request.favorite, nil, err)
	}
}
