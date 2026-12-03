package translation

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
)

type serviceSuite struct{ suite.Suite }

func TestServiceSuite(t *testing.T) { suite.Run(t, new(serviceSuite)) }

func (s *serviceSuite) fixture(settings Settings, replies ...adapterReply) (
	*Service, *recordingAdapter, *memoryPreferenceStore,
) {
	a := &recordingAdapter{replies: replies}
	store := &memoryPreferenceStore{}
	engine := newEngine(map[string]adapter{"yandex": a, "microsoft": a}, newTestOperationClock())
	service := newService(store, engine, settings)
	s.T().Cleanup(service.Close)
	return service, a, store
}

func enabledSettings() Settings {
	settings := DefaultSettings()
	settings.CloudEnabled = true
	return settings
}

func (s *serviceSuite) TestEnabledProviderSendsWithoutSavedNoticeOrPersistingContent() {
	service, a, store := s.fixture(enabledSettings(), adapterReply{
		result: exchange{Text: "synthetic-result", Source: "en"},
	})
	intent := service.NewIntent(context.Background())
	defer intent.Cancel()
	request := request("en", "ru", "synthetic-source")
	result, err := service.Translate(intent, request)
	s.Require().NoError(err)
	s.Equal("synthetic-result", result.Text)
	s.Equal([]adapterCall{{"en", "ru", "synthetic-source"}}, a.snapshot())
	safe, err := json.Marshal(service.Snapshot())
	s.Require().NoError(service.SaveAutoTranslate(service.Snapshot().Revision, false))
	s.Require().NoError(err)
	for _, data := range []string{string(safe), string(store.root[settingsKey])} {
		s.NotContains(data, "synthetic-source")
		s.NotContains(data, "synthetic-result")
	}
}

func (s *serviceSuite) TestCloudAndProviderOffRejectBeforeProviderDispatch() {
	service, a, _ := s.fixture(DefaultSettings())
	intent := service.NewIntent(context.Background())
	defer intent.Cancel()
	_, err := service.Translate(intent, request("en", "ru", "deferred"))
	s.ErrorIs(err, ErrDisabled)
	s.Empty(a.snapshot())
	settings := enabledSettings()
	settings.EnabledProviders = nil
	service2, a2, _ := s.fixture(settings)
	intent2 := service2.NewIntent(context.Background())
	defer intent2.Cancel()
	_, err = service2.Translate(intent2, request("en", "ru", "corrective"))
	s.ErrorIs(err, ErrDisabled)
	s.Empty(a2.snapshot())
}

func (s *serviceSuite) TestDirectPreferenceWritesAndFailedWriteRetention() {
	service, a, store := s.fixture(DefaultSettings())
	before := service.Snapshot()
	store.updateErr = errors.New("synthetic save failure")
	s.ErrorIs(service.SetCloudEnabled(before.Revision, true), ErrSave)
	s.Equal(before, service.Snapshot())
	store.updateErr = nil
	s.Require().NoError(service.SetCloudEnabled(before.Revision, true))
	afterCloud := service.Snapshot()
	s.True(afterCloud.Settings.CloudEnabled)
	s.Equal(before.Settings.EnabledProviders, afterCloud.Settings.EnabledProviders)
	store.updateErr = errors.New("synthetic save failure")
	s.ErrorIs(service.SetProviderEnabled(afterCloud.Revision, "microsoft", true, ""), ErrSave)
	s.Equal(afterCloud, service.Snapshot())
	store.updateErr = nil
	s.Require().NoError(service.SetProviderEnabled(afterCloud.Revision, "microsoft", true, ""))
	afterProvider := service.Snapshot()
	s.Contains(afterProvider.Settings.EnabledProviders, "microsoft")
	s.Equal(before.Settings.DefaultProvider, afterProvider.Settings.DefaultProvider)
	store.updateErr = errors.New("synthetic-private-disk-path")
	s.ErrorIs(service.SetCloudEnabled(afterProvider.Revision, false), ErrSave)
	s.Equal(afterProvider, service.Snapshot())
	s.NotContains(ErrSave.Error(), "synthetic-private")
	s.Empty(a.snapshot())
}

func (s *serviceSuite) TestComparisonCapturesRecipientsAndAllowsOnlyExactFailedRetry() {
	service, a, _ := s.fixture(enabledSettings(),
		adapterReply{err: &Error{Category: Network}},
		adapterReply{result: exchange{Text: "retried", Source: "en"}},
	)
	intent := service.NewIntent(context.Background())
	defer intent.Cancel()
	request := request("en", "ru", "captured")
	grant, err := service.NewComparison(intent, []string{"yandex"}, request)
	s.Require().NoError(err)
	changed := request
	changed.Text = "different"
	_, err = service.TranslateComparison(intent, grant, changed)
	s.ErrorIs(err, ErrStaleIntent)
	_, err = service.TranslateComparison(intent, grant, request)
	s.Equal(Network, operationError(err).Category)
	result, err := service.RetryComparison(intent, grant, request)
	s.Require().NoError(err)
	s.Equal("retried", result.Text)
	_, err = service.RetryComparison(intent, grant, request)
	s.ErrorIs(err, ErrStaleIntent)
	s.Equal([]adapterCall{{"en", "ru", "captured"}, {"en", "ru", "captured"}}, a.snapshot())
}

