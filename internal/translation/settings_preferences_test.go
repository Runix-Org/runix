package translation

import (
	"context"
	"errors"
)

func (s *serviceSuite) TestStalePreferredLanguageDraftCannotOverwriteOtherSettings() {
	service, _, _ := s.fixture(DefaultSettings())
	opened := service.Snapshot()
	s.Require().NoError(service.SaveProviderDefault(opened.Revision, "yandex"))
	current := service.Snapshot()
	staleDraft := []string{"ru", "en"}
	s.ErrorIs(service.SavePreferredLanguages(opened.Revision, staleDraft), ErrStaleIntent)
	s.Equal(current.Settings.PreferredLanguages, service.Snapshot().Settings.PreferredLanguages)
}

func (s *serviceSuite) TestPreferredLanguagesSaveIsAtomicAndIndependent() {
	settings := DefaultSettings()
	store := &memoryPreferenceStore{}
	service := newService(store, testEngine(&recordingAdapter{}, newTestOperationClock()), settings)
	s.T().Cleanup(service.Close)

	before := service.Snapshot()
	providerDefault := before.Settings.DefaultProvider
	autoTranslate := before.Settings.AutoTranslate
	s.Require().NoError(service.SavePreferredLanguages(before.Revision, []string{"ru", "en", "nl", "de"}))
	saved := service.Snapshot()
	s.Equal([]string{"ru", "en", "nl", "de"}, saved.Settings.PreferredLanguages)
	s.Equal(providerDefault, saved.Settings.DefaultProvider)
	s.Equal(autoTranslate, saved.Settings.AutoTranslate)
	s.ErrorIs(service.SavePreferredLanguages(before.Revision, []string{"ja"}), ErrStaleIntent)
	s.Equal(saved, service.Snapshot())

	store.updateErr = errors.New("read-only storage")
	s.ErrorIs(service.SavePreferredLanguages(saved.Revision, []string{"ja", "fr"}), ErrSave)
	s.Equal(saved, service.Snapshot(), "failed full-list persistence retains committed state")
	store.updateErr = nil
	s.Error(service.SavePreferredLanguages(saved.Revision, []string{}))
	s.Equal(saved, service.Snapshot())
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
	s.Empty(afterDisable.Settings.DefaultProvider)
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
