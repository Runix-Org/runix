package translation

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"

	"runix/internal/confirmation"
	"runix/internal/networksettings"
	"runix/internal/preferences"
)

type serviceSuite struct{ suite.Suite }

func TestServiceSuite(t *testing.T) { suite.Run(t, new(serviceSuite)) }

func (s *serviceSuite) fixture(replies ...adapterReply) (*Service, *recordingAdapter, *memoryPreferenceStore) {
	a := &recordingAdapter{replies: replies}
	store := &memoryPreferenceStore{}
	service := newService(store, testEngine(a, newTestOperationClock()), DefaultSettings())
	s.T().Cleanup(service.Close)
	return service, a, store
}

func (s *serviceSuite) accept(service *Service, i *Intent, comparison bool) *ComparisonGrant {
	var consent *Consent
	var err error
	if comparison {
		consent, err = service.RequireComparisonConsent(i, []string{"yandex"}, request("en", "ru", "secret"))
	} else {
		consent, err = service.RequireConsent(i, []string{"yandex"}, false)
	}
	s.Require().NoError(err)
	grant, err := service.Resolve(consent, confirmation.Confirmed)
	s.Require().NoError(err)
	return grant
}

func (s *serviceSuite) TestConsentPersistsBeforeDispatchAndContainsNoContent() {
	service, a, store := s.fixture(adapterReply{result: exchange{Text: "synthetic-result", Source: "en"}})
	store.root = map[string]json.RawMessage{
		"network": json.RawMessage(`{"mode":"custom","url":"http://proxy.example:8080"}`),
	}
	i := service.NewIntent(context.Background())
	defer i.Cancel()
	req := request("en", "ru", "synthetic-source")
	_, err := service.Translate(i, req)
	s.ErrorIs(err, ErrConsent)
	s.Empty(a.snapshot())
	c, err := service.RequireConsent(i, []string{"yandex"}, false)
	s.Require().NoError(err)
	s.True(c.Notices[0].BypassesProxy)
	s.Equal(RouteDirect, c.Notices[0].EffectiveRoute)
	s.Contains(c.Confirmation("translation-test").Message, "bypasses the application and environment proxies")
	// Public presentation fields cannot alter the captured authorization.
	c.Notices[0].Version = "forged"
	c.Comparison = true
	_, err = service.Resolve(c, confirmation.Confirmed)
	s.Require().NoError(err)
	s.NotEmpty(store.root[settingsKey])
	result, err := service.Translate(i, req)
	s.Require().NoError(err)
	s.Equal("synthetic-result", result.Text)
	s.Equal([]adapterCall{{"en", "ru", "synthetic-source"}}, a.snapshot())
	safe, err := json.Marshal(service.Snapshot())
	s.Require().NoError(err)
	for _, data := range []string{string(safe), string(store.root[settingsKey]), c.Confirmation("test").Message} {
		s.NotContains(data, "synthetic-source")
		s.NotContains(data, "synthetic-result")
		s.NotContains(data, "proxy.example")
	}
	_, err = service.Resolve(c, confirmation.Confirmed)
	s.ErrorIs(err, ErrStaleIntent)
}

func (s *serviceSuite) TestFailedSaveCancelAndReplacedIntentNeverAuthorize() {
	service, a, store := s.fixture()
	i := service.NewIntent(context.Background())
	defer i.Cancel()
	c, err := service.RequireConsent(i, []string{"yandex"}, false)
	s.Require().NoError(err)
	store.updateErr = errors.New("synthetic-private-disk-path")
	_, err = service.Resolve(c, confirmation.Confirmed)
	s.ErrorIs(err, ErrSave)
	s.NotContains(err.Error(), "synthetic-private")
	s.False(service.Snapshot().Settings.CloudEnabled)
	_, err = service.Translate(i, request("en", "ru", "private"))
	s.ErrorIs(err, ErrConsent)
	store.updateErr = nil
	i.Cancel()
	_, err = service.Resolve(c, confirmation.Confirmed)
	s.ErrorIs(err, ErrStaleIntent)
	i = service.NewIntent(context.Background())
	defer i.Cancel()
	c, err = service.RequireConsent(i, []string{"yandex"}, false)
	s.Require().NoError(err)
	_, err = service.Resolve(c, confirmation.Cancelled)
	s.ErrorIs(err, ErrConsent)
	_, err = service.Resolve(c, confirmation.Confirmed)
	s.ErrorIs(err, ErrStaleIntent)
	s.Empty(a.snapshot())
}