func (s *serviceSuite) TestComparisonRejectsInvalidRecipientsAndAutoSourceBeforeDispatch() {
	service, a, _ := s.fixture(enabledSettings())
	intent := service.NewIntent(context.Background())
	defer intent.Cancel()
	request := request("auto", "ru", "captured")
	_, err := service.NewComparison(intent, []string{"yandex"}, request)
	s.Error(err)
	request.Source = "en"
	_, err = service.NewComparison(intent, []string{"yandex", "yandex"}, request)
	s.Error(err)
	s.Empty(a.snapshot())
}

func (s *serviceSuite) disable(service *Service, providerOnly bool) {
	s.T().Helper()
	if providerOnly {
		s.Require().NoError(service.SetProviderEnabled(service.Snapshot().Revision, "yandex", false, "microsoft"))
	} else {
		s.Require().NoError(service.DisableCloud())
	}
}

func (s *serviceSuite) TestDisablingCloudOrProviderCancelsAdmissionWaitAndPreventsDeferredSend() {
	for _, providerOnly := range []bool{false, true} {
		s.Run(map[bool]string{false: "cloud", true: "provider"}[providerOnly], func() {
			settings := enabledSettings()
			settings.EnabledProviders = []string{"yandex", "microsoft"}
			service, a, _ := s.fixture(settings, adapterReply{result: exchange{Text: "first result", Source: "en"}})
			intent := service.NewIntent(context.Background())
			defer intent.Cancel()
			_, err := service.Translate(intent, request("en", "ru", "first"))
			s.Require().NoError(err)
			clock, ok := service.engine.clock.(*testOperationClock)
			s.Require().True(ok)
			waiting := make(chan struct{})
			clock.mu.Lock()
			clock.wait = func(ctx context.Context, _ time.Duration) error {
				close(waiting)
				<-ctx.Done()
				return ctx.Err()
			}
			clock.mu.Unlock()
			done := make(chan error, 1)
			go func() {
				_, translateErr := service.Translate(intent, request("en", "ru", "deferred"))
				done <- translateErr
			}()
			<-waiting
			s.disable(service, providerOnly)
			select {
			case err = <-done:
				s.Error(err)
			case <-time.After(time.Second):
				s.FailNow("disabled operation did not stop")
			}
			s.Equal([]adapterCall{{"en", "ru", "first"}}, a.snapshot())
		})
	}
}

func (s *serviceSuite) TestDisablingCloudOrProviderCancelsActiveAutoBeforeCorrection() {
	for _, providerOnly := range []bool{false, true} {
		s.Run(map[bool]string{false: "cloud", true: "provider"}[providerOnly], func() {
			settings := enabledSettings()
			settings.EnabledProviders = []string{"yandex", "microsoft"}
			started := make(chan struct{})
			service, a, _ := s.fixture(settings, adapterReply{
				result: exchange{Text: "same", Source: "ru"}, started: started, release: make(chan struct{}),
			})
			intent := service.NewIntent(context.Background())
			defer intent.Cancel()
			done := make(chan error, 1)
			go func() {
				_, err := service.Translate(intent, Request{
					Provider: "yandex", Source: "auto", Target: "ru", ReverseTarget: "en",
					AutoReverse: true, Text: "same",
				})
				done <- err
			}()
			<-started
			s.disable(service, providerOnly)
			select {
			case err := <-done:
				s.Error(err)
			case <-time.After(time.Second):
				s.FailNow("active operation did not stop")
			}
			s.Equal([]adapterCall{{"auto", "ru", "same"}}, a.snapshot())
		})
	}
}

func (s *serviceSuite) TestComparisonRejectsReplacedIntentSettingsAndExcessRecipients() {
	settings := enabledSettings()
	settings.EnabledProviders = []string{"yandex", "microsoft"}
	service, a, store := s.fixture(settings)
	intent := service.NewIntent(context.Background())
	defer intent.Cancel()
	request := request("en", "ru", "captured")
	_, err := service.NewComparison(intent, []string{"yandex", "microsoft", "google"}, request)
	s.Error(err)
	grant, err := service.NewComparison(intent, []string{"microsoft"}, request)
	s.Require().NoError(err)
	other := service.NewIntent(context.Background())
	defer other.Cancel()
	request.Provider = "microsoft"
	_, err = service.TranslateComparison(other, grant, request)
	s.ErrorIs(err, ErrStaleIntent)
	s.Empty(store.root, "capturing comparison must not write preferences")
	s.Require().NoError(service.SaveAutoTranslate(service.Snapshot().Revision, false))
	_, err = service.TranslateComparison(intent, grant, request)
	s.ErrorIs(err, ErrStaleIntent)
	s.Empty(a.snapshot())
}
