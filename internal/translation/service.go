package translation

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"runix/internal/confirmation"
	"runix/internal/networksettings"
	"runix/internal/preferences"
)

const CloudNoticeVersion = "translation-cloud-v1"

var (
	ErrConsent     = errors.New("review and accept the current translation notice")
	ErrStaleIntent = errors.New("this translation choice is no longer current")
	ErrSave        = errors.New("could not save translation settings; try again")
)

// Snapshot contains only committed settings and a content-free change revision.
type Snapshot struct {
	Revision uint64
	Settings Settings
}

// Notice is safe to present or inspect: it contains no text, proxy address or credentials.
type Notice struct {
	Provider, Name, Version string
	Recipients              []string
	TermsURL, PrivacyURL    string
	Route, EffectiveRoute   Route
	NetworkMode             string
	BypassesProxy           bool
	Experimental            bool
}

// Intent belongs to one session revision or settings action. Cancel it before replacing that intent.
// It intentionally holds neither translation content nor a content hash.
type Intent struct {
	owner  *Service
	ctx    context.Context
	cancel context.CancelFunc
}

func (i *Intent) Cancel() { i.cancel() }

// Consent exposes notice metadata, but authorization uses its private captured snapshot.
type Consent struct {
	CloudVersion      string
	Notices           []Notice
	Comparison        bool
	intent            *Intent
	revision          uint64
	providers         []Provider
	notices           []Notice
	comparison        bool
	comparisonRequest Request
	networkMode       string
	resolved          bool
}

// ComparisonGrant permits each captured recipient once for this exact run, never ordinary requests.
type ComparisonGrant struct {
	consent  *Consent
	used     map[string]bool
	failures map[string]bool
}

// Service is the sole product dispatch and translation preference owner. Engine is a lower-level component.
// Changes are coalesced wake-ups; each subscriber reads Snapshot after a wake-up.
type Service struct {
	mu                 sync.Mutex
	committed          atomic.Pointer[Snapshot]
	store              preferenceStore
	engine             *Engine
	network            *networksettings.Manager
	settings           Settings
	revision           uint64
	closed             bool
	lifetime           context.Context
	cancel             context.CancelFunc
	operations         map[uint64]context.CancelFunc
	nextOperation      uint64
	subscribers        map[chan struct{}]struct{}
	workers            sync.WaitGroup
	closeOnce          sync.Once
	networkUnsubscribe func()
	networkStop        chan struct{}
	networkDone        chan struct{}
}

func NewService(store *preferences.Store, network *networksettings.Manager) (*Service, error) {
	if store == nil || network == nil {
		return nil, ErrSave
	}
	settings, err := loadSettings(store)
	if err != nil {
		return nil, err
	}
	engine, err := NewEngine(network.Client())
	if err != nil {
		return nil, err
	}
	service := newService(store, engine, settings)
	service.network = network
	changes, unsubscribe := network.SubscribeConfig()
	service.networkUnsubscribe = unsubscribe
	service.networkStop = make(chan struct{})
	service.networkDone = make(chan struct{})
	go service.watchNetwork(changes)
	return service, nil
}

func newService(store preferenceStore, engine *Engine, settings Settings) *Service {
	ctx, cancel := context.WithCancel(context.Background())
	s := &Service{
		store: store, engine: engine, settings: cloneSettings(settings), revision: 1,
		lifetime: ctx, cancel: cancel, operations: make(map[uint64]context.CancelFunc),
		subscribers: make(map[chan struct{}]struct{}),
	}
	s.committed.Store(&Snapshot{Revision: s.revision, Settings: s.settings})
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
			if !s.closed {
				s.revision++
				s.committed.Store(&Snapshot{Revision: s.revision, Settings: cloneSettings(s.settings)})
				for _, cancel := range s.operations {
					cancel()
				}
				for ch := range s.subscribers {
					select {
					case ch <- struct{}{}:
					default:
					}
				}
			}
			s.mu.Unlock()
		case <-s.networkStop:
			return
		}
	}
}

func (s *Service) Snapshot() Snapshot {
	snapshot := s.committed.Load()
	return Snapshot{Revision: snapshot.Revision, Settings: cloneSettings(snapshot.Settings)}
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
	return state.metadata, true
}

func notice(p Provider) Notice {
	return Notice{
		Provider: p.ID, Name: p.Name, Version: p.NoticeVersion,
		Recipients: slices.Clone(p.Recipients), TermsURL: p.TermsURL, PrivacyURL: p.PrivacyURL,
		Route: p.Route, EffectiveRoute: p.Route, BypassesProxy: p.Route == RouteDirect, Experimental: p.Experimental,
	}
}

