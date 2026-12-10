// Package launchable owns provider identities, immutable merged catalogs, and launch interaction state.
package launchable

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"

	"runix/internal/search"
)

// Identity pairs an explicitly registered provider with its provider-local item ID.
type Identity struct{ ProviderID, ItemID string }

func (i Identity) String() string {
	return base64.RawURLEncoding.EncodeToString([]byte(i.ProviderID)) + "." +
		base64.RawURLEncoding.EncodeToString([]byte(i.ItemID))
}

func validProviderID(id string) bool {
	if len(id) == 0 || id[0] < 'a' || id[0] > 'z' {
		return false
	}
	for _, c := range id {
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '_' && c != '-' {
			return false
		}
	}
	return true
}

// Valid reports whether the identity uses a registered-provider ID and a nonempty item ID.
func (i Identity) Valid() bool { return validProviderID(i.ProviderID) && i.ItemID != "" }

func ParseIdentity(value string) (Identity, error) {
	parts := strings.Split(value, ".")
	if len(parts) != 2 {
		return Identity{}, errors.New("invalid launchable identity")
	}
	p, e := base64.RawURLEncoding.DecodeString(parts[0])
	if e != nil {
		return Identity{}, e
	}
	item, e := base64.RawURLEncoding.DecodeString(parts[1])
	if e != nil {
		return Identity{}, e
	}
	id := Identity{string(p), string(item)}
	if !validProviderID(id.ProviderID) || id.ItemID == "" || id.String() != value {
		return Identity{}, errors.New("invalid launchable identity")
	}
	return id, nil
}

type (
	Target struct {
		Identity   Identity
		Generation uint64
	}
	Item struct {
		ID, Title, Subtitle, IconName, IconPath string
		Type, PrimaryAction                     string
		GroupID                                 string
		HideInRoot, HideInSearch                bool
		Fields                                  []search.Field
	}
	ExecutionResult struct{ Navigation string }
	Diagnostic      struct{ ProviderID, Code, Path, ID, Message string }
	Snapshot        struct {
		generation  uint64
		items       []Item
		ids         map[string]struct{}
		diagnostics []Diagnostic
	}
)

// NewSnapshot takes independent copies and rejects duplicate or empty local IDs.
// A provider must advance generation when its effective launch sources change.
func NewSnapshot(generation uint64, items []Item, diagnostics []Diagnostic) (*Snapshot, error) {
	seen := make(map[string]struct{}, len(items))
	copied := make([]Item, len(items))
	for i, item := range items {
		if item.ID == "" {
			return nil, errors.New("empty item ID")
		}
		if _, ok := seen[item.ID]; ok {
			return nil, fmt.Errorf("duplicate item ID %q", item.ID)
		}
		seen[item.ID] = struct{}{}
		copied[i] = item
		copied[i].Fields = append([]search.Field(nil), item.Fields...)
	}
	return &Snapshot{
		generation: generation, items: copied, ids: seen,
		diagnostics: append([]Diagnostic(nil), diagnostics...),
	}, nil
}

func (s *Snapshot) Generation() uint64 {
	if s == nil {
		return 0
	}
	return s.generation
}

// Matches reports whether this snapshot contains id at generation.
func (s *Snapshot) Matches(id string, generation uint64) bool {
	if s == nil || s.generation != generation {
		return false
	}
	_, ok := s.ids[id]
	return ok
}

func (s *Snapshot) Items() []Item {
	if s == nil {
		return nil
	}
	out := append([]Item(nil), s.items...)
	for i := range out {
		out[i].Fields = append([]search.Field(nil), out[i].Fields...)
	}
	return out
}

func (s *Snapshot) Diagnostics() []Diagnostic {
	if s == nil {
		return nil
	}
	return append([]Diagnostic(nil), s.diagnostics...)
}

// Scope selects a structural projection of the merged executable catalog.
type Scope string

const (
	ScopeAll            Scope = ""
	ScopeApplications   Scope = "applications"
	ScopeCommands       Scope = "commands"
	ScopeShortcuts      Scope = "shortcuts"
	shortcutGroupPrefix       = "shortcuts-group:"
)

// ShortcutGroupScope selects one shortcut group without applying its visibility flags.
func ShortcutGroupScope(groupID string) Scope { return Scope(shortcutGroupPrefix + groupID) }

