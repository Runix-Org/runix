package translation

import (
	"context"
	"errors"
	"maps"
	"slices"
	"sync"
	"sync/atomic"

	"runix/internal/networksettings"
	"runix/internal/preferences"
	"runix/internal/translationlanguage"
)

var (
	ErrDisabled    = errors.New("translation is disabled")
	ErrStaleIntent = errors.New("this translation choice is no longer current")
	ErrSave        = errors.New("could not save translation settings; try again")
)

// Snapshot contains only committed settings and a content-free change revision.
type Snapshot struct {
	Revision          uint64
	Settings          Settings
	ProviderRevisions map[string]uint64
	CatalogRevision   uint64
}

// Intent belongs to one session revision or settings action. Cancel it before replacing that intent.
// It intentionally holds neither translation content nor a content hash.
type Intent struct {
	owner  *Service
	ctx    context.Context
	cancel context.CancelFunc
}

func (i *Intent) Cancel() { i.cancel() }

// ComparisonGrant permits each captured recipient once for this exact run, never ordinary requests.
type ComparisonGrant struct {
	intent            *Intent
	request           Request
	providers         []Provider
	providerRevisions map[string]uint64
	used              map[string]bool
	failures          map[string]bool
}

// Service is the sole product dispatch and translation preference owner. Engine is a lower-level component.
// Changes are coalesced wake-ups; each subscriber reads Snapshot after a wake-up.
type Service struct {
	mu                 sync.Mutex
	committed          atomic.Pointer[Snapshot]
	store              preferenceStore
	engine             *Engine
	network            *networksettings.Manager
	networkRevision    uint64
	settings           Settings
	revision           uint64
	closed             bool
	lifetime           context.Context
	cancel             context.CancelFunc
	operations         map[uint64]serviceOperation
	providerRevisions  map[string]uint64
	nextOperation      uint64
	subscribers        map[chan struct{}]struct{}
	workers            sync.WaitGroup
	closeOnce          sync.Once
	networkUnsubscribe func()
	networkStop        chan struct{}
	networkDone        chan struct{}
	catalogs           map[string]*catalogState
	catalogCache       catalogCache
	catalogClock       catalogClock
	catalogRevision    uint64
}

func NewService(store *preferences.Database, network *networksettings.Manager) (*Service, error) {
	if store == nil || network == nil {
		return nil, ErrSave
	}
	settings, err := loadSettings(store)
	if err != nil {
		return nil, err
	}
	engine, err := NewEngine(network)
	if err != nil {
		return nil, err
	}
	service := newService(store, engine, settings)
	service.network = network
	service.networkRevision = network.PolicyRevision()
	changes, unsubscribe := network.SubscribeConfig()
	service.networkUnsubscribe = unsubscribe
	service.networkStop = make(chan struct{})
	service.networkDone = make(chan struct{})
	service.startCatalogs(defaultCatalogCache(), nil, wallClock{})
	go service.watchNetwork(changes)
	return service, nil
}

func newService(store preferenceStore, engine *Engine, settings Settings) *Service {
	settings = repairDefault(settings)
	ctx, cancel := context.WithCancel(context.Background())
	s := &Service{
		store: store, engine: engine, settings: cloneSettings(settings), revision: 1,
		lifetime: ctx, cancel: cancel, operations: make(map[uint64]serviceOperation),
		providerRevisions: make(map[string]uint64),
		subscribers:       make(map[chan struct{}]struct{}),
	}
	for _, provider := range Providers() {
		s.providerRevisions[provider.ID] = 1
	}
	s.publishPolicyLocked()
	return s
}

func (s *Service) watchNetwork(changes <-chan struct{}) {
	defer close(s.networkDone)
	for {
		select {
		case _, ok := <-changes:
			if !ok {
				return
			}
			s.mu.Lock()
			s.refreshNetworkLocked()
			s.mu.Unlock()
		case <-s.networkStop:
			return
		}
	}
}

func (s *Service) routeNetworkRevision(route Route) uint64 {
	if s.network != nil && (route == RouteProxy || route == RouteGlobal) {
		return s.network.PolicyRevision()
	}
	return 0
}

func (s *Service) refreshNetworkLocked() {
	if s.closed || s.network == nil {
		return
	}
	revision := s.network.PolicyRevision()
	if revision == s.networkRevision {
		return
	}
	s.networkRevision = revision
	s.invalidateProvidersLocked(func(id string) bool {
		route := s.settings.ProviderRoute(id)
		return route == RouteProxy || route == RouteGlobal
	})
	s.publishPolicyLocked()
}

func (s *Service) Snapshot() Snapshot {
	snapshot := s.committed.Load()
	return Snapshot{
		Revision: snapshot.Revision, Settings: cloneSettings(snapshot.Settings),
		ProviderRevisions: maps.Clone(snapshot.ProviderRevisions),
		CatalogRevision:   snapshot.CatalogRevision,
	}
}

func (s *Service) Subscribe() (<-chan struct{}, func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	changes := make(chan struct{}, 1)
	if s.closed {
		close(changes)
	} else {
		s.subscribers[changes] = struct{}{}
	}
	return changes, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if _, ok := s.subscribers[changes]; ok {
			delete(s.subscribers, changes)
			close(changes)
		}
	}
}

