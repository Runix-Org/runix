package translation

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/suite"
)

type memoryPreferenceStore struct {
	root         map[string]json.RawMessage
	writes       int
	updateErr    error
	duringUpdate func(map[string]json.RawMessage)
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
	if s.duringUpdate != nil {
		s.duringUpdate(root)
	}
	if err := update(root); err != nil {
		return err
	}
	s.root = root
	return nil
}

type PreferencesSuite struct{ suite.Suite }

func TestPreferencesSuite(t *testing.T) { suite.Run(t, new(PreferencesSuite)) }

func (s *PreferencesSuite) TestAbsentListInitializesAndPersistsOnlyOnce() {
	s.T().Setenv("LC_ALL", "C")
	s.T().Setenv("LANGUAGE", "fr:ru")
	store := &memoryPreferenceStore{root: map[string]json.RawMessage{"other": json.RawMessage(`1`)}}
	settings, err := loadSettings(store)
	s.Require().NoError(err)
	s.Equal([]string{"en"}, settings.PreferredLanguages)
	s.Equal("yandex", settings.DefaultProvider)
	s.True(settings.AutoTranslate)
	for _, provider := range Providers() {
		s.Contains(settings.EnabledProviders, provider.ID)
	}
	s.Equal(1, store.writes)
	var nested map[string]json.RawMessage
	s.Require().NoError(json.Unmarshal(store.root[settingsKey], &nested))
	s.Equal(json.RawMessage(`["en"]`), nested["preferredLanguages"])
	s.Equal(json.RawMessage(`1`), store.root["other"])
	restarted, err := loadSettings(store)
	s.Require().NoError(err)
	s.Equal(settings, restarted)
	s.Equal(1, store.writes)
}

func (s *PreferencesSuite) TestPreferredInitializationPreservesConcurrentListAndUnknownFields() {
	s.T().Setenv("LC_ALL", "C")
	store := &memoryPreferenceStore{root: map[string]json.RawMessage{}}
	store.duringUpdate = func(root map[string]json.RawMessage) {
		root[settingsKey] = json.RawMessage(`{"preferredLanguages":["ja"],"futureOption":{"keep":true}}`)
	}
	settings, err := loadSettings(store)
	s.Require().NoError(err)
	s.Equal([]string{"ja"}, settings.PreferredLanguages,
		"an existing list discovered inside the atomic update wins over initialization")
	s.Equal(1, store.writes)
	var nested map[string]json.RawMessage
	s.Require().NoError(json.Unmarshal(store.root[settingsKey], &nested))
	s.Equal(json.RawMessage(`{"keep":true}`), nested["futureOption"])
	_, err = loadSettings(store)
	s.Require().NoError(err)
	s.Equal(1, store.writes)
}

func (s *PreferencesSuite) TestSavedSingleLanguageIsRetainedAcrossRestart() {
	store := &memoryPreferenceStore{root: map[string]json.RawMessage{
		settingsKey: json.RawMessage(`{"preferredLanguages":["ja"],"defaultProvider":"yandex",` +
			`"autoTranslate":true,"enabledProviders":["yandex"]}`),
	}}
	settings, err := loadSettings(store)
	s.Require().NoError(err)
	s.Equal([]string{"ja"}, settings.PreferredLanguages)
	s.Zero(store.writes)
	restarted, err := loadSettings(store)
	s.Require().NoError(err)
	s.Equal([]string{"ja"}, restarted.PreferredLanguages)
	s.Zero(store.writes)
}

func (s *PreferencesSuite) TestMalformedPreferredListsAreRejectedWithoutReinitializing() {
	for _, raw := range []string{`null`, `[]`, `["unknown-language"]`, `["en","en"]`, `false`} {
		s.Run(raw, func() {
			store := &memoryPreferenceStore{root: map[string]json.RawMessage{
				settingsKey: json.RawMessage(`{"preferredLanguages":` + raw + `}`),
			}}
			_, err := loadSettings(store)
			s.Require().Error(err)
			s.Zero(store.writes)
		})
	}
}

func (s *PreferencesSuite) TestSavePreservesUnknownRootAndNestedKeys() {
	store := &memoryPreferenceStore{root: map[string]json.RawMessage{
		"other":     json.RawMessage(`{"keep":true}`),
		settingsKey: json.RawMessage(`{"futureOption":{"enabled":true}}`),
	}}
	settings := DefaultSettings()
	settings.PreferredLanguages = []string{"fr", "ja"}
	s.Require().NoError(saveSettings(store, settings))
	var nested map[string]json.RawMessage
	s.Require().NoError(json.Unmarshal(store.root[settingsKey], &nested))
	s.Equal(json.RawMessage(`{"enabled":true}`), nested["futureOption"])
	s.Equal(json.RawMessage(`["fr","ja"]`), nested["preferredLanguages"])
	s.Equal(json.RawMessage(`{"keep":true}`), store.root["other"])
	loaded, err := loadSettings(store)
	s.Require().NoError(err)
	s.Equal(settings, loaded)
}

func (s *PreferencesSuite) TestFailedInitializationOrSaveIsExplicitAndDoesNotMutateDisk() {
	s.T().Setenv("LC_ALL", "C")
	store := &memoryPreferenceStore{updateErr: errors.New("private storage detail")}
	_, err := loadSettings(store)
	s.Require().Error(err)
	s.NotContains(err.Error(), "private storage detail")
	s.Empty(store.root)
	before := json.RawMessage(`{"preferredLanguages":["en"]}`)
	store = &memoryPreferenceStore{
		root: map[string]json.RawMessage{settingsKey: before}, updateErr: errors.New("private"),
	}
	err = saveSettings(store, DefaultSettings())
	s.Require().Error(err)
	s.NotContains(err.Error(), "private")
	s.Equal(before, store.root[settingsKey])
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

func (s *PreferencesSuite) TestDefaultRepairPreservesPreferredLanguages() {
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
				"preferredLanguages": []string{"ja", "fr"}, "defaultProvider": test.defaultProvider,
				"enabledProviders": test.enabled, "providerRoutes": map[string]string{"google": "proxy"},
				"futureOption": map[string]bool{"keep": true},
			})
			s.Require().NoError(err)
			store := &memoryPreferenceStore{root: map[string]json.RawMessage{settingsKey: encoded}}
			loaded, err := loadSettings(store)
			s.Require().NoError(err)
			s.Equal(test.expected, loaded.DefaultProvider)
			s.Equal([]string{"ja", "fr"}, loaded.PreferredLanguages)
			if test.expected == test.defaultProvider {
				s.Zero(store.writes)
			} else {
				s.Equal(1, store.writes)
			}
			reloaded, err := loadSettings(store)
			s.Require().NoError(err)
			s.Equal(loaded, reloaded)
		})
	}
}

func (s *PreferencesSuite) TestDefaultRepairFailureDoesNotPublishRepairedSettings() {
	original := json.RawMessage(`{"preferredLanguages":["en"],"defaultProvider":"yandex","enabledProviders":[]}`)
	store := &memoryPreferenceStore{
		root: map[string]json.RawMessage{settingsKey: original}, updateErr: errors.New("synthetic write failure"),
	}
	loaded, err := loadSettings(store)
	s.Require().Error(err)
	s.Equal("yandex", loaded.DefaultProvider)
	s.Equal(original, store.root[settingsKey])
	s.Equal(1, store.writes)
}