// GroupID returns the shortcut group ID selected by scope, if any.
func (s Scope) GroupID() string {
	value := string(s)
	if strings.HasPrefix(value, shortcutGroupPrefix) && len(value) > len(shortcutGroupPrefix) {
		return value[len(shortcutGroupPrefix):]
	}
	return ""
}

func (s Scope) eligible(record search.Record) bool {
	switch s {
	case ScopeApplications:
		return record.ProviderID == "desktop" && record.PrimaryAction != ""
	case ScopeCommands:
		return record.ProviderID == "runix" && record.PrimaryAction != ""
	case ScopeShortcuts:
		return record.ProviderID == "shortcut" && record.PrimaryAction != ""
	default:
		return s == ScopeAll
	}
}

type (
	// Provider owns discovery, source-generation validation, execution, and worker shutdown.
	// Start installs a callback and starts background discovery without blocking on scans.
	// Execute rechecks the latest source and captures it before handoff, without rediscovery.
	Provider interface {
		ID() string
		Start(context.Context, func(ProviderUpdate)) error
		Execute(context.Context, string, uint64) (ExecutionResult, error)
		Close()
	}
	ProviderUpdate struct {
		Snapshot         *Snapshot
		InvalidatedIcons []string
	}
	Update struct {
		Catalog          *Catalog
		InvalidatedIcons []string
	}

	Catalog struct {
		records             []search.Record
		index               *search.Index
		byID                map[string]search.Record
		targets             map[string]Target
		diagnostics         []Diagnostic
		generation          uint64
		loading             bool
		unavailable         bool
		providerLoading     map[string]bool
		providerUnavailable map[string]bool
		visibility          map[string]visibility
	}
)

type visibility struct {
	groupID    string
	hideRoot   bool
	hideSearch bool
}

func cloneRecords(in []search.Record) []search.Record {
	out := append([]search.Record(nil), in...)
	for i := range out {
		out[i].Fields = append([]search.Field(nil), out[i].Fields...)
	}
	return out
}

func (c *Catalog) Records() []search.Record {
	if c == nil {
		return nil
	}
	return cloneRecords(c.records)
}

func (c *Catalog) Search(ctx context.Context, q string, personalization search.Personalization) []search.Record {
	return c.SearchWithAliases(ctx, q, "", personalization, nil)
}

// SearchWithAliases ranks strict saved-alias matches and restores current catalog presentation.
func (c *Catalog) SearchWithAliases(
	ctx context.Context, q, aliasKey string, personalization search.Personalization, aliases search.AliasLookup,
) []search.Record {
	if c == nil || c.index == nil {
		return nil
	}
	r := c.index.SearchWithAliasesWhere(ctx, q, aliasKey, personalization, aliases,
		func(record search.Record) bool {
			return c.Eligible(ScopeAll, Identity{record.ProviderID, record.DisplayID})
		})
	c.applyPresentation(r)
	return r
}

// SearchScoped limits matching, aliases, correction admission, and ranking to the scope.
func (c *Catalog) SearchScoped(
	ctx context.Context, scope Scope, q, aliasKey string, personalization search.Personalization,
	aliases search.AliasLookup,
) []search.Record {
	if scope == ScopeAll {
		return c.SearchWithAliases(ctx, q, aliasKey, personalization, aliases)
	}
	if c == nil || c.index == nil {
		return nil
	}
	rows := c.index.SearchWithAliasesWhere(ctx, q, aliasKey, personalization, aliases, func(record search.Record) bool {
		return c.Eligible(scope, Identity{record.ProviderID, record.DisplayID})
	})
	c.applyPresentation(rows)
	return rows
}

