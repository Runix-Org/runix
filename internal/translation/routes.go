package translation

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"sync"

	"runix/internal/deepltranslate"
	"runix/internal/networksettings"
)

// RouteStatus separates saved route intent from configuration, never a reachability claim.
type RouteStatus struct {
	Route                         Route
	Label, Reason, SettingsAnchor string
}

func (s *Service) RouteStatus(id string) RouteStatus {
	snapshot := s.Snapshot()
	status := RouteStatus{Route: snapshot.Settings.ProviderRoute(id), Label: "Unavailable"}
	switch status.Route {
	case RouteDirect:
		status.Label = "Direct"
	case RouteGlobal:
		status.Label = "Global network settings"
	case RouteProxy:
		status.SettingsAnchor = "general#proxy-mode"
		if s.network == nil {
			status.Reason = "Configure a proxy in General Settings."
			return status
		}
		var recipients []string
		for _, p := range Providers() {
			if p.ID == id {
				recipients = p.Recipients
				break
			}
		}
		policy := s.network.ProxyStatus(recipients)
		status.Reason = policy.Reason
		if policy.Mode == "custom" {
			status.SettingsAnchor = "general#proxy-configure"
		}
		if policy.Reason == "" {
			if policy.Mode == "system" {
				status.Label = "Proxy via environment"
			} else {
				status.Label = "Proxy via custom"
			}
		}
	default:
		status.Reason = "This saved route is not supported. Choose Direct or Global network settings."
	}
	return status
}

// Providers projects committed routes onto independent admission metadata.
func (s *Service) Providers() []Provider {
	settings := s.Snapshot().Settings
	providers := builtinProviders()
	s.engine.mu.Lock()
	defer s.engine.mu.Unlock()
	for i := range providers {
		providers[i].Route = settings.ProviderRoute(providers[i].ID)
		if state := s.engine.providers[providers[i].ID]; state != nil {
			providers[i].Capabilities = state.metadata.Capabilities
		}
		providers[i].Capabilities = providers[i].Capabilities.Clone()
	}
	return providers
}

// SaveProviderRoute atomically replaces just one explicitly chosen route.
func (s *Service) SaveProviderRoute(revision uint64, provider string, route Route) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || revision != s.revision {
		return ErrStaleIntent
	}
	if (Settings{}).ProviderRoute(provider) == "" {
		return &Error{Category: Unavailable}
	}
	if route != RouteDirect && route != RouteGlobal {
		return &Error{Category: InvalidInput}
	}
	next := cloneSettings(s.settings)
	if next.ProviderRoutes == nil {
		next.ProviderRoutes = make(map[string]json.RawMessage)
	}
	next.invalidRoutes = nil
	next.ProviderRoutes[provider], _ = json.Marshal(route)
	if err := saveSettingsUpdate(s.store, next, provider); err != nil {
		return ErrSave
	}
	s.settings = next
	s.revision++
	s.invalidateProvidersLocked(func(id string) bool { return id == provider })
	s.publishPolicyLocked()
	return nil
}

func (s *Service) invalidateProvidersLocked(affected func(string) bool) {
	for id := range s.providerRevisions {
		if affected(id) {
			s.providerRevisions[id]++
			if catalog := s.catalogs[id]; catalog != nil && catalog.cancel != nil {
				catalog.cancel()
			}
			if state := s.engine.providers[id]; state != nil {
				if routed, ok := state.adapter.(*routedAdapter); ok {
					routed.invalidate()
				}
			}
		}
	}
	for _, operation := range s.operations {
		if affected(operation.provider) {
			operation.cancel()
		}
	}
}

