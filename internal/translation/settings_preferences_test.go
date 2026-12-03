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
	s.ErrorIs(service.SetProviderEnabled(before.Revision, "yandex", false, ""), ErrDisabled)
	s.Equal(before, service.Snapshot(), "disabling the current default requires a replacement")
	s.Require().NoError(service.SetProviderEnabled(before.Revision, "yandex", true, ""))
	providerEnabled := service.Snapshot()
	s.Equal([]string{"yandex"}, providerEnabled.Settings.EnabledProviders)
	s.Equal("yandex", providerEnabled.Settings.DefaultProvider)
	s.False(providerEnabled.Settings.CloudEnabled)

	s.Require().NoError(service.SaveAutoTranslate(providerEnabled.Revision, true))
	autoEnabled := service.Snapshot()
	s.True(autoEnabled.Settings.AutoTranslate)
	s.False(autoEnabled.Settings.CloudEnabled)
	s.Equal(providerEnabled.Settings.EnabledProviders, autoEnabled.Settings.EnabledProviders)
	s.ErrorIs(service.SaveAutoTranslate(providerEnabled.Revision, false), ErrStaleIntent)

	store.updateErr = errors.New("read-only storage")
	failed := service.Snapshot()
	s.ErrorIs(service.SaveAutoTranslate(failed.Revision, false), ErrSave)
	s.Equal(failed, service.Snapshot(), "failed persistence must retain committed preferences")
}

func (s *serviceSuite) TestCloudAndProviderControlsCommitDirectlyWithoutSending() {
	settings := DefaultSettings()
	settings.EnabledProviders = nil
	adapter := &recordingAdapter{}
	service := newService(&memoryPreferenceStore{}, testEngine(adapter, newTestOperationClock()), settings)
	s.T().Cleanup(service.Close)
	before := service.Snapshot()
	intent := service.NewIntent(context.Background())
	defer intent.Cancel()
	_, err := service.Translate(intent, Request{Provider: "yandex", Source: "en", Target: "ru", Text: "synthetic"})
	s.ErrorIs(err, ErrDisabled)
	s.Empty(adapter.snapshot())
	s.Require().NoError(service.SetCloudEnabled(before.Revision, true))
	afterCloud := service.Snapshot()
	s.True(afterCloud.Settings.CloudEnabled)
	s.Equal(before.Settings.EnabledProviders, afterCloud.Settings.EnabledProviders)
	s.Equal(before.Settings.DefaultProvider, afterCloud.Settings.DefaultProvider)
	s.Empty(adapter.snapshot())
	s.Require().NoError(service.SetProviderEnabled(afterCloud.Revision, "yandex", true, ""))
	afterProvider := service.Snapshot()
	s.Contains(afterProvider.Settings.EnabledProviders, "yandex")
	s.True(afterProvider.Settings.CloudEnabled)
	s.Empty(adapter.snapshot())
}