// Explain returns opt-in ranking evidence and the same fresh presentation as SearchWithAliases.
func (c *Catalog) Explain(
	ctx context.Context, q, aliasKey string, personalization search.Personalization, aliases search.AliasLookup,
) ([]search.Record, []search.Explanation) {
	if c == nil || c.index == nil {
		return nil, nil
	}
	eligible := make([]search.Record, 0, len(c.records))
	for _, record := range c.records {
		if c.Eligible(ScopeAll, Identity{record.ProviderID, record.DisplayID}) {
			eligible = append(eligible, record)
		}
	}
	index := search.NewIndex(eligible, search.DefaultPolicy())
	rows, explanations := index.Explain(ctx, q, aliasKey, personalization, aliases)
	c.applyPresentation(rows)
	filtered := rows[:0]
	filteredEvidence := explanations[:0]
	for i, row := range rows {
		if c.Eligible(ScopeAll, Identity{row.ProviderID, row.DisplayID}) {
			filtered = append(filtered, row)
			if i < len(explanations) {
				filteredEvidence = append(filteredEvidence, explanations[i])
			}
		}
	}
	return filtered, filteredEvidence
}

// Eligible reports whether identity is visible in scope using current catalog metadata.
func (c *Catalog) Eligible(scope Scope, identity Identity) bool {
	if c == nil || identity.ProviderID == "" || identity.ItemID == "" {
		return false
	}
	key := identity.String()
	record, ok := c.byID[key]
	if !ok {
		for _, candidate := range c.records {
			if candidate.ID == key {
				record, ok = candidate, true
				break
			}
		}
	}
	if !ok {
		return false
	}
	if groupID := scope.GroupID(); groupID != "" {
		return record.ProviderID == "shortcut" && c.visibility[key].groupID == groupID
	}
	if !scope.eligible(record) {
		return false
	}
	flags := c.visibility[key]
	if record.ProviderID == "shortcut" {
		if scope == ScopeAll && flags.hideRoot {
			return false
		}
		if scope == ScopeShortcuts && flags.hideSearch {
			return false
		}
	}
	return true
}

// The index can be reused across presentation-only changes. Keep match evidence
// from this query, but take display metadata and activation generation from this catalog.
func (c *Catalog) applyPresentation(rows []search.Record) {
	for i := range rows {
		match := &rows[i]
		current := c.byID[match.ID]
		current.Fields, current.AliasMatch = match.Fields, match.AliasMatch
		current.TitleRanges, current.AliasRanges = match.TitleRanges, match.AliasRanges
		current.RelevanceClass = match.RelevanceClass
		current.Repair, current.RepairKind = match.Repair, match.RepairKind
		*match = current
	}
}

// Loading reports providers that have not published an initial snapshot yet.
func (c *Catalog) Loading() bool { return c == nil || c.loading }

// Unavailable reports failed providers without treating usable providers as failures.
func (c *Catalog) Unavailable() bool { return c != nil && c.unavailable }

// ScopeLoading reports whether the scope provider has published its first snapshot.
func (c *Catalog) ScopeLoading(scope Scope) bool {
	if c == nil {
		return true
	}
	provider := scopeProvider(scope)
	if provider == "" {
		return c.loading
	}
	return c.providerLoading[provider]
}

// ScopeUnavailable reports startup failure for the scope provider only.
func (c *Catalog) ScopeUnavailable(scope Scope) bool {
	if c == nil {
		return false
	}
	provider := scopeProvider(scope)
	if provider == "" {
		return c.unavailable
	}
	return c.providerUnavailable[provider]
}

func scopeProvider(scope Scope) string {
	if scope.GroupID() != "" {
		return "shortcut"
	}
	switch scope {
	case ScopeApplications:
		return "desktop"
	case ScopeCommands:
		return "runix"
	case ScopeShortcuts:
		return "shortcut"
	default:
		return ""
	}
}

func (c *Catalog) Diagnostics() []Diagnostic {
	if c == nil {
		return nil
	}
	return append([]Diagnostic(nil), c.diagnostics...)
}

func (c *Catalog) Count() int {
	if c == nil {
		return 0
	}
	return len(c.records)
}

func (c *Catalog) Generation() uint64 {
	if c == nil {
		return 0
	}
	return c.generation
}

func (c *Catalog) Lookup(id string) (search.Record, Target, bool) {
	if c == nil {
		return search.Record{}, Target{}, false
	}
	r, ok := c.byID[id]
	r.Fields = append([]search.Field(nil), r.Fields...)
	return r, c.targets[id], ok
}

// ExecutableTarget returns the current target only when the catalog record has a primary action.
func (c *Catalog) ExecutableTarget(identity Identity) (Target, bool) {
	if c == nil || !identity.Valid() {
		return Target{}, false
	}
	key := identity.String()
	record, ok := c.byID[key]
	if !ok || record.PrimaryAction == "" {
		return Target{}, false
	}
	return c.targets[key], true
}

