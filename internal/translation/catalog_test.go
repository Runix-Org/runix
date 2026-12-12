package translation

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"runix/internal/networksettings"
	"runix/internal/secretstorage"
	"runix/internal/translationlanguage"
)

type catalogSuite struct{ suite.Suite }

func TestCatalogSuite(t *testing.T) { suite.Run(t, new(catalogSuite)) }

type catalogTestClock struct {
	mu      sync.Mutex
	now     time.Time
	changed chan struct{}
}

func newCatalogClock() *catalogTestClock {
	return &catalogTestClock{now: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), changed: make(chan struct{})}
}

func (c *catalogTestClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *catalogTestClock) advance(delay time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(delay)
	close(c.changed)
	c.changed = make(chan struct{})
}

func (c *catalogTestClock) WaitUntil(ctx context.Context, due time.Time) error {
	for {
		c.mu.Lock()
		now, changed := c.now, c.changed
		c.mu.Unlock()
		if !now.Before(due) {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-changed:
		}
	}
}

func smallCatalog() translationlanguage.Definition {
	return translationlanguage.Definition{
		SourceCodes: map[string]string{"en": "en", "ru": "ru"},
		TargetCodes: map[string]string{"en": "en", "ru": "ru"}, AutoTargets: []string{"en", "ru"},
	}
}

func (s *catalogSuite) service(cache catalogCache, clock *catalogTestClock, settings Settings,
	sources map[string]catalogSource,
) (*Service, *recordingAdapter) {
	a := &recordingAdapter{replies: []adapterReply{{result: exchange{Text: "translated", Source: "en"}}}}
	if settings.ProviderRoutes == nil {
		settings.ProviderRoutes = make(map[string]json.RawMessage)
	}
	if _, exists := settings.ProviderRoutes["yandex"]; !exists {
		settings.ProviderRoutes["yandex"], _ = json.Marshal(RouteDirect)
	}
	if _, exists := settings.ProviderRoutes["google"]; !exists {
		settings.ProviderRoutes["google"], _ = json.Marshal(RouteDirect)
	}
	service := newService(&memoryPreferenceStore{}, newEngine(map[string]adapter{"yandex": a, "google": a},
		newTestOperationClock()), settings)
	service.startCatalogs(cache, sources, clock)
	s.T().Cleanup(service.Close)
	return service, a
}

func fakeCatalog(fetch func(context.Context, *http.Client) (translationlanguage.Definition, error)) catalogSource {
	return catalogSource{variant: "fixture-v1", recipients: []string{"catalog.invalid"}, fetch: fetch}
}

func catalogProvider(service *Service, id string) Provider {
	for _, provider := range service.Providers() {
		if provider.ID == id {
			return provider
		}
	}
	return Provider{}
}

func (s *catalogSuite) eventually(condition func() bool) {
	s.T().Helper()
	s.Require().Eventually(condition, time.Second, time.Millisecond)
}

func (s *catalogSuite) record(service *Service, id string) catalogRecord {
	service.mu.Lock()
	defer service.mu.Unlock()
	return service.catalogs[id].record
}