func (s *Service) NewIntent(ctx context.Context) *Intent {
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(s.lifetime, cancel)
	context.AfterFunc(ctx, func() { stop() })
	return &Intent{owner: s, ctx: ctx, cancel: cancel}
}

func (s *Service) validIntent(i *Intent) bool {
	return !s.closed && i != nil && i.owner == s && i.ctx.Err() == nil
}

func (s *Service) provider(id string) (Provider, bool) {
	s.engine.mu.Lock()
	defer s.engine.mu.Unlock()
	state := s.engine.providers[id]
	if state == nil || !state.metadata.Admitted || state.adapter == nil {
		return Provider{}, false
	}
	metadata := state.metadata
	metadata.Route = s.settings.ProviderRoute(id)
	return metadata, true
}

func sameProvider(a, b Provider) bool {
	return a.ID == b.ID && a.Route == b.Route && slices.Equal(a.Recipients, b.Recipients) && a.Admitted == b.Admitted
}

// NewComparison captures bounded permission for one exact, explicitly requested comparison run.
func (s *Service) NewComparison(i *Intent, recipients []string, request Request) (*ComparisonGrant, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refreshNetworkLocked()
	if !s.validIntent(i) {
		return nil, ErrStaleIntent
	}
	if len(recipients) == 0 || len(recipients) > 2 || request.Text == "" || request.Source == "" ||
		request.Source == "auto" || request.Target == "" {
		return nil, &Error{Category: InvalidInput}
	}
	g := &ComparisonGrant{
		intent: i, request: request, providerRevisions: maps.Clone(s.providerRevisions),
		used: make(map[string]bool), failures: make(map[string]bool),
	}
	for _, id := range recipients {
		p, ok := s.provider(id)
		if !ok {
			return nil, &Error{Category: Unavailable}
		}
		if !slices.Contains(s.settings.EnabledProviders, id) {
			return nil, ErrDisabled
		}
		if slices.ContainsFunc(g.providers, func(old Provider) bool { return old.ID == id }) {
			return nil, &Error{Category: InvalidInput}
		}
		candidate := request
		candidate.Provider = id
		if !supports(p, candidate.Source, candidate.Target) {
			return nil, &Error{Category: Unsupported}
		}
		if err := validateRequest(candidate, p); err != nil {
			return nil, normalizeError(err)
		}
		g.providers = append(g.providers, p)
	}
	return g, nil
}

func (s *Service) commit(next Settings) error {
	if err := validateDefault(next); err != nil {
		return err
	}
	if err := saveSettings(s.store, next); err != nil {
		return ErrSave
	}
	previous := s.settings
	s.settings = cloneSettings(next)
	s.revision++
	s.invalidateProvidersLocked(func(id string) bool {
		return previous.ProviderRoute(id) != next.ProviderRoute(id) ||
			slices.Contains(previous.EnabledProviders, id) != slices.Contains(next.EnabledProviders, id)
	})
	s.publishPolicyLocked()
	return nil
}

// SaveProviderDefault stores only the explicitly chosen provider.
func (s *Service) SaveProviderDefault(revision uint64, provider string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || revision != s.revision {
		return ErrStaleIntent
	}
	if _, ok := s.provider(provider); !ok || !slices.Contains(s.settings.EnabledProviders, provider) {
		return &Error{Category: Unavailable}
	}
	next := cloneSettings(s.settings)
	next.DefaultProvider = provider
	return s.commit(next)
}

// SaveAutoTranslate commits only the independent automatic-translation preference.
func (s *Service) SaveAutoTranslate(revision uint64, enabled bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || revision != s.revision {
		return ErrStaleIntent
	}
	if s.settings.AutoTranslate == enabled {
		return nil
	}
	next := cloneSettings(s.settings)
	next.AutoTranslate = enabled
	return s.commit(next)
}

func (s *Service) SetProviderEnabled(revision uint64, provider string, enabled bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || revision != s.revision {
		return ErrStaleIntent
	}
	metadata, ok := s.provider(provider)
	if !ok || !metadata.Admitted {
		return &Error{Category: Unavailable}
	}
	next := cloneSettings(s.settings)
	wasEnabled := slices.Contains(next.EnabledProviders, provider)
	if wasEnabled == enabled {
		return nil
	}
	if enabled {
		next.EnabledProviders = append(next.EnabledProviders, provider)
		if !hasEligibleDefault(next) {
			next.DefaultProvider = provider
		}
	} else {
		next.EnabledProviders = slices.DeleteFunc(next.EnabledProviders, func(id string) bool { return id == provider })
		if next.DefaultProvider == provider {
			next.DefaultProvider = nextEligibleAfter(next, provider)
		}
	}
	return s.commit(next)
}

// SavePreferredLanguages atomically replaces the ordered language policy.
func (s *Service) SavePreferredLanguages(revision uint64, languages []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || revision != s.revision {
		return ErrStaleIntent
	}
	if err := translationlanguage.ValidatePreferences(languages); err != nil {
		return err
	}
	next := cloneSettings(s.settings)
	next.PreferredLanguages = slices.Clone(languages)
	return s.commit(next)
}