// RequireConsent captures current notices. Comparison always requires explicit run confirmation,
// including recipients already accepted for ordinary translation.
func (s *Service) RequireConsent(i *Intent, providers []string, comparison bool) (*Consent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.validIntent(i) {
		return nil, ErrStaleIntent
	}
	if len(providers) == 0 || len(providers) > 2 {
		return nil, &Error{Category: InvalidInput}
	}
	c := &Consent{
		CloudVersion: CloudNoticeVersion, Comparison: comparison,
		intent: i, revision: s.revision, comparison: comparison, networkMode: s.networkModeLocked(),
	}
	for _, id := range providers {
		p, ok := s.provider(id)
		if !ok {
			return nil, &Error{Category: Unavailable}
		}
		if slices.ContainsFunc(c.providers, func(other Provider) bool { return other.ID == id }) {
			return nil, &Error{Category: InvalidInput}
		}
		if comparison && !slices.Contains(s.settings.EnabledProviders, id) {
			return nil, ErrConsent
		}
		c.providers = append(c.providers, p)
		providerNotice := notice(p)
		if p.Route == RouteApplication {
			providerNotice.NetworkMode = c.networkMode
			if c.networkMode == "direct" {
				providerNotice.EffectiveRoute = RouteDirect
			}
		}
		c.notices = append(c.notices, providerNotice)
		providerNotice.Recipients = slices.Clone(providerNotice.Recipients)
		c.Notices = append(c.Notices, providerNotice)
	}
	return c, nil
}