func (s *catalogSuite) TestOfflineFallbackPersistenceAndExpiry() {
	cache, clock := catalogCache{root: s.T().TempDir()}, newCatalogClock()
	started, release := make(chan struct{}, 4), make(chan struct{}, 4)
	var calls atomic.Int32
	source := fakeCatalog(func(ctx context.Context, _ *http.Client) (translationlanguage.Definition, error) {
		calls.Add(1)
		started <- struct{}{}
		select {
		case <-ctx.Done():
			return translationlanguage.Definition{}, ctx.Err()
		case <-release:
			return smallCatalog(), nil
		}
	})
	settings := DefaultSettings()
	service, _ := s.service(cache, clock, settings, map[string]catalogSource{"yandex": source})
	<-started
	s.True(catalogProvider(service, "yandex").Capabilities.SupportsTarget("fr"))
	policy := service.Snapshot()
	release <- struct{}{}
	s.eventually(func() bool { return service.Snapshot().CatalogRevision == 1 })
	s.Equal(policy.Revision, service.Snapshot().Revision)
	s.Equal(policy.ProviderRevisions, service.Snapshot().ProviderRevisions)
	s.False(catalogProvider(service, "yandex").Capabilities.SupportsTarget("fr"))
	first := s.record(service, "yandex").LastSuccess
	// Stale local data remains available while the long-running worker refreshes it.
	clock.advance(catalogTTL)
	select {
	case <-started:
	case <-time.After(time.Second):
		s.FailNow("scheduled catalog refresh did not start")
	}
	s.True(catalogProvider(service, "yandex").Capabilities.SupportsPair("en", "ru"))
	for range 3 {
		service.mu.Lock()
		service.wakeCatalogsLocked()
		service.mu.Unlock()
	}
	s.Equal(int32(2), calls.Load())
	release <- struct{}{}
	s.eventually(func() bool { return service.Snapshot().CatalogRevision == 2 })
	s.True(s.record(service, "yandex").LastSuccess.After(first))
	service.Close()
	settings.EnabledProviders = nil
	reopened, _ := s.service(cache, clock, settings, map[string]catalogSource{"yandex": source})
	s.True(catalogProvider(reopened, "yandex").Capabilities.SupportsPair("en", "ru"))
	s.False(catalogProvider(reopened, "yandex").Capabilities.SupportsTarget("fr"))
	clock.advance(catalogTTL + time.Hour)
	s.Require().NoError(reopened.SetProviderEnabled(reopened.Snapshot().Revision, "yandex", true))
	select {
	case <-started:
	case <-time.After(time.Second):
		s.FailNow("overdue startup refresh did not start")
	}
	release <- struct{}{}
	s.eventually(func() bool { return reopened.Snapshot().CatalogRevision == 1 })
}

func (s *catalogSuite) TestProvidersRefreshIndependentlyAndDisableJoins() {
	clock := newCatalogClock()
	started, cancelled := make(chan struct{}, 2), make(chan struct{}, 2)
	blocked := fakeCatalog(func(ctx context.Context, _ *http.Client) (translationlanguage.Definition, error) {
		started <- struct{}{}
		<-ctx.Done()
		cancelled <- struct{}{}
		return translationlanguage.Definition{}, ctx.Err()
	})
	var googleCalls atomic.Int32
	google := fakeCatalog(func(context.Context, *http.Client) (translationlanguage.Definition, error) {
		googleCalls.Add(1)
		return smallCatalog(), nil
	})
	settings := DefaultSettings()
	settings.EnabledProviders = []string{"yandex", "google"}
	service, _ := s.service(catalogCache{root: s.T().TempDir()}, clock, settings,
		map[string]catalogSource{"yandex": blocked, "google": google})
	<-started
	s.eventually(func() bool { return googleCalls.Load() == 1 && service.Snapshot().CatalogRevision == 1 })
	s.True(catalogProvider(service, "yandex").Capabilities.SupportsTarget("fr"))
	s.False(catalogProvider(service, "google").Capabilities.SupportsTarget("fr"))
	s.Require().NoError(service.SetProviderEnabled(service.Snapshot().Revision, "yandex", false))
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		s.FailNow("disabled refresh did not cancel")
	}
	s.Require().NoError(service.SetProviderEnabled(service.Snapshot().Revision, "yandex", true))
	select {
	case <-started:
	case <-time.After(time.Second):
		s.FailNow("enabled refresh did not start")
	}
	service.Close()
	select {
	case <-cancelled:
	default:
		s.FailNow("shutdown returned before refresh joined")
	}
	s.Equal(int32(1), googleCalls.Load())
}