type Registry struct {
	mu           sync.Mutex
	lifecycle    sync.Mutex
	providers    map[string]Provider
	snapshots    map[string]*Snapshot
	dirty        bool
	pendingIcons map[string]struct{}
	catalog      *Catalog
	callback     func(Update)
	closed       bool
	started      bool
	wg           sync.WaitGroup
	executions   sync.WaitGroup
	wake         chan struct{}
	stopParent   func() bool
	root         context.Context
	cancel       context.CancelFunc
}

func NewRegistry(providers ...Provider) (*Registry, error) {
	root, cancel := context.WithCancel(context.Background())
	r := &Registry{
		providers: make(map[string]Provider), snapshots: make(map[string]*Snapshot),
		pendingIcons: make(map[string]struct{}), wake: make(chan struct{}, 1),
		root: root, cancel: cancel,
	}
	for _, p := range providers {
		if p == nil || !validProviderID(p.ID()) {
			cancel()
			return nil, errors.New("invalid provider ID")
		}
		if _, ok := r.providers[p.ID()]; ok {
			cancel()
			return nil, fmt.Errorf("duplicate provider %q", p.ID())
		}
		r.providers[p.ID()] = p
		r.snapshots[p.ID()] = nil
	}
	return r, nil
}

// Start takes lifecycle ownership of all registered providers. Publications are serialized
// on one worker, outside registry locks; callbacks must not call Close or wait for it.
func (r *Registry) Start(ctx context.Context, cb func(Update)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.lifecycle.Lock()
	r.mu.Lock()
	if r.closed || r.started {
		r.mu.Unlock()
		r.lifecycle.Unlock()
		return errors.New("registry already started or closed")
	}
	r.started = true
	r.callback = cb
	r.stopParent = context.AfterFunc(ctx, r.cancel)
	r.wg.Add(1)
	r.mu.Unlock()
	go r.publishLoop()
	for _, p := range r.providers {
		if err := p.Start(r.root, func(u ProviderUpdate) { r.accept(p.ID(), u) }); err != nil {
			p.Close()
			r.mu.Lock()
			previous := r.snapshots[p.ID()]
			failed := &Snapshot{}
			if previous != nil {
				*failed = *previous
			}
			failed.diagnostics = append(append([]Diagnostic(nil), failed.diagnostics...), Diagnostic{
				ProviderID: p.ID(), Code: "start", Message: err.Error(),
			})
			r.snapshots[p.ID()] = failed
			r.dirty = true
			r.mu.Unlock()
			select {
			case r.wake <- struct{}{}:
			default:
			}
		}
	}
	r.lifecycle.Unlock()
	return nil
}

func (r *Registry) accept(id string, u ProviderUpdate) {
	r.mu.Lock()
	accepted := !r.closed && r.started && r.root.Err() == nil && r.providers[id] != nil
	changed := false
	if accepted {
		previous := r.snapshots[id]
		if u.Snapshot != nil && u.Snapshot != previous &&
			(previous == nil || u.Snapshot.Generation() >= previous.Generation()) {
			r.snapshots[id] = u.Snapshot
			r.dirty = true
			changed = true
		}
		for _, icon := range u.InvalidatedIcons {
			r.pendingIcons[icon] = struct{}{}
			changed = true
		}
	}
	r.mu.Unlock()
	if changed {
		select {
		case r.wake <- struct{}{}:
		default:
		}
	}
}

func (r *Registry) publishLoop() {
	defer r.wg.Done()
	for {
		select {
		case <-r.root.Done():
			return
		case <-r.wake:
		}
		r.mu.Lock()
		if r.closed || r.root.Err() != nil {
			r.mu.Unlock()
			return
		}
		if r.dirty {
			r.catalog = buildCatalog(r.snapshots, r.catalog)
			r.dirty = false
		}
		c := r.catalog
		cb := r.callback
		icons := make([]string, 0, len(r.pendingIcons))
		for icon := range r.pendingIcons {
			icons = append(icons, icon)
		}
		sort.Strings(icons)
		clear(r.pendingIcons)
		r.mu.Unlock()
		if cb != nil {
			cb(Update{Catalog: c, InvalidatedIcons: icons})
		}
	}
}

