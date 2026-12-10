package translation

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/suite"
)

type memoryPreferenceStore struct {
	root      map[string]json.RawMessage
	writes    int
	updateErr error
}

func (s *memoryPreferenceStore) Read() (map[string]json.RawMessage, error) {
	copyRoot := make(map[string]json.RawMessage, len(s.root))
	for key, value := range s.root {
		copyRoot[key] = append(json.RawMessage(nil), value...)
	}
	return copyRoot, nil
}

func (s *memoryPreferenceStore) Update(update func(map[string]json.RawMessage) error) error {
	s.writes++
	if s.updateErr != nil {
		return s.updateErr
	}
	root, err := s.Read()
	if err != nil {
		return err
	}
	if err := update(root); err != nil {
		return err
	}
	s.root = root
	return nil
}

type PreferencesSuite struct{ suite.Suite }

func TestPreferencesSuite(t *testing.T) { suite.Run(t, new(PreferencesSuite)) }

func (s *PreferencesSuite) TestDefaultsLoadWithoutWriting() {
	store := &memoryPreferenceStore{root: map[string]json.RawMessage{"other": json.RawMessage(`1`)}}
	settings, err := loadSettings(store)
	s.Require().NoError(err)
	s.Equal(DefaultSettings(), settings)
	s.Zero(store.writes)
	s.Equal(json.RawMessage(`1`), store.root["other"])
}

func (s *PreferencesSuite) TestSavePreservesUnknownRootAndNestedKeys() {
	store := &memoryPreferenceStore{root: map[string]json.RawMessage{
		"other":       json.RawMessage(`{"keep":true}`),
		"translation": json.RawMessage(`{"futureOption":{"enabled":true},"sourceLanguage":"auto"}`),
	}}
	settings := DefaultSettings()
	settings.Target = "en"
	settings.ReverseTarget = "ru"
	s.Require().NoError(saveSettings(store, settings))
	var rootValue, nested map[string]json.RawMessage
	s.Require().NoError(json.Unmarshal(store.root["other"], &rootValue))
	s.True(json.Valid(store.root["other"]))
	s.Require().NoError(json.Unmarshal(store.root["translation"], &nested))
	s.Equal(json.RawMessage(`{"enabled":true}`), nested["futureOption"])
	s.Equal(json.RawMessage(`{"keep":true}`), store.root["other"])
	loaded, err := loadSettings(store)
	s.Require().NoError(err)
	s.Equal(settings, loaded)
}

func (s *PreferencesSuite) TestMalformedFieldReturnsChoicesAndError() {
	store := &memoryPreferenceStore{root: map[string]json.RawMessage{
		"translation": json.RawMessage(`{"sourceLanguage":"fr","targetLanguage":false,` +
			`"defaultProvider":"removed-provider"}`),
	}}
	settings, err := loadSettings(store)
	s.Require().Error(err)
	s.Equal("fr", settings.Source)
	s.Equal(DefaultSettings().Target, settings.Target)
	s.Equal("removed-provider", settings.DefaultProvider)
	s.Zero(store.writes)
}

func (s *PreferencesSuite) TestUnavailableIDsAndInvalidLanguageChoicesRemainVisible() {
	store := &memoryPreferenceStore{root: map[string]json.RawMessage{
		"translation": json.RawMessage(`{"sourceLanguage":"fr","targetLanguage":"de",` +
			`"reverseTargetLanguage":"de","defaultProvider":"gone","enabledProviders":["gone"]}`),
	}}
	settings, err := loadSettings(store)
	s.Require().NoError(err)
	s.Equal("fr", settings.Source)
	s.Equal("de", settings.Target)
	s.Empty(settings.DefaultProvider)
	s.Equal([]string{"gone"}, settings.EnabledProviders)
	s.Equal(1, store.writes)
}

func (s *PreferencesSuite) TestFailedSaveKeepsDiskAndReturnsSafeError() {
	store := &memoryPreferenceStore{
		root:      map[string]json.RawMessage{"translation": json.RawMessage(`{"defaultProvider":"old"}`)},
		updateErr: errors.New("private storage detail"),
	}
	before := append(json.RawMessage(nil), store.root["translation"]...)
	err := saveSettings(store, DefaultSettings())
	s.Require().Error(err)
	s.NotContains(err.Error(), "private storage detail")
	s.Equal(before, store.root["translation"])
}

func (s *PreferencesSuite) TestLanguageValidationAllowsExplicitSameLanguage() {
	s.NoError(validateLanguages(LanguageDefaults{Source: "en", Target: "en", ReverseTarget: "ru"}))
	s.Error(validateLanguages(LanguageDefaults{Source: "auto", Target: "ru", ReverseTarget: "ru", AutoReverse: true}))
}

func (s *PreferencesSuite) TestEnabledProvidersRoundTripWithoutStartupWrites() {
	for _, test := range []struct {
		name, defaultProvider string
		providers             []string
	}{
		{name: "without original provider", defaultProvider: "microsoft", providers: []string{"microsoft"}},
		{name: "explicit empty list", providers: []string{}},
	} {
		s.Run(test.name, func() {
			store := &memoryPreferenceStore{}
			settings := DefaultSettings()
			settings.EnabledProviders = test.providers
			settings.DefaultProvider = test.defaultProvider
			s.Require().NoError(saveSettings(store, cloneSettings(settings)))
			writes := store.writes
			loaded, err := loadSettings(store)
			s.Require().NoError(err)
			s.Equal(settings, loaded)
			s.Equal(writes, store.writes)
		})
	}
}