func (s *catalogSuite) TestFailuresPreserveSnapshotSuccessAndPersistBackoff() {
	cache, clock := catalogCache{root: s.T().TempDir()}, newCatalogClock()
	var fail atomic.Bool
	var calls atomic.Int32
	source := fakeCatalog(func(context.Context, *http.Client) (translationlanguage.Definition, error) {
		calls.Add(1)
		if fail.Load() {
			return translationlanguage.Definition{}, &Error{Category: RateLimited, RetryAfter: 48 * time.Hour}
		}
		return smallCatalog(), nil
	})
	service, _ := s.service(cache, clock, DefaultSettings(), map[string]catalogSource{"yandex": source})
	s.eventually(func() bool { return service.Snapshot().CatalogRevision == 1 })
	first := s.record(service, "yandex").LastSuccess
	fail.Store(true)
	clock.advance(catalogTTL)
	s.eventually(func() bool { return s.record(service, "yandex").Failures == 1 })
	record := s.record(service, "yandex")
	s.Equal(first, record.LastSuccess)
	s.Equal(clock.Now().Add(48*time.Hour), record.NextAttempt)
	s.True(catalogProvider(service, "yandex").Capabilities.SupportsTarget("ru"))
	service.Close()
	reopened, _ := s.service(cache, clock, DefaultSettings(), map[string]catalogSource{"yandex": source})
	s.Equal(record.NextAttempt, s.record(reopened, "yandex").NextAttempt)
	clock.advance(47 * time.Hour)
	s.Equal(int32(2), calls.Load())
	clock.advance(time.Hour)
	s.eventually(func() bool { return s.record(reopened, "yandex").Failures == 2 })
	s.Equal(first, s.record(reopened, "yandex").LastSuccess)
	for range 20 {
		catalogFailure(&record, clock.Now(), errors.New("offline"))
	}
	s.Equal(clock.Now().Add(catalogRetryMax), record.NextAttempt)
}

func (s *catalogSuite) TestInvalidRefreshAndPersistenceFailureKeepBuiltin() {
	for _, mode := range []string{"empty", "mapping", "offline", "disk"} {
		s.Run(mode, func() {
			cache := catalogCache{root: s.T().TempDir()}
			if mode == "disk" {
				cache.root = ""
			}
			clock := newCatalogClock()
			source := fakeCatalog(func(context.Context, *http.Client) (translationlanguage.Definition, error) {
				definition := smallCatalog()
				switch mode {
				case "empty":
					definition.TargetCodes = nil
				case "mapping":
					definition.SourceCodes["unknown-invalid"] = "xx"
				case "offline":
					return definition, errors.New("offline")
				}
				return definition, nil
			})
			service, _ := s.service(cache, clock, DefaultSettings(), map[string]catalogSource{"yandex": source})
			s.eventually(func() bool { return s.record(service, "yandex").Failures == 1 })
			s.Zero(service.Snapshot().CatalogRevision)
			s.True(s.record(service, "yandex").LastSuccess.IsZero())
			s.Equal(clock.Now().Add(catalogRetryMin), s.record(service, "yandex").NextAttempt)
			s.True(catalogProvider(service, "yandex").Capabilities.SupportsTarget("fr"))
		})
	}
}

func (s *catalogSuite) TestInvalidLocalCacheFallsBackWithoutConfigWrites() {
	for _, mode := range []string{"corrupt", "format", "provider", "variant", "empty", "unknown"} {
		s.Run(mode, func() {
			cache, clock := catalogCache{root: s.T().TempDir()}, newCatalogClock()
			record := catalogRecord{
				Format: catalogFormat, Provider: "yandex", Variant: "fixture-v1",
				LastSuccess: clock.Now(), Definition: smallCatalog(),
			}
			switch mode {
			case "format":
				record.Format++
			case "provider":
				record.Provider = "google"
			case "variant":
				record.Variant = "other"
			case "empty":
				record.Definition.TargetCodes = nil
			case "unknown":
				record.Definition.TargetCodes["not-a-language"] = "xx"
			}
			data, err := json.Marshal(record)
			s.Require().NoError(err)
			if mode == "corrupt" {
				data = []byte("{")
			}
			s.Require().NoError(cache.save("yandex-fixture-v1", data))
			settings := DefaultSettings()
			settings.EnabledProviders = nil
			source := fakeCatalog(func(context.Context, *http.Client) (translationlanguage.Definition, error) {
				s.Fail("disabled source fetched")
				return smallCatalog(), nil
			})
			service, _ := s.service(cache, clock, settings, map[string]catalogSource{"yandex": source})
			s.True(catalogProvider(service, "yandex").Capabilities.SupportsTarget("fr"))
			store, ok := service.store.(*memoryPreferenceStore)
			s.Require().True(ok)
			s.Zero(store.writes)
		})
	}
}

