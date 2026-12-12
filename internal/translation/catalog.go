package translation

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"time"

	"runix/internal/networksettings"
	"runix/internal/translationlanguage"
)

const (
	catalogTTL      = 168 * time.Hour
	catalogRetryMin = 15 * time.Minute
	catalogRetryMax = 24 * time.Hour
	catalogFormat   = 1
)

type catalogClock interface {
	Now() time.Time
	WaitUntil(context.Context, time.Time) error
}

func (clock wallClock) WaitUntil(ctx context.Context, due time.Time) error {
	return clock.Wait(ctx, time.Until(due))
}

// A source is installed only with evidence for this exact adapter variant and recipients.
// None of the shipped adapters has a verified dynamic language endpoint.
type catalogSource struct {
	variant    string
	recipients []string
	fetch      func(context.Context, *http.Client) (translationlanguage.Definition, error)
}

type catalogRecord struct {
	Format      int                            `json:"format"`
	Provider    string                         `json:"provider"`
	Variant     string                         `json:"variant"`
	LastSuccess time.Time                      `json:"lastSuccess"`
	NextAttempt time.Time                      `json:"nextAttempt"`
	Failures    uint8                          `json:"failures"`
	Definition  translationlanguage.Definition `json:"capabilities"`
}

type catalogState struct {
	source catalogSource
	record catalogRecord
	wake   chan struct{}
	cancel context.CancelFunc
}

// startCatalogs loads only local files before starting independent provider workers.
// It runs during construction, before the service is exposed to consumers.
func (s *Service) startCatalogs(cache catalogCache, sources map[string]catalogSource, clock catalogClock) {
	s.catalogCache, s.catalogClock = cache, clock
	s.catalogs = make(map[string]*catalogState, len(sources))
	for id, source := range sources {
		state := s.engine.providers[id]
		if state == nil || source.fetch == nil || !validCatalogCacheKey(id+"-"+source.variant) ||
			len(source.recipients) == 0 {
			continue
		}
		record := catalogRecord{
			Format: catalogFormat, Provider: id, Variant: source.variant,
			Definition: state.metadata.Capabilities.Definition(),
		}
		if data, err := cache.load(id + "-" + source.variant); err == nil {
			var saved catalogRecord
			if json.Unmarshal(data, &saved) == nil && saved.Format == catalogFormat &&
				saved.Provider == id && saved.Variant == source.variant && validCatalogTimes(saved, clock.Now()) {
				capabilities, validateErr := translationlanguage.NewCapabilities(saved.Definition)
				if validateErr == nil {
					record = saved
					state.metadata.Capabilities = capabilities
				}
			}
		}
		s.catalogs[id] = &catalogState{source: source, record: record, wake: make(chan struct{}, 1)}
	}
	for id, state := range s.catalogs {
		s.workers.Add(1)
		go s.watchCatalog(id, state)
	}
}

func validCatalogTimes(record catalogRecord, now time.Time) bool {
	return !record.LastSuccess.After(now) && record.Failures <= 8 &&
		(!record.LastSuccess.IsZero() || record.Failures > 0) &&
		(record.Failures != 0 || record.NextAttempt.IsZero())
}

func (s *Service) wakeCatalogsLocked() {
	for id, state := range s.catalogs {
		if state.cancel != nil && (!slices.Contains(s.settings.EnabledProviders, id) || s.closed) {
			state.cancel()
		}
		select {
		case state.wake <- struct{}{}:
		default:
		}
	}
}

func catalogDue(record catalogRecord) time.Time {
	due := record.NextAttempt
	if successDue := record.LastSuccess.Add(catalogTTL); !record.LastSuccess.IsZero() && successDue.After(due) {
		due = successDue
	}
	return due
}

func (s *Service) watchCatalog(id string, state *catalogState) {
	defer s.workers.Done()
	for {
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			return
		}
		enabled := slices.Contains(s.settings.EnabledProviders, id)
		due := catalogDue(state.record)
		s.mu.Unlock()
		if !enabled {
			select {
			case <-s.lifetime.Done():
				return
			case <-state.wake:
			}
			continue
		}
		if due.After(s.catalogClock.Now()) {
			ctx, cancel := context.WithCancel(s.lifetime)
			done := make(chan struct{})
			go func() { defer close(done); _ = s.catalogClock.WaitUntil(ctx, due) }()
			select {
			case <-s.lifetime.Done():
				cancel()
				<-done
				return
			case <-state.wake:
			case <-done:
			}
			cancel()
			<-done
			continue
		}
		s.refreshCatalog(id, state)
	}
}