func (s *PreferencesSuite) TestObsoletePreferenceFieldsAreIgnoredAndRemovedOnWrite() {
	store := &memoryPreferenceStore{root: map[string]json.RawMessage{
		"translation": json.RawMessage(`{"cloudEnabled":false,"cloudConsentVersion":false,` +
			`"acceptedProviderNotices":{"obsolete":null},"futureOption":{"keep":true}}`),
	}}
	settings, err := loadSettings(store)
	s.Require().NoError(err)
	s.Equal(DefaultSettings(), settings)
	s.Zero(store.writes)
	settings.Target = "en"
	s.Require().NoError(saveSettings(store, settings))
	var saved map[string]json.RawMessage
	s.Require().NoError(json.Unmarshal(store.root[settingsKey], &saved))
	s.NotContains(saved, "cloudEnabled")
	s.NotContains(saved, "cloudConsentVersion")
	s.NotContains(saved, "acceptedProviderNotices")
	s.Equal(json.RawMessage(`{"keep":true}`), saved["futureOption"])
}

func (s *PreferencesSuite) TestLanguageDefaultsAcceptRegistryLanguagesWithoutProviderSupport() {
	s.NoError(validateLanguages(LanguageDefaults{Source: "ja", Target: "fr", ReverseTarget: "pt-br"}))
	s.Error(validateLanguages(LanguageDefaults{Source: "not-a-language", Target: "fr", ReverseTarget: "en"}))
	s.Error(validateLanguages(LanguageDefaults{Source: "auto", Target: "auto", ReverseTarget: "en"}))
}

func (s *PreferencesSuite) TestDefaultRepairUsesRegistryOrderAndAllowsNone() {
	settings := DefaultSettings()
	settings.EnabledProviders = []string{"google", "deepl"}
	s.Equal("google", repairDefault(settings).DefaultProvider)
	settings.DefaultProvider = "deepl"
	settings.EnabledProviders = []string{"google"}
	s.Equal("google", repairDefault(settings).DefaultProvider)
	settings.EnabledProviders = nil
	s.Empty(repairDefault(settings).DefaultProvider)
	settings.DefaultProvider = "removed-provider"
	settings.EnabledProviders = []string{"deepl", "google"}
	s.Equal("google", repairDefault(settings).DefaultProvider)
}

func (s *PreferencesSuite) TestLoadRepairsDefaultsAndPreservesSavedIntent() {
	cases := []struct {
		name, defaultProvider, expected string
		enabled                         []string
	}{
		{
			name: "disabled known default cycles", defaultProvider: "deepl",
			enabled: []string{"yandex", "google"}, expected: "yandex",
		},
		{
			name: "removed ID starts at registry beginning", defaultProvider: "removed",
			enabled: []string{"deepl", "google", "yandex"}, expected: "yandex",
		},
		{name: "no eligible providers", defaultProvider: "yandex", enabled: []string{}, expected: ""},
	}
	for _, test := range cases {
		s.Run(test.name, func() {
			encoded, err := json.Marshal(map[string]any{
				"defaultProvider": test.defaultProvider, "enabledProviders": test.enabled,
				"providerRoutes": map[string]string{"google": "proxy"},
				"futureOption":   map[string]bool{"keep": true},
			})
			s.Require().NoError(err)
			store := &memoryPreferenceStore{root: map[string]json.RawMessage{
				"translation": encoded, "other": json.RawMessage(`{"keep":true}`),
			}}
			loaded, err := loadSettings(store)
			s.Require().NoError(err)
			s.Equal(test.expected, loaded.DefaultProvider)
			if test.expected == test.defaultProvider {
				s.Zero(store.writes)
			} else {
				s.Equal(1, store.writes)
			}
			var nested map[string]json.RawMessage
			s.Require().NoError(json.Unmarshal(store.root[settingsKey], &nested))
			s.Equal(json.RawMessage(`{"keep":true}`), nested["futureOption"])
			s.Equal(json.RawMessage(`{"keep":true}`), store.root["other"])
			s.Equal(json.RawMessage(`{"google":"proxy"}`), nested["providerRoutes"])
			reloaded, err := loadSettings(store)
			s.Require().NoError(err)
			s.Equal(test.expected, reloaded.DefaultProvider)
			s.Equal(1, store.writes)
		})
	}
}

func (s *PreferencesSuite) TestLoadRepairFailureDoesNotPublishRepairedSettings() {
	original := json.RawMessage(`{"defaultProvider":"yandex","enabledProviders":[]}`)
	store := &memoryPreferenceStore{
		root:      map[string]json.RawMessage{settingsKey: original},
		updateErr: errors.New("synthetic write failure"),
	}
	loaded, err := loadSettings(store)
	s.Require().Error(err)
	s.Equal("yandex", loaded.DefaultProvider)
	s.Equal(original, store.root[settingsKey])
	s.Equal(1, store.writes)
}