func (s *serviceSuite) TestCurrentNoticeAndRecipientEnforcedForOrdinaryAndComparison() {
	for _, comparison := range []bool{false, true} {
		s.Run(map[bool]string{false: "ordinary", true: "comparison"}[comparison], func() {
			service, a, _ := s.fixture()
			i := service.NewIntent(context.Background())
			defer i.Cancel()
			grant := s.accept(service, i, comparison)
			pending, err := service.RequireConsent(i, []string{"yandex"}, comparison)
			s.Require().NoError(err)
			service.engine.mu.Lock()
			p := &service.engine.providers["yandex"].metadata
			p.NoticeVersion = "material-route-policy-v2"
			p.Route = RouteApplication
			p.Recipients = []string{"new.example"}
			service.engine.mu.Unlock()
			_, err = service.Resolve(pending, confirmation.Confirmed)
			s.ErrorIs(err, ErrStaleIntent)
			if comparison {
				_, err = service.TranslateComparison(i, grant, request("en", "ru", "secret"))
			} else {
				_, err = service.Translate(i, request("en", "ru", "secret"))
			}
			s.ErrorIs(err, ErrConsent)
			s.Empty(a.snapshot())
			fresh, err := service.RequireConsent(i, []string{"yandex"}, comparison)
			s.Require().NoError(err)
			s.Equal(RouteApplication, fresh.Notices[0].EffectiveRoute)
			s.False(fresh.Notices[0].BypassesProxy)
		})
	}
}

func (s *serviceSuite) TestComparisonGrantIsSnapshotBoundAndDoesNotAuthorizeOrdinaryRequests() {
	service, a, _ := s.fixture(adapterReply{result: exchange{Text: "result", Source: "en"}})
	i := service.NewIntent(context.Background())
	defer i.Cancel()
	grant := s.accept(service, i, true)
	s.Empty(service.Snapshot().Settings.AcceptedProviderNotices)
	req := request("en", "ru", "secret")
	_, err := service.Translate(i, req)
	s.ErrorIs(err, ErrConsent)
	_, err = service.TranslateComparison(i, &ComparisonGrant{}, req)
	s.ErrorIs(err, ErrConsent)
	other := service.NewIntent(context.Background())
	defer other.Cancel()
	_, err = service.TranslateComparison(other, grant, req)
	s.ErrorIs(err, ErrConsent)
	_, err = service.TranslateComparison(i, grant, request("ru", "en", "mutated"))
	s.ErrorIs(err, ErrConsent)
	result, err := service.TranslateComparison(i, grant, req)
	s.Require().NoError(err)
	s.Equal("result", result.Text)
	_, err = service.TranslateComparison(i, grant, req)
	s.ErrorIs(err, ErrConsent)
	s.Len(a.snapshot(), 1)
}

func (s *serviceSuite) TestComparisonConsentCapturesAndInvalidatesApplicationRouteMode() {
	store := preferences.New(s.T().TempDir())
	manager, err := networksettings.New(store)
	s.Require().NoError(err)
	s.Require().NoError(manager.Save(s.T().Context(), networksettings.Config{
		Mode: "custom", URL: "http://127.0.0.1:8080",
	}, "", false))
	service, err := NewService(store, manager)
	s.Require().NoError(err)
	s.T().Cleanup(func() { service.Close(); manager.Close() })
	snapshot := service.Snapshot()
	s.Require().NoError(service.SetProviderEnabled(snapshot.Revision, "microsoft", true, ""))
	intent := service.NewIntent(s.T().Context())
	defer intent.Cancel()
	consent, err := service.RequireComparisonConsent(intent, []string{"microsoft"}, request("en", "ru", "synthetic"))
	s.Require().NoError(err)
	s.Equal("custom", consent.Notices[0].NetworkMode)
	s.Equal(RouteApplication, consent.Notices[0].EffectiveRoute)
	s.Contains(consent.Confirmation("comparison-test").Message, "Currently uses the configured application proxy")
	s.Require().NoError(manager.Save(s.T().Context(), networksettings.Config{Mode: "direct"}, "", false))
	_, err = service.Resolve(consent, confirmation.Confirmed)
	s.ErrorIs(err, ErrStaleIntent)
	s.False(service.Snapshot().Settings.CloudEnabled)
}