// RequireComparisonConsent binds recipients to one exact known-pair request snapshot.
func (s *Service) RequireComparisonConsent(i *Intent, providers []string, request Request) (*Consent, error) {
	if request.Text == "" || request.Source == "" || request.Target == "" || request.AutoReverse {
		return nil, &Error{Category: InvalidInput}
	}
	c, err := s.RequireConsent(i, providers, true)
	if err != nil {
		return nil, err
	}
	for _, provider := range c.providers {
		candidate := request
		candidate.Provider = provider.ID
		if !supports(provider, candidate.Source, candidate.Target) {
			return nil, &Error{Category: Unsupported}
		}
		if err := validateRequest(candidate, provider); err != nil {
			return nil, normalizeError(err)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.currentConsent(c) {
		return nil, ErrStaleIntent
	}
	c.comparisonRequest = request
	return c, nil
}

// RequireCloudConsent captures the current cloud notice without admitting or authorizing a provider.
func (s *Service) RequireCloudConsent(i *Intent) (*Consent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.validIntent(i) {
		return nil, ErrStaleIntent
	}
	return &Consent{CloudVersion: CloudNoticeVersion, intent: i, revision: s.revision}, nil
}

// Confirmation builds a plain-text request for the shared presenter. Caller context must be the intent context.
func (c *Consent) Confirmation(source string) confirmation.Request {
	var message strings.Builder
	if len(c.providers) == 0 {
		message.WriteString("Enable cloud translation to send text to experimental no-key services. " +
			"These services process your text and may stop working. " +
			"Auto Translate sends typed, pasted or supplied text " +
			"after a pause when enabled. Turn off cloud translation in Translation Settings to stop new requests. " +
			"Text already sent cannot be retracted.")
	} else {
		message.WriteString("Send text to the named cloud services in experimental no-key mode. " +
			"These services process your text and may stop working. " +
			"Auto Translate sends typed, pasted or supplied text " +
			"after a pause when enabled. Turn off cloud translation in Translation Settings to stop new requests. " +
			"Text already sent cannot be retracted.")
	}
	for _, p := range c.notices {
		message.WriteString("\n" + p.Name + ": " + strings.Join(p.Recipients, ", ") + ". ")
		if p.Route == RouteDirect {
			message.WriteString("Connects directly and bypasses the application and environment proxies.")
		} else {
			message.WriteString("Follows the committed application network setting, without an alternate route. ")
			switch p.NetworkMode {
			case "direct":
				message.WriteString("Currently connects directly.")
			case "custom":
				message.WriteString("Currently uses the configured application proxy.")
			case "system":
				message.WriteString("Currently follows the system network setting.")
			}
		}
		message.WriteString(" Terms: " + p.TermsURL + " Privacy: " + p.PrivacyURL)
	}

	if c.comparison {
		message.WriteString(" This confirmation permits only this comparison run.")
	}
	return confirmation.Request{
		Kind: confirmation.Warning, Title: "Enable cloud translation?",
		Message: message.String(), ConfirmLabel: "Enable", CancelLabel: "Cancel", Source: source,
		Icon: confirmation.WarningIcon, InitialAction: confirmation.CancelAction,
	}
}

func (c *Consent) Context() context.Context { return c.intent.ctx }

func sameNotice(a, b Provider) bool {
	return a.ID == b.ID && a.NoticeVersion == b.NoticeVersion && a.Route == b.Route &&
		slices.Equal(a.Recipients, b.Recipients) && a.TermsURL == b.TermsURL && a.PrivacyURL == b.PrivacyURL &&
		a.Experimental == b.Experimental
}

func (s *Service) currentConsent(c *Consent) bool {
	if c == nil || !s.validIntent(c.intent) || c.revision != s.revision {
		return false
	}
	for _, old := range c.providers {
		current, ok := s.provider(old.ID)
		if !ok || !sameNotice(current, old) {
			return false
		}
	}
	return !s.hasApplicationRoute(c) || c.networkMode == s.networkModeLocked()
}

func (s *Service) hasApplicationRoute(c *Consent) bool {
	for _, provider := range c.providers {
		if provider.Route == RouteApplication {
			return true
		}
	}
	return false
}

func (s *Service) networkModeLocked() string {
	if s.network == nil {
		return ""
	}
	return s.network.ModeSnapshot()
}

// Resolve persists ordinary authorization before success. Comparison grants do not persist provider permissions.
func (s *Service) Resolve(c *Consent, outcome confirmation.Outcome) (*ComparisonGrant, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.currentConsent(c) || c.resolved {
		return nil, ErrStaleIntent
	}
	if c.comparison && c.comparisonRequest.Text == "" {
		return nil, ErrConsent
	}
	if outcome != confirmation.Confirmed {
		c.intent.Cancel()
		return nil, ErrConsent
	}
	next := cloneSettings(s.settings)
	next.CloudEnabled = true
	next.CloudConsentVersion = CloudNoticeVersion
	if !c.comparison {
		for _, p := range c.providers {
			next.AcceptedProviderNotices[p.ID] = p.NoticeVersion
			if !slices.Contains(next.EnabledProviders, p.ID) {
				next.EnabledProviders = append(next.EnabledProviders, p.ID)
			}
		}
	}
	if settingsEqual(s.settings, next) {
		c.revision = s.revision
		c.resolved = true
		if c.comparison {
			return &ComparisonGrant{consent: c, used: make(map[string]bool), failures: make(map[string]bool)}, nil
		}
		return nil, nil
	}
	if err := s.commit(next); err != nil {
		return nil, err
	}
	c.revision = s.revision
	c.resolved = true
	if c.comparison {
		return &ComparisonGrant{consent: c, used: make(map[string]bool), failures: make(map[string]bool)}, nil
	}
	return nil, nil
}

func settingsEqual(a, b Settings) bool { return reflect.DeepEqual(a, b) }

func (s *Service) commit(next Settings) error {
	if err := saveSettings(s.store, next); err != nil {
		return ErrSave
	}
	s.settings = cloneSettings(next)
	s.revision++
	s.committed.Store(&Snapshot{Revision: s.revision, Settings: s.settings})
	// Every committed policy/default change invalidates pending/active work and captured confirmations.
	for _, cancel := range s.operations {
		cancel()
	}
	for ch := range s.subscribers {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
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

// SetProviderEnabled commits provider choice without granting consent.
func (s *Service) SetProviderEnabled(revision uint64, provider string, enabled bool, replacement string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || revision != s.revision {
		return ErrStaleIntent
	}
	if enabled {
		p, ok := s.provider(provider)
		if !ok || !p.Admitted {
			return &Error{Category: Unavailable}
		}

		if slices.Contains(s.settings.EnabledProviders, provider) {
			return nil
		}
		next := cloneSettings(s.settings)
		next.EnabledProviders = append(next.EnabledProviders, provider)
		return s.commit(next)
	}
	next := cloneSettings(s.settings)
	if provider == next.DefaultProvider {
		if replacement == provider || !slices.Contains(next.EnabledProviders, replacement) {
			return ErrConsent
		}
		if _, ok := s.provider(replacement); !ok {
			return &Error{Category: Unavailable}
		}
		next.DefaultProvider = replacement
	}
	if !slices.Contains(next.EnabledProviders, provider) {
		return nil
	}
	next.EnabledProviders = slices.DeleteFunc(next.EnabledProviders, func(id string) bool { return id == provider })
	delete(next.AcceptedProviderNotices, provider)
	return s.commit(next)
}

// SaveLanguageDefaults stores only preferred language choices, never actual result directions.
func (s *Service) SaveLanguageDefaults(revision uint64, languages LanguageDefaults) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || revision != s.revision {
		return ErrStaleIntent
	}
	if err := validateLanguages(languages); err != nil {
		return err
	}
	next := cloneSettings(s.settings)
	next.LanguageDefaults = languages
	return s.commit(next)
}

// DisableCloud revokes both ordinary and comparison work after the durable commit point.
func (s *Service) DisableCloud() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrStaleIntent
	}
	next := cloneSettings(s.settings)
	next.CloudEnabled = false
	return s.commit(next)
}

// SetCloudEnabled commits cloud-off immediately and requires consent to turn it on.
func (s *Service) SetCloudEnabled(revision uint64, enabled bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || revision != s.revision {
		return ErrStaleIntent
	}
	if s.settings.CloudEnabled == enabled {
		return nil
	}
	if enabled {
		return ErrConsent
	}
	next := cloneSettings(s.settings)
	next.CloudEnabled = false
	return s.commit(next)
}

// DisableProvider requires an explicit replacement when disabling the saved default.
func (s *Service) DisableProvider(revision uint64, provider, replacement string) error {
	return s.SetProviderEnabled(revision, provider, false, replacement)
}

func (s *Service) authorized(i *Intent, provider string, grant *ComparisonGrant) error {
	if !s.validIntent(i) {
		return ErrStaleIntent
	}
	p, ok := s.provider(provider)
	if !ok {
		return &Error{Category: Unavailable}
	}
	if !s.settings.CloudEnabled || s.settings.CloudConsentVersion != CloudNoticeVersion ||
		!slices.Contains(s.settings.EnabledProviders, provider) {
		return ErrConsent
	}
	if grant == nil {
		if s.settings.AcceptedProviderNotices[provider] != p.NoticeVersion {
			return ErrConsent
		}
	} else {
		if grant.consent == nil || grant.consent.intent != i || !grant.consent.comparison ||
			!s.currentConsent(grant.consent) ||
			!slices.ContainsFunc(grant.consent.providers, func(old Provider) bool { return sameNotice(old, p) }) {
			return ErrConsent
		}
	}
	return nil
}

func (s *Service) Translate(i *Intent, request Request) (Result, error) {
	return s.translate(i, request, nil)
}

func (s *Service) TranslateComparison(i *Intent, grant *ComparisonGrant, request Request) (Result, error) {
	if grant == nil {
		return Result{}, ErrConsent
	}
	return s.translateWithRetry(i, request, grant, false)
}

// RetryComparison explicitly permits one retry for a previously attempted failed item.
func (s *Service) RetryComparison(i *Intent, grant *ComparisonGrant, request Request) (Result, error) {
	if grant == nil {
		return Result{}, ErrConsent
	}
	return s.translateWithRetry(i, request, grant, true)
}

func (s *Service) translate(i *Intent, request Request, grant *ComparisonGrant) (Result, error) {
	return s.translateWithRetry(i, request, grant, false)
}

func (s *Service) translateWithRetry(i *Intent, request Request, grant *ComparisonGrant, retry bool) (Result, error) {
	s.mu.Lock()
	if err := s.authorized(i, request.Provider, grant); err != nil {
		s.mu.Unlock()
		return Result{}, err
	}
	if grant != nil {
		want := grant.consent.comparisonRequest
		if !grant.consent.resolved || want.Text == "" || want.Text != request.Text || want.Source != request.Source ||
			want.Target != request.Target || want.AutoReverse != request.AutoReverse ||
			want.ReverseTarget != request.ReverseTarget ||
			!slices.ContainsFunc(grant.consent.providers, func(p Provider) bool { return p.ID == request.Provider }) {
			s.mu.Unlock()
			return Result{}, ErrConsent
		}
		if (!retry && grant.used[request.Provider]) ||
			(retry && (!grant.used[request.Provider] || !grant.failures[request.Provider])) {
			s.mu.Unlock()
			return Result{}, ErrConsent
		}
		if retry {
			grant.failures[request.Provider] = false
		} else {
			grant.used[request.Provider] = true
		}
	}
	ctx, cancel := context.WithCancel(i.ctx)
	s.nextOperation++
	id, revision := s.nextOperation, s.revision
	s.operations[id] = cancel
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
		if ctx.Err() != nil || revision != s.revision {
			return ErrStaleIntent
		}
		return s.authorized(i, request.Provider, grant)
	}
	result, err := s.engine.translate(ctx, request, dispatch)
	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx.Err() != nil || revision != s.revision {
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
		for _, cancel := range s.operations {
			cancel()
		}
		for ch := range s.subscribers {
			close(ch)
			delete(s.subscribers, ch)
		}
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