func (s *Service) authorized(i *Intent, provider string, grant *ComparisonGrant) error {
	if !s.validIntent(i) {
		return ErrStaleIntent
	}
	p, ok := s.provider(provider)
	if !ok {
		return &Error{Category: Unavailable}
	}
	if !slices.Contains(s.settings.EnabledProviders, provider) {
		return ErrDisabled
	}
	if s.settings.ProviderRoute(provider) == "" {
		return &Error{Category: RouteUnavailable}
	}
	if grant != nil && grant.providerRevisions[provider] != s.providerRevisions[provider] {
		return ErrStaleIntent
	}
	if grant != nil && (grant.intent != i ||
		!slices.ContainsFunc(grant.providers, func(old Provider) bool {
			return old.ID == p.ID && sameProvider(old, p)
		})) {
		return ErrStaleIntent
	}
	return nil
}

type serviceOperation struct {
	provider string
	cancel   context.CancelFunc
}

func (s *Service) Translate(i *Intent, request Request) (Result, error) {
	return s.translate(i, request, nil)
}

func (s *Service) TranslateComparison(i *Intent, grant *ComparisonGrant, request Request) (Result, error) {
	if grant == nil {
		return Result{}, ErrStaleIntent
	}
	return s.translateWithRetry(i, request, grant, false)
}

// RetryComparison explicitly permits one retry for a previously attempted failed item.
func (s *Service) RetryComparison(i *Intent, grant *ComparisonGrant, request Request) (Result, error) {
	if grant == nil {
		return Result{}, ErrStaleIntent
	}
	return s.translateWithRetry(i, request, grant, true)
}

func (s *Service) translate(i *Intent, request Request, grant *ComparisonGrant) (Result, error) {
	return s.translateWithRetry(i, request, grant, false)
}

func (s *Service) translateWithRetry(i *Intent, request Request, grant *ComparisonGrant, retry bool) (Result, error) {
	s.mu.Lock()
	s.refreshNetworkLocked()
	if err := s.authorized(i, request.Provider, grant); err != nil {
		s.mu.Unlock()
		return Result{}, err
	}
	if grant != nil {
		want := grant.request
		if want.Text != request.Text || want.Source != request.Source || want.Target != request.Target ||
			!slices.Equal(want.PreferredLanguages, request.PreferredLanguages) ||
			!slices.ContainsFunc(grant.providers, func(p Provider) bool { return p.ID == request.Provider }) {
			s.mu.Unlock()
			return Result{}, ErrStaleIntent
		}
		if (!retry && grant.used[request.Provider]) ||
			(retry && (!grant.used[request.Provider] || !grant.failures[request.Provider])) {
			s.mu.Unlock()
			return Result{}, ErrStaleIntent
		}
		if retry {
			grant.failures[request.Provider] = false
		} else {
			grant.used[request.Provider] = true
		}
	}
	ctx, cancel := context.WithCancel(i.ctx)
	s.nextOperation++
	id, revision := s.nextOperation, s.providerRevisions[request.Provider]
	route := s.settings.ProviderRoute(request.Provider)
	networkRevision := s.routeNetworkRevision(route)
	ctx = context.WithValue(ctx, operationRouteKey{}, operationRoute{route: route, networkRevision: networkRevision})
	s.operations[id] = serviceOperation{provider: request.Provider, cancel: cancel}
	s.workers.Add(1)
	s.mu.Unlock()
	defer func() {
		cancel()
		s.mu.Lock()
		delete(s.operations, id)
		s.mu.Unlock()
		s.workers.Done()
	}()
	dispatch := func() error {
		s.mu.Lock()
		defer s.mu.Unlock()
		if ctx.Err() != nil || revision != s.providerRevisions[request.Provider] ||
			networkRevision != s.routeNetworkRevision(route) {
			return ErrStaleIntent
		}
		return s.authorized(i, request.Provider, grant)
	}
	result, err := s.engine.translate(ctx, request, dispatch)
	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx.Err() != nil || revision != s.providerRevisions[request.Provider] ||
		networkRevision != s.routeNetworkRevision(route) {
		grantFailure(grant, request.Provider, true)
		return Result{}, &Error{Category: Cancelled}
	}
	grantFailure(grant, request.Provider, err != nil)
	return result, err
}

func grantFailure(grant *ComparisonGrant, provider string, failed bool) {
	if grant != nil {
		grant.failures[provider] = failed
	}
}

func (s *Service) Close() {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.closed = true
		s.cancel()
		for _, operation := range s.operations {
			operation.cancel()
		}
		for ch := range s.subscribers {
			close(ch)
			delete(s.subscribers, ch)
		}
		s.wakeCatalogsLocked()
		s.mu.Unlock()
		if s.networkUnsubscribe != nil {
			s.networkUnsubscribe()
			close(s.networkStop)
			<-s.networkDone
		}
		s.workers.Wait()
		s.engine.Close()
	})
}