func (s *serviceSuite) TestCloudOffCancelsActiveAndPendingWorkAndClosesSubscriptions() {
	for _, comparison := range []bool{false, true} {
		s.Run(map[bool]string{false: "ordinary", true: "comparison"}[comparison], func() {
			started := make(chan struct{})
			service, a, _ := s.fixture(adapterReply{started: started, release: make(chan struct{})})
			i := service.NewIntent(context.Background())
			defer i.Cancel()
			grant := s.accept(service, i, comparison)
			changes, unsubscribe := service.Subscribe()
			defer unsubscribe()
			done := make(chan error, 1)
			go func() {
				var err error
				if comparison {
					_, err = service.TranslateComparison(i, grant, request("en", "ru", "secret"))
				} else {
					_, err = service.Translate(i, request("en", "ru", "secret"))
				}
				done <- err
			}()
			select {
			case <-started:
			case <-time.After(time.Second):
				s.FailNow("dispatch did not start")
			}
			s.Require().NoError(service.DisableCloud())
			select {
			case err := <-done:
				s.Equal(Cancelled, operationError(err).Category)
			case <-time.After(time.Second):
				s.FailNow("cloud-off did not join cancelled operation")
			}
			<-changes
			_, err := service.Translate(i, request("en", "ru", "secret"))
			s.ErrorIs(err, ErrConsent)
			s.Len(a.snapshot(), 1)
			service.Close()
			_, open := <-changes
			s.False(open)
		})
	}
	// An operation waiting in the shared engine must not send after revocation.
	service, a, _ := s.fixture()
	i := service.NewIntent(context.Background())
	defer i.Cancel()
	s.accept(service, i, false)
	waiting := make(chan struct{})
	clock, ok := service.engine.clock.(*testOperationClock)
	s.Require().True(ok)
	clock.wait = func(ctx context.Context, _ time.Duration) error {
		close(waiting)
		<-ctx.Done()
		return ctx.Err()
	}
	done := make(chan error, 1)
	go func() { _, err := service.Translate(i, request("en", "ru", "pending")); done <- err }()
	select {
	case <-waiting:
	case <-time.After(time.Second):
		s.FailNow("admission wait did not start")
	}
	s.Require().NoError(service.DisableCloud())
	select {
	case err := <-done:
		s.Equal(Cancelled, operationError(err).Category)
	case <-time.After(time.Second):
		s.FailNow("pending operation did not stop")
	}
	s.Empty(a.snapshot())
}

func (s *serviceSuite) TestDefaultsAreExplicitAtomicAndFailWithoutChangingCommittedState() {
	service, a, store := s.fixture()
	before := service.Snapshot()
	i := service.NewIntent(context.Background())
	defer i.Cancel()
	// Merely opening an intent or preparing consent does not persist defaults.
	c, err := service.RequireConsent(i, []string{"yandex"}, false)
	s.Require().NoError(err)
	s.Zero(store.writes)
	invalid := LanguageDefaults{Source: "auto", Target: "ru", ReverseTarget: "ru", AutoReverse: true}
	s.Error(service.SaveLanguageDefaults(before.Revision, invalid))
	s.Equal(before, service.Snapshot())
	languages := LanguageDefaults{Source: "ru", Target: "en", ReverseTarget: "ru", AutoReverse: false}
	s.Require().NoError(service.SaveLanguageDefaults(before.Revision, languages))
	s.Equal(languages, service.Snapshot().Settings.LanguageDefaults)
	s.Equal(before.Settings.AutoTranslate, service.Snapshot().Settings.AutoTranslate)
	_, err = service.Resolve(c, confirmation.Confirmed)
	s.ErrorIs(err, ErrStaleIntent)
	store.updateErr = errors.New("write failed")
	committed := service.Snapshot()
	s.ErrorIs(service.SaveLanguageDefaults(committed.Revision, DefaultSettings().LanguageDefaults), ErrSave)
	s.Equal(committed, service.Snapshot())
	s.Empty(a.snapshot())
}