func (s *Service) refreshCatalog(id string, state *catalogState) {
	s.mu.Lock()
	if s.closed || !slices.Contains(s.settings.EnabledProviders, id) {
		s.mu.Unlock()
		return
	}
	ctx, cancel := context.WithTimeout(s.lifetime, operationTimeout)
	state.cancel = cancel
	route, revision := s.settings.ProviderRoute(id), s.providerRevisions[id]
	networkRevision := s.routeNetworkRevision(route)
	s.mu.Unlock()
	admit := func() error {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.closed || ctx.Err() != nil || revision != s.providerRevisions[id] ||
			!slices.Contains(s.settings.EnabledProviders, id) ||
			networkRevision != s.routeNetworkRevision(route) {
			return &Error{Category: Cancelled}
		}
		return nil
	}
	definition, err := s.fetchCatalog(ctx, state.source, route, networkRevision, admit)
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	var capabilities translationlanguage.Capabilities
	if err == nil {
		capabilities, err = translationlanguage.NewCapabilities(definition)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	defer cancel()
	state.cancel = nil
	if s.closed || ctx.Err() != nil && errors.Is(ctx.Err(), context.Canceled) ||
		!slices.Contains(s.settings.EnabledProviders, id) || revision != s.providerRevisions[id] ||
		networkRevision != s.routeNetworkRevision(route) {
		return
	}
	now := s.catalogClock.Now()
	next := state.record
	if err == nil {
		next.Definition = capabilities.Definition()
		next.LastSuccess, next.NextAttempt, next.Failures = now, time.Time{}, 0
	} else {
		catalogFailure(&next, now, err)
	}
	data, encodeErr := json.Marshal(next)
	if encodeErr == nil {
		encodeErr = s.catalogCache.save(id+"-"+state.source.variant, data)
	}
	if encodeErr != nil {
		// Publication requires durable replacement; disk failures retain the previous snapshot.
		retryAfter := next.NextAttempt
		next = state.record
		catalogFailure(&next, now, encodeErr)
		if retryAfter.After(next.NextAttempt) {
			next.NextAttempt = retryAfter
		}
		err = encodeErr
	}
	state.record = next
	if err == nil {
		s.engine.mu.Lock()
		s.engine.providers[id].metadata.Capabilities = capabilities
		s.engine.mu.Unlock()
		s.catalogRevision++
		s.publishPolicyLocked()
	}
}

func catalogFailure(record *catalogRecord, now time.Time, err error) {
	if record.Failures < 8 {
		record.Failures++
	}
	delay := min(catalogRetryMin<<(record.Failures-1), catalogRetryMax)
	var failure *Error
	if errors.As(err, &failure) && failure.RetryAfter > delay {
		delay = failure.RetryAfter
	}
	// Retry-After can exceed the normal backoff cap and is never shortened.
	record.NextAttempt = now.Add(delay)
}

func (s *Service) fetchCatalog(ctx context.Context, source catalogSource, route Route, revision uint64,
	admit func() error,
) (
	translationlanguage.Definition, error,
) {
	var transport *http.Transport
	switch route {
	case RouteDirect:
		transport, _ = networksettings.NewDirectClient().Transport.(*http.Transport)
	case RouteGlobal:
		if s.network != nil {
			var captured uint64
			var err error
			transport, captured, err = s.network.CaptureGlobal(ctx)
			if err != nil || captured != revision {
				if transport != nil {
					transport.CloseIdleConnections()
				}
				return translationlanguage.Definition{}, &Error{Category: RouteUnavailable}
			}
		}
	case RouteProxy:
		if s.network != nil {
			var captured uint64
			var err error
			transport, captured, err = s.network.CaptureProxy(ctx, source.recipients)
			if err != nil || captured != revision {
				if transport != nil {
					transport.CloseIdleConnections()
				}
				return translationlanguage.Definition{}, &Error{Category: RouteUnavailable}
			}
		}
	}
	if transport == nil {
		return translationlanguage.Definition{}, &Error{Category: RouteUnavailable}
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{
		Transport:     catalogTransport{next: transport, recipients: source.recipients, admit: admit},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	client.Timeout = operationTimeout
	if admit != nil {
		if err := admit(); err != nil {
			return translationlanguage.Definition{}, err
		}
	}
	return source.fetch(ctx, client)
}

type catalogTransport struct {
	next       http.RoundTripper
	recipients []string
	admit      func() error
}

func (t catalogTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if request.Method != http.MethodGet || request.URL.Scheme != "https" || request.URL.User != nil ||
		request.URL.Port() != "" && request.URL.Port() != "443" ||
		!slices.Contains(t.recipients, request.URL.Hostname()) {
		return nil, &Error{Category: Unavailable}
	}
	if t.admit != nil {
		if err := t.admit(); err != nil {
			return nil, err
		}
	}
	response, err := t.next.RoundTrip(request)
	if err != nil {
		return nil, normalizeError(err)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		response.Body.Close()
		if response.StatusCode == http.StatusTooManyRequests {
			return nil, &Error{Category: RateLimited, RetryAfter: parseRetryAfter(response.Header.Get("Retry-After"))}
		}
		return nil, &Error{Category: Network}
	}
	response.Body = &catalogBody{ReadCloser: response.Body, remaining: 1 << 20}
	return response, nil
}

type catalogBody struct {
	io.ReadCloser
	remaining int64
}

func (b *catalogBody) Read(data []byte) (int, error) {
	if len(data) == 0 {
		return 0, nil
	}
	if b.remaining == 0 {
		var extra [1]byte
		n, err := b.ReadCloser.Read(extra[:])
		if n != 0 {
			return 0, &Error{Category: InvalidResponse}
		}
		return 0, err
	}
	if int64(len(data)) > b.remaining {
		data = data[:b.remaining]
	}
	n, err := b.ReadCloser.Read(data)
	b.remaining -= int64(n)
	return n, err
}
