package translation

import (
	"encoding/json"
	"errors"
	"slices"

	"runix/internal/translationlanguage"
)

const settingsKey = "translation"

// LanguageDefaults stores the user's translation language choices.
type LanguageDefaults struct {
	Source        string `json:"sourceLanguage"`
	Target        string `json:"targetLanguage"`
	ReverseTarget string `json:"reverseTargetLanguage"`
	AutoReverse   bool   `json:"autoReverse"`
}

// Settings stores translation preferences. Embedded language fields are flattened in JSON.
type Settings struct {
	LanguageDefaults
	DefaultProvider  string                     `json:"defaultProvider"`
	AutoTranslate    bool                       `json:"autoTranslate"`
	EnabledProviders []string                   `json:"enabledProviders"`
	ProviderRoutes   map[string]json.RawMessage `json:"-"`
	invalidRoutes    json.RawMessage
}

type preferenceStore interface {
	Read() (map[string]json.RawMessage, error)
	Update(func(map[string]json.RawMessage) error) error
}

// DefaultSettings returns the initial translation preferences.
func DefaultSettings() Settings {
	return Settings{
		LanguageDefaults: LanguageDefaults{
			Source: "auto", Target: "ru", ReverseTarget: "en", AutoReverse: true,
		},
		DefaultProvider: "yandex", AutoTranslate: true,
		EnabledProviders: []string{"yandex"},
	}
}

func cloneSettings(settings Settings) Settings {
	settings.EnabledProviders = slices.Clone(settings.EnabledProviders)
	if settings.ProviderRoutes != nil {
		routes := make(map[string]json.RawMessage, len(settings.ProviderRoutes))
		for id, raw := range settings.ProviderRoutes {
			routes[id] = slices.Clone(raw)
		}
		settings.ProviderRoutes = routes
	}
	settings.invalidRoutes = slices.Clone(settings.invalidRoutes)
	return settings
}

func loadSettings(store preferenceStore) (Settings, error) {
	settings := DefaultSettings()
	root, err := store.Read()
	if err != nil {
		return settings, errors.New("could not read translation preferences")
	}
	raw, exists := root[settingsKey]
	if !exists {
		return settings, nil
	}
	var saved map[string]json.RawMessage
	if err := json.Unmarshal(raw, &saved); err != nil || saved == nil {
		return settings, errors.New("invalid translation preferences")
	}
	var decodeErr error
	decode := func(name string, target any) {
		field, ok := saved[name]
		if !ok {
			return
		}
		if string(field) == "null" {
			decodeErr = errors.New("invalid translation preferences")
			return
		}
		if err := json.Unmarshal(field, target); err != nil {
			decodeErr = errors.New("invalid translation preferences")
		}
	}
	decode("sourceLanguage", &settings.Source)
	decode("targetLanguage", &settings.Target)
	decode("reverseTargetLanguage", &settings.ReverseTarget)
	decode("autoReverse", &settings.AutoReverse)
	decode("defaultProvider", &settings.DefaultProvider)
	decode("autoTranslate", &settings.AutoTranslate)
	decode("enabledProviders", &settings.EnabledProviders)
	if raw, ok := saved["providerRoutes"]; ok {
		if json.Unmarshal(raw, &settings.ProviderRoutes) != nil || settings.ProviderRoutes == nil {
			settings.ProviderRoutes = nil
			settings.invalidRoutes = slices.Clone(raw)
		}
	}
	// Obsolete consent preferences are intentionally ignored.
	if decodeErr != nil {
		return settings, decodeErr
	}
	repaired := repairDefault(settings)
	if repaired.DefaultProvider != settings.DefaultProvider {
		if err := saveSettings(store, repaired); err != nil {
			return settings, errors.New("could not repair translation default")
		}
		settings = repaired
	}
	return settings, nil
}

func saveSettings(store preferenceStore, settings Settings) error {
	return saveSettingsUpdate(store, settings, "")
}