func (s *serviceSuite) TestProviderAndLanguageDefaultsSaveIndependently() {
	service, _, store := s.fixture()
	before := service.Snapshot()
	languages := LanguageDefaults{Source: "auto", Target: "ru", ReverseTarget: "en", AutoReverse: true}
	s.Require().NoError(service.SaveProviderDefault(before.Revision, "yandex"))
	providerSaved := service.Snapshot()
	s.Equal("yandex", providerSaved.Settings.DefaultProvider)
	s.Equal(before.Settings.LanguageDefaults, providerSaved.Settings.LanguageDefaults)
	s.Equal(before.Settings.AutoTranslate, providerSaved.Settings.AutoTranslate)

	s.Require().NoError(service.SaveLanguageDefaults(providerSaved.Revision, languages))
	languagesSaved := service.Snapshot()
	s.Equal(languages, languagesSaved.Settings.LanguageDefaults)
	s.Equal(providerSaved.Settings.DefaultProvider, languagesSaved.Settings.DefaultProvider)
	s.Equal(providerSaved.Settings.AutoTranslate, languagesSaved.Settings.AutoTranslate)

	s.ErrorIs(service.SaveProviderDefault(before.Revision, "yandex"), ErrStaleIntent)
	committed := service.Snapshot()
	s.Error(service.SaveLanguageDefaults(committed.Revision, LanguageDefaults{
		Source: "auto", Target: "ru", ReverseTarget: "ru", AutoReverse: true,
	}))
	s.Equal(committed, service.Snapshot())
	store.updateErr = errors.New("write failed")
	s.ErrorIs(service.SaveProviderDefault(committed.Revision, "yandex"), ErrSave)
	s.Equal(committed, service.Snapshot())
	s.ErrorIs(service.SaveLanguageDefaults(committed.Revision, languages), ErrSave)
	s.Equal(committed, service.Snapshot())
}

func (s *serviceSuite) TestRealPreferenceStoreRetainsUnrelatedDataAndReloadsConsent() {
	store := preferences.New(s.T().TempDir())
	s.Require().NoError(store.Update(func(root map[string]json.RawMessage) error {
		root["unrelated"] = json.RawMessage(`{"keep":true}`)
		return nil
	}))
	settings, err := loadSettings(store)
	s.Require().NoError(err)
	service := newService(store, testEngine(&recordingAdapter{}, newTestOperationClock()), settings)
	defer service.Close()
	i := service.NewIntent(context.Background())
	defer i.Cancel()
	s.accept(service, i, false)
	reloaded, err := loadSettings(store)
	s.Require().NoError(err)
	s.True(reloaded.CloudEnabled)
	s.Equal(CloudNoticeVersion, reloaded.CloudConsentVersion)
	root, err := store.Read()
	s.Require().NoError(err)
	s.JSONEq(`{"keep":true}`, string(root["unrelated"]))
}

func (s *serviceSuite) TestOldCloudVersionDisabledAndUnavailableRecipientsSendNothing() {
	service, a, _ := s.fixture()
	i := service.NewIntent(context.Background())
	defer i.Cancel()
	s.accept(service, i, false)
	service.settings.CloudConsentVersion = "old-cloud-notice"
	_, err := service.Translate(i, request("en", "ru", "secret"))
	s.ErrorIs(err, ErrConsent)
	service.settings.CloudConsentVersion = CloudNoticeVersion
	service.settings.EnabledProviders = nil
	_, err = service.Translate(i, request("en", "ru", "secret"))
	s.ErrorIs(err, ErrConsent)
	_, err = service.RequireConsent(i, []string{"google"}, false)
	s.Equal(Unavailable, operationError(err).Category)
	_, err = service.RequireConsent(i, []string{"unknown"}, false)
	s.Equal(Unavailable, operationError(err).Category)
	s.Empty(a.snapshot())
}

func (s *serviceSuite) TestNullNoticeMapFailsClosed() {
	store := &memoryPreferenceStore{root: map[string]json.RawMessage{
		settingsKey: json.RawMessage(`{"acceptedProviderNotices":null,"cloudEnabled":true}`),
	}}
	_, err := loadSettings(store)
	s.Error(err)
}