func (s *catalogSuite) TestProxyUnavailableDefersWithoutFetchingOrDirectFallback() {
	settings := DefaultSettings()
	settings.ProviderRoutes = map[string]json.RawMessage{"yandex": json.RawMessage(`"proxy"`)}
	var calls atomic.Int32
	source := fakeCatalog(func(context.Context, *http.Client) (translationlanguage.Definition, error) {
		calls.Add(1)
		return smallCatalog(), nil
	})
	service, _ := s.service(
		catalogCache{root: s.T().TempDir()}, newCatalogClock(), settings, map[string]catalogSource{"yandex": source},
	)
	s.eventually(func() bool { return s.record(service, "yandex").Failures == 1 })
	s.Zero(calls.Load())
	s.Zero(service.Snapshot().CatalogRevision)
	s.True(catalogProvider(service, "yandex").Capabilities.SupportsTarget("fr"))
}

func (s *catalogSuite) TestStaticSourcesStayDormantAndViewsOnlyReadLocalData() {
	root := filepath.Join(s.T().TempDir(), "unused-cache")
	service, adapter := s.service(catalogCache{root: root}, newCatalogClock(), DefaultSettings(), nil)
	intent := service.NewIntent(s.T().Context())
	defer intent.Cancel()
	for _, provider := range service.Providers() {
		items := LanguageChoices(provider, true, "ru")
		s.NotEmpty(items)
		_ = LanguageChoices(provider, false, "auto")
	}
	session := NewSession(service)
	session.Open("")
	session.End()
	session.Close()
	s.Empty(service.catalogs)
	s.Empty(adapter.snapshot())
	_, err := os.Stat(root)
	s.True(os.IsNotExist(err))
	store, ok := service.store.(*memoryPreferenceStore)
	s.Require().True(ok)
	s.Zero(store.writes)
}

func (s *catalogSuite) TestRefreshPreservesReadyCopyButRechecksSwapAndNewSends() {
	started, release := make(chan struct{}), make(chan struct{})
	source := fakeCatalog(func(ctx context.Context, _ *http.Client) (translationlanguage.Definition, error) {
		close(started)
		select {
		case <-ctx.Done():
			return translationlanguage.Definition{}, ctx.Err()
		case <-release:
		}
		definition := smallCatalog()
		delete(definition.TargetCodes, "en")
		definition.AutoTargets = []string{"ru"}
		return definition, nil
	})
	settings := DefaultSettings()
	settings.AutoTranslate = false
	service, adapter := s.service(
		catalogCache{root: s.T().TempDir()}, newCatalogClock(), settings, map[string]catalogSource{"yandex": source},
	)
	<-started
	session := NewSession(service)
	defer session.Close()
	session.Open("original")
	choices := session.View().Choices
	choices.Source = "en"
	choices.Target = "ru"
	session.Choose(choices)
	s.Require().NoError(session.TranslateNow(session.View().Identity))
	s.eventually(func() bool { return session.View().State == Ready })
	before, policy := session.View(), service.Snapshot()
	close(release)
	s.eventually(func() bool { return service.Snapshot().CatalogRevision == 1 && !session.View().CanSwap })
	after := session.View()
	s.Equal(before.Identity, after.Identity)
	s.Equal(Ready, after.State)
	s.Equal(before.Result, after.Result)
	text, err := session.CopyTranslation(after.Identity)
	s.Require().NoError(err)
	s.Equal("translated", text)
	s.Error(session.Swap(after.Identity))
	s.Equal(policy.Revision, service.Snapshot().Revision)
	intent := service.NewIntent(s.T().Context())
	defer intent.Cancel()
	_, err = service.Translate(intent, request("ru", "en", "other"))
	s.Equal(Unsupported, operationError(err).Category)
	s.Equal([]adapterCall{{"en", "ru", "original"}}, adapter.snapshot())
}

