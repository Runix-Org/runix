package translation

import (
	"context"
	"errors"

	"runix/internal/confirmation"
)

func (s *serviceSuite) TestStaleLanguageDraftCannotOverwriteExternalDefaults() {
	service, _, _ := s.fixture()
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
	s.ErrorIs(service.SetProviderEnabled(before.Revision, "yandex", false, ""), ErrConsent)
	s.Equal(before, service.Snapshot(), "disabling the current default requires a replacement")
	s.Require().NoError(service.SetProviderEnabled(before.Revision, "yandex", true, ""))
	providerEnabled := service.Snapshot()
	s.Equal([]string{"yandex"}, providerEnabled.Settings.EnabledProviders)
	s.Equal("yandex", providerEnabled.Settings.DefaultProvider)
	s.False(providerEnabled.Settings.CloudEnabled)
	s.Empty(providerEnabled.Settings.AcceptedProviderNotices,
		"enabling a provider must not authorize requests")

	s.Require().NoError(service.SaveAutoTranslate(providerEnabled.Revision, true))
	autoEnabled := service.Snapshot()
	s.True(autoEnabled.Settings.AutoTranslate)
	s.False(autoEnabled.Settings.CloudEnabled)
	s.Equal(providerEnabled.Settings.EnabledProviders, autoEnabled.Settings.EnabledProviders)
	s.Empty(autoEnabled.Settings.AcceptedProviderNotices)
	s.ErrorIs(service.SaveAutoTranslate(providerEnabled.Revision, false), ErrStaleIntent)

	store.updateErr = errors.New("read-only storage")
	failed := service.Snapshot()
	s.ErrorIs(service.SaveAutoTranslate(failed.Revision, false), ErrSave)
	s.Equal(failed, service.Snapshot(), "failed persistence must retain committed preferences")
}

func (s *serviceSuite) TestCloudOnlyConsentDoesNotEnableOrAuthorizeAProvider() {
	service, _, _ := s.fixture()
	intent := service.NewIntent(context.Background())
	defer intent.Cancel()
	before := service.Snapshot()
	consent, err := service.RequireCloudConsent(intent)
	s.Require().NoError(err)
	s.Empty(consent.Notices)
	s.Contains(consent.Confirmation("Translation Settings").Message, "Enable cloud translation")
	_, err = service.Resolve(consent, confirmation.Confirmed)
	s.Require().NoError(err)
	after := service.Snapshot()
	s.True(after.Settings.CloudEnabled)
	s.Equal(CloudNoticeVersion, after.Settings.CloudConsentVersion)
	s.Equal(before.Settings.EnabledProviders, after.Settings.EnabledProviders)
	s.Equal(before.Settings.AcceptedProviderNotices, after.Settings.AcceptedProviderNotices)

	s.ErrorIs(service.SetCloudEnabled(before.Revision, false), ErrStaleIntent)
	s.Require().NoError(service.SetCloudEnabled(after.Revision, false))
	s.False(service.Snapshot().Settings.CloudEnabled)
}