func (s *Service) publishPolicyLocked() {
	s.committed.Store(&Snapshot{
		Revision: s.revision, Settings: cloneSettings(s.settings),
		ProviderRevisions: maps.Clone(s.providerRevisions),
		CatalogRevision:   s.catalogRevision,
	})
	s.wakeCatalogsLocked()
	for ch := range s.subscribers {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

type (
	operationRoute struct {
		route           Route
		networkRevision uint64
	}
	operationRouteKey struct{}
)

type routedAdapter struct {
	mu         sync.Mutex
	provider   Provider
	network    *networksettings.Manager
	cached     adapter
	cleanup    func()
	capture    operationRoute
	active     int
	stale      bool
	generation uint64
}

// Invalidation cannot close a transport still serving a canceled operation.
func (a *routedAdapter) invalidate() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.stale = true
	a.generation++
	if a.active == 0 {
		a.closeLocked()
	}
}

func (a *routedAdapter) closeLocked() {
	if a.cleanup != nil {
		a.cleanup()
	}
	a.cached, a.cleanup = nil, nil
}

func (a *routedAdapter) translate(ctx context.Context, source, target, text string) (exchange, error) {
	capture, ok := ctx.Value(operationRouteKey{}).(operationRoute)
	if !ok {
		capture = operationRoute{route: a.provider.Route, networkRevision: a.network.PolicyRevision()}
	}
	a.mu.Lock()
	if a.cached == nil || a.stale || a.capture != capture {
		a.closeLocked()
		generation := a.generation
		a.mu.Unlock()
		candidate, cleanup, err := a.build(ctx, capture)
		if err != nil {
			return exchange{}, err
		}
		a.mu.Lock()
		if ctx.Err() != nil || generation != a.generation {
			a.mu.Unlock()
			cleanup()
			return exchange{}, &Error{Category: Cancelled}
		}
		a.cached, a.cleanup, a.capture, a.stale = candidate, cleanup, capture, false
	}
	current := a.cached
	a.active++
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		a.active--
		if a.stale && a.active == 0 {
			a.closeLocked()
		}
		a.mu.Unlock()
	}()
	return current.translate(ctx, source, target, text)
}

func (a *routedAdapter) build(ctx context.Context, capture operationRoute) (adapter, func(), error) {
	var transport *http.Transport
	switch capture.route {
	case RouteDirect:
		base := networksettings.NewDirectClient()
		transport, _ = base.Transport.(*http.Transport)
	case RouteGlobal:
		if a.network == nil {
			return nil, nil, &Error{Category: RouteUnavailable}
		}
		var revision uint64
		var err error
		transport, revision, err = a.network.CaptureGlobal(ctx)
		if err != nil || revision != capture.networkRevision {
			if transport != nil {
				transport.CloseIdleConnections()
			}
			if ctx.Err() != nil {
				return nil, nil, normalizeError(ctx.Err())
			}
			return nil, nil, &Error{Category: RouteUnavailable}
		}
	case RouteProxy:
		var revision uint64
		var err error
		transport, revision, err = a.network.CaptureProxy(ctx, a.provider.Recipients)
		if err != nil || revision != capture.networkRevision {
			if transport != nil {
				transport.CloseIdleConnections()
			}
			if ctx.Err() != nil {
				return nil, nil, normalizeError(ctx.Err())
			}
			return nil, nil, &Error{Category: RouteUnavailable}
		}
	default:
		return nil, nil, &Error{Category: RouteUnavailable}
	}
	if transport == nil {
		return nil, nil, &Error{Category: RouteUnavailable}
	}
	if capture.route == RouteProxy {
		proxy := transport.Proxy
		transport.Proxy = func(req *http.Request) (*url.URL, error) {
			if a.network.PolicyRevision() != capture.networkRevision {
				return nil, &Error{Category: Cancelled}
			}
			if proxy != nil {
				return proxy(req)
			}
			return nil, nil // A captured SOCKS transport routes through its DialContext.
		}
	}
	cleanup := transport.CloseIdleConnections
	if a.provider.ID == "deepl" {
		client, err := deepltranslate.New(transport)
		if err != nil {
			cleanup()
			return nil, nil, &Error{Category: Unavailable}
		}
		return &deepLAdapter{client: client}, func() { client.Close(); cleanup() }, nil
	}
	candidate, err := makeAdapter(a.provider.ID, &http.Client{Transport: transport})
	if err != nil {
		cleanup()
		return nil, nil, err
	}
	return candidate, cleanup, nil
}

type deepLAdapter struct{ client *deepltranslate.Client }

func (a *deepLAdapter) translate(ctx context.Context, source, target, text string) (exchange, error) {
	result, err := a.client.Translate(ctx, source, target, text)
	if err == nil {
		return exchange{Text: result.Text, Source: result.Source}, nil
	}
	if ctx.Err() != nil {
		return exchange{}, normalizeError(ctx.Err())
	}
	var safe *deepltranslate.Error
	if errors.As(err, &safe) {
		switch Category(safe.Kind) {
		case InvalidInput, TooLong, InvalidResponse, Network, Cancelled, Timeout, AccessDenied, RateLimited:
			return exchange{}, &Error{Category: Category(safe.Kind), RetryAfter: safe.RetryAfter}
		}
	}
	return exchange{}, &Error{Category: Network}
}
