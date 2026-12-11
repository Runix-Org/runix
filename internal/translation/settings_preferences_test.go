package translation

import (
	"context"
	"errors"
)

func (s *serviceSuite) TestStaleLanguageDraftCannotOverwriteExternalDefaults() {
	service, _, _ := s.fixture(DefaultSettings())
	opened := service.Snapshot()
	s.Require().NoError(service.SaveProviderDefault(opened.Revision, "yandex"))
	current := service.Snapshot()
	staleDraft := LanguageDefaults{Source: "auto", Target: "en", ReverseTarget: "ru", AutoReverse: true}
	s.ErrorIs(service.SaveLanguageDefaults(opened.Revision, staleDraft), ErrStaleIntent)
	s.Equal(current.Settings.LanguageDefaults, service.Snapshot().Settings.LanguageDefaults)
}

func (s *serviceSuite) TestAutoTranslateAndProviderEnableCommitIndependently() {
	settings := DefaultSettings()
	settings.EnabledProviders = nil
	settings.AutoTranslate = false
	store := &memoryPreferenceStore{}
	service := newService(store, testEngine(&recordingAdapter{}, newTestOperationClock()), settings)
	s.T().Cleanup(service.Close)

	before := service.Snapshot()
	s.Require().NoError(service.SetProviderEnabled(before.Revision, "yandex", false))
	s.Equal(before, service.Snapshot(), "disabling an already disabled default is a no-op")
	s.Require().NoError(service.SetProviderEnabled(before.Revision, "yandex", true))
	providerEnabled := service.Snapshot()
	s.Equal([]string{"yandex"}, providerEnabled.Settings.EnabledProviders)
	s.Equal("yandex", providerEnabled.Settings.DefaultProvider)

	s.Require().NoError(service.SaveAutoTranslate(providerEnabled.Revision, true))
	autoEnabled := service.Snapshot()
	s.True(autoEnabled.Settings.AutoTranslate)
	s.Equal(providerEnabled.Settings.EnabledProviders, autoEnabled.Settings.EnabledProviders)
	s.ErrorIs(service.SaveAutoTranslate(providerEnabled.Revision, false), ErrStaleIntent)

	store.updateErr = errors.New("read-only storage")
	failed := service.Snapshot()
	s.ErrorIs(service.SaveAutoTranslate(failed.Revision, false), ErrSave)
	s.Equal(failed, service.Snapshot(), "failed persistence must retain committed preferences")
}

func (s *serviceSuite) TestProviderEnablementCommitsDirectlyWithoutSending() {
	settings := DefaultSettings()
	settings.EnabledProviders = nil
	adapter := &recordingAdapter{}
	store := &memoryPreferenceStore{}
	service := newService(store, testEngine(adapter, newTestOperationClock()), settings)
	s.T().Cleanup(service.Close)
	before := service.Snapshot()
	intent := service.NewIntent(context.Background())
	defer intent.Cancel()
	_, err := service.Translate(intent, Request{Provider: "yandex", Source: "en", Target: "ru", Text: "synthetic"})
	s.ErrorIs(err, ErrDisabled)
	s.Empty(adapter.snapshot())
	s.Require().NoError(service.SetProviderEnabled(before.Revision, "yandex", true))
	afterProvider := service.Snapshot()
	s.Contains(afterProvider.Settings.EnabledProviders, "yandex")
	s.Empty(adapter.snapshot())

	store.updateErr = errors.New("read-only storage")
	s.ErrorIs(service.SetProviderEnabled(afterProvider.Revision, "yandex", false), ErrSave)
	s.Equal(afterProvider, service.Snapshot())
	store.updateErr = nil
	s.Require().NoError(service.SetProviderEnabled(afterProvider.Revision, "yandex", false))
	afterDisable := service.Snapshot()
	s.Empty(afterDisable.Settings.EnabledProviders)
	s.Equal("yandex", afterDisable.Settings.DefaultProvider)
	saved, loadErr := loadSettings(store)
	s.Require().NoError(loadErr)
	s.Equal(afterDisable.Settings, saved)
	_, err = service.Translate(intent, request("en", "ru", "synthetic"))
	s.ErrorIs(err, ErrDisabled)
	s.Empty(adapter.snapshot())
	s.Require().NoError(service.SetProviderEnabled(afterDisable.Revision, "yandex", true))
	s.Equal("yandex", service.Snapshot().Settings.DefaultProvider)
	s.Contains(service.Snapshot().Settings.EnabledProviders, "yandex")
	s.Empty(adapter.snapshot())
}