func saveSettingsUpdate(store preferenceStore, settings Settings, routeID string) error {
	encoded, err := json.Marshal(settings)
	if err != nil {
		return errors.New("could not save translation preferences")
	}
	err = store.Update(func(root map[string]json.RawMessage) error {
		var nested map[string]json.RawMessage
		if raw, ok := root[settingsKey]; ok {
			if decodeErr := json.Unmarshal(raw, &nested); decodeErr != nil || nested == nil {
				return errors.New("invalid translation preferences")
			}
		} else {
			nested = make(map[string]json.RawMessage)
		}
		var typed map[string]json.RawMessage
		if decodeErr := json.Unmarshal(encoded, &typed); decodeErr != nil {
			return errors.New("could not save translation preferences")
		}
		for key, value := range typed {
			nested[key] = value
		}
		delete(nested, "cloudEnabled")
		delete(nested, "cloudConsentVersion")
		delete(nested, "acceptedProviderNotices")
		if routeID != "" {
			var routes map[string]json.RawMessage
			_ = json.Unmarshal(nested["providerRoutes"], &routes)
			if routes == nil {
				routes = make(map[string]json.RawMessage)
			}
			routes[routeID] = settings.ProviderRoutes[routeID]
			nested["providerRoutes"], err = json.Marshal(routes)
			if err != nil {
				return errors.New("could not save translation routes")
			}
		}
		merged, mergeErr := json.Marshal(nested)
		if mergeErr != nil {
			return errors.New("could not save translation preferences")
		}
		root[settingsKey] = merged
		return nil
	})
	if err != nil {
		return errors.New("could not save translation preferences")
	}
	return nil
}

func validateLanguages(languages LanguageDefaults) error {
	validSource := languages.Source == "auto" || translationlanguage.Canonical(languages.Source) == languages.Source &&
		languages.Source != ""
	validTarget := languages.Target != "" && translationlanguage.Canonical(languages.Target) == languages.Target
	validReverse := languages.ReverseTarget != "" &&
		translationlanguage.Canonical(languages.ReverseTarget) == languages.ReverseTarget
	if !validSource || !validTarget || !validReverse {
		return errors.New("unsupported language choice")
	}
	if languages.AutoReverse && languages.Target == languages.ReverseTarget {
		return errors.New("translation targets must differ")
	}
	return nil
}

// ProviderRoute returns saved intent, or the provider default for an absent entry.
// Invalid saved values remain unavailable until explicitly replaced.
func (s Settings) ProviderRoute(id string) Route {
	if len(s.invalidRoutes) != 0 {
		return ""
	}
	if raw, ok := s.ProviderRoutes[id]; ok {
		var route Route
		if json.Unmarshal(raw, &route) == nil && (route == RouteDirect || route == RouteProxy) {
			return route
		}
		return ""
	}
	for _, provider := range Providers() {
		if provider.ID == id {
			return provider.Route
		}
	}
	return ""
}

func eligibleProvider(settings Settings, id string) bool {
	if !slices.Contains(settings.EnabledProviders, id) {
		return false
	}
	for _, provider := range builtinProviders() {
		if provider.ID == id {
			return provider.Admitted && provider.UnavailableReason == ""
		}
	}
	return false
}

func hasEligibleDefault(settings Settings) bool {
	return eligibleProvider(settings, settings.DefaultProvider)
}

func firstEligible(settings Settings) string {
	for _, provider := range builtinProviders() {
		if eligibleProvider(settings, provider.ID) {
			return provider.ID
		}
	}
	return ""
}

func nextEligibleAfter(settings Settings, id string) string {
	providers := builtinProviders()
	start := 0
	for i, provider := range providers {
		if provider.ID == id {
			start = (i + 1) % len(providers)
			break
		}
	}
	for offset := range len(providers) {
		provider := providers[(start+offset)%len(providers)]
		if eligibleProvider(settings, provider.ID) {
			return provider.ID
		}
	}
	return ""
}

func repairDefault(settings Settings) Settings {
	if hasEligibleDefault(settings) {
		return settings
	}
	for _, provider := range builtinProviders() {
		if provider.ID == settings.DefaultProvider {
			settings.DefaultProvider = nextEligibleAfter(settings, provider.ID)
			return settings
		}
	}
	settings.DefaultProvider = firstEligible(settings)
	return settings
}

func validateDefault(settings Settings) error {
	if settings.DefaultProvider == "" {
		if firstEligible(settings) != "" {
			return &Error{Category: Unavailable}
		}
		return nil
	}
	if !eligibleProvider(settings, settings.DefaultProvider) {
		return &Error{Category: Unavailable}
	}
	return nil
}