func buildCatalog(snaps map[string]*Snapshot, prev *Catalog) *Catalog {
	c := &Catalog{
		byID: make(map[string]search.Record), targets: make(map[string]Target), generation: 1,
		providerLoading: make(map[string]bool), providerUnavailable: make(map[string]bool),
		visibility: make(map[string]visibility),
	}
	pids := make([]string, 0, len(snaps))
	for pid := range snaps {
		pids = append(pids, pid)
	}
	sort.Strings(pids)
	for _, pid := range pids {
		s := snaps[pid]
		if s == nil {
			c.loading = true
			c.providerLoading[pid] = true
			continue
		}
		for _, diagnostic := range s.diagnostics {
			diagnostic.ProviderID = pid
			if diagnostic.Code == "start" {
				c.unavailable = true
				c.providerUnavailable[pid] = true
			}
			c.diagnostics = append(c.diagnostics, diagnostic)
		}
		for _, it := range s.items {
			id := (Identity{pid, it.ID}).String()
			rec := search.Record{
				ID: id, ProviderID: pid, DisplayID: it.ID, Title: it.Title, Subtitle: it.Subtitle,
				IconName: it.IconName, IconPath: it.IconPath, CatalogGeneration: s.Generation(),
				Type: it.Type, PrimaryAction: it.PrimaryAction,
				Fields: append([]search.Field{}, it.Fields...),
			}
			c.records = append(c.records, rec)
			c.byID[id] = rec
			c.targets[id] = Target{Identity{pid, it.ID}, s.Generation()}
			c.visibility[id] = visibility{groupID: it.GroupID, hideRoot: it.HideInRoot, hideSearch: it.HideInSearch}
		}
	}
	if prev != nil {
		c.generation = prev.generation + 1
	}
	if prev != nil && sameSearchable(prev.records, c.records) {
		c.index = prev.index
	} else {
		c.index = search.NewIndex(c.records, search.DefaultPolicy())
	}
	return c
}

func sameSearchable(a, b []search.Record) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].ID != b[i].ID || a[i].Title != b[i].Title || a[i].Subtitle != b[i].Subtitle ||
			a[i].Category != b[i].Category || !sameFields(a[i].Fields, b[i].Fields) {
			return false
		}
	}
	return true
}

func sameFields(a, b []search.Field) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func (r *Registry) Execute(ctx context.Context, t Target) (ExecutionResult, error) {
	if err := ctx.Err(); err != nil {
		return ExecutionResult{}, err
	}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return ExecutionResult{}, errors.New("registry closed")
	}
	if err := r.root.Err(); err != nil {
		r.mu.Unlock()
		return ExecutionResult{}, err
	}
	key := t.Identity.String()
	if r.catalog == nil {
		r.mu.Unlock()
		return ExecutionResult{}, errors.New("launch target is stale")
	}
	current, ok := r.catalog.targets[key]
	p := r.providers[t.Identity.ProviderID]
	source := r.snapshots[t.Identity.ProviderID]
	if !ok || current.Generation != t.Generation || p == nil || !source.Matches(t.Identity.ItemID, t.Generation) {
		r.mu.Unlock()
		return ExecutionResult{}, errors.New("launch target is stale")
	}

	r.executions.Add(1)
	root := r.root
	r.mu.Unlock()
	defer r.executions.Done()
	execCtx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(root, cancel)
	defer func() { stop(); cancel() }()
	return p.Execute(execCtx, t.Identity.ItemID, t.Generation)
}
func (r *Registry) Catalog() *Catalog { r.mu.Lock(); defer r.mu.Unlock(); return r.catalog }

// Close rejects new work, cancels accepted work, and joins providers and registry workers.
func (r *Registry) Close() {
	r.lifecycle.Lock()
	defer r.lifecycle.Unlock()
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return
	}
	r.closed = true
	r.cancel()
	if r.stopParent != nil {
		r.stopParent()
	}
	providers := make([]Provider, 0, len(r.providers))
	for _, p := range r.providers {
		providers = append(providers, p)
	}
	r.mu.Unlock()
	for _, p := range providers {
		p.Close()
	}
	r.wg.Wait()
	r.executions.Wait()
}