func (s *catalogSuite) TestCatalogTransportBoundsRecipientsBodiesAndRetryAfter() {
	calls := 0
	transport := catalogTransport{recipients: []string{"catalog.invalid"}, next: roundTripFunc(func(
		request *http.Request,
	) (*http.Response, error) {
		calls++
		if request.URL.Path == "/rate" {
			result := response(http.StatusTooManyRequests, "private upstream body")
			result.Header.Set("Retry-After", "172800")
			return result, nil
		}
		return response(http.StatusOK, strings.Repeat("x", catalogCacheMaxBytes+1)), nil
	})}
	for _, target := range []string{
		"http://catalog.invalid/", "https://other.invalid/", "https://catalog.invalid:444/",
	} {
		request, err := http.NewRequestWithContext(s.T().Context(), http.MethodGet, target, nil)
		s.Require().NoError(err)
		result, roundTripErr := transport.RoundTrip(request)
		if result != nil {
			s.Require().NoError(result.Body.Close())
		}
		err = roundTripErr
		s.Error(err)
	}
	s.Zero(calls)
	request, err := http.NewRequestWithContext(s.T().Context(), http.MethodGet, "https://catalog.invalid/rate", nil)
	s.Require().NoError(err)
	result, err := transport.RoundTrip(request)
	if result != nil {
		s.Require().NoError(result.Body.Close())
	}
	s.Equal(RateLimited, operationError(err).Category)
	s.Equal(48*time.Hour, operationError(err).RetryAfter)
	s.NotContains(err.Error(), "private")
	request, err = http.NewRequestWithContext(s.T().Context(), http.MethodGet, "https://catalog.invalid/large", nil)
	s.Require().NoError(err)
	result, err = transport.RoundTrip(request)
	s.Require().NoError(err)
	defer result.Body.Close()
	_, err = io.ReadAll(result.Body)
	s.Error(err)
	s.Equal(2, calls)
}

func (s *catalogSuite) TestGlobalCatalogUsesCapturedCustomNetworkTransport() {
	var proxyTarget string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxyTarget = r.Host
		w.WriteHeader(http.StatusForbidden)
	}))
	defer proxy.Close()
	store := networkPreferences(s.T())
	manager := testNetworkManager(s.T(), store)
	config := networksettings.Config{Mode: "custom", URL: proxy.URL}
	s.Require().NoError(manager.Save(s.T().Context(), config, "", false))
	service := newService(&memoryPreferenceStore{}, newEngine(nil, newTestOperationClock()), DefaultSettings())
	service.network = manager
	defer service.Close()
	defer manager.Close()
	source := fakeCatalog(func(ctx context.Context, client *http.Client) (translationlanguage.Definition, error) {
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://catalog.invalid/catalog", nil)
		if err != nil {
			return translationlanguage.Definition{}, err
		}
		response, err := client.Do(request)
		if err != nil {
			return translationlanguage.Definition{}, err
		}
		defer response.Body.Close()
		return smallCatalog(), nil
	})
	_, err := service.fetchCatalog(s.T().Context(), source, RouteGlobal, manager.PolicyRevision(), nil)
	s.Error(err)
	s.Equal("catalog.invalid:443", proxyTarget)
}

func (s *catalogSuite) TestUnavailableCredentialsNeverOpenBackgroundAccessOrFetch() {
	values := &memoryPreferenceStore{root: map[string]json.RawMessage{
		"network": json.RawMessage(`{"mode":"custom","url":"http://127.0.0.1:3128","username":"fixture"}`),
	}}
	secrets, err := secretstorage.New(values)
	s.Require().NoError(err)
	defer secrets.Close()
	manager, err := networksettings.New(values, secrets)
	s.Require().Error(err) // The saved proxy intentionally has no matching credential reference.
	s.Require().NotNil(manager)
	defer manager.Close()
	service, _ := s.service(catalogCache{root: s.T().TempDir()}, newCatalogClock(), DefaultSettings(), nil)
	service.network = manager
	calls := 0
	source := fakeCatalog(func(context.Context, *http.Client) (translationlanguage.Definition, error) {
		calls++
		return smallCatalog(), nil
	})
	ctx, cancel := context.WithTimeout(s.T().Context(), 5*time.Millisecond)
	defer cancel()
	_, err = service.fetchCatalog(ctx, source, RouteProxy, manager.PolicyRevision(), nil)
	s.Equal(RouteUnavailable, operationError(err).Category)
	s.Zero(calls)
}
