package translation

import (
	"encoding/json"
	"errors"
	"os"
	"slices"

	"runix/internal/translationlanguage"
)

const settingsKey = "translation"

// Settings stores translation preferences.
type Settings struct {
	PreferredLanguages []string                   `json:"preferredLanguages"`
	DefaultProvider    string                     `json:"defaultProvider"`
	AutoTranslate      bool                       `json:"autoTranslate"`
	EnabledProviders   []string                   `json:"enabledProviders"`
	ProviderRoutes     map[string]json.RawMessage `json:"-"`
	invalidRoutes      json.RawMessage
}

type preferenceStore interface {
	Read() (map[string]json.RawMessage, error)
	Update(func(map[string]json.RawMessage) error) error
}

// DefaultSettings returns the initial translation preferences.
func DefaultSettings() Settings {
	providers := builtinProviders()
	enabled := make([]string, len(providers))
	for i := range providers {
		enabled[i] = providers[i].ID
	}
	return Settings{
		PreferredLanguages: []string{"en"},
		DefaultProvider:    "yandex", AutoTranslate: true,
		EnabledProviders: enabled,
	}
}

func cloneSettings(settings Settings) Settings {
	settings.PreferredLanguages = slices.Clone(settings.PreferredLanguages)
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
		settings.PreferredLanguages, err = initializePreferredLanguages(store,
			translationlanguage.ResolveEnvironment(os.Getenv))
		if err != nil {
			return settings, errors.New("could not initialize preferred languages")
		}
		return settings, nil
	}
	var saved map[string]json.RawMessage
	if json.Unmarshal(raw, &saved) != nil || saved == nil {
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
		if json.Unmarshal(field, target) != nil {
			decodeErr = errors.New("invalid translation preferences")
		}
	}
	decode("preferredLanguages", &settings.PreferredLanguages)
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
	if _, present := saved["preferredLanguages"]; !present {
		settings.PreferredLanguages, err = initializePreferredLanguages(store,
			translationlanguage.ResolveEnvironment(os.Getenv))
		if err != nil {
			return settings, errors.New("could not initialize preferred languages")
		}
	}
	if err := translationlanguage.ValidatePreferences(settings.PreferredLanguages); err != nil {
		return settings, errors.New("invalid preferred languages")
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

func initializePreferredLanguages(store preferenceStore, initial []string) ([]string, error) {
	var result []string
	err := store.Update(func(root map[string]json.RawMessage) error {
		var nested map[string]json.RawMessage
		if raw, ok := root[settingsKey]; ok {
			if json.Unmarshal(raw, &nested) != nil || nested == nil {
				return errors.New("invalid translation preferences")
			}
		} else {
			nested = make(map[string]json.RawMessage)
		}
		if raw, ok := nested["preferredLanguages"]; ok {
			if json.Unmarshal(raw, &result) != nil || result == nil {
				return errors.New("invalid preferred languages")
			}
		} else {
			result = slices.Clone(initial)
			if err := translationlanguage.ValidatePreferences(result); err != nil {
				return err
			}
			nested["preferredLanguages"], _ = json.Marshal(result)
			merged, err := json.Marshal(nested)
			if err != nil {
				return err
			}
			root[settingsKey] = merged
		}
		return translationlanguage.ValidatePreferences(result)
	})
	return result, err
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

// ProviderRoute returns saved intent, or the provider default for an absent entry.
// Invalid saved values remain unavailable until explicitly replaced.
func (s Settings) ProviderRoute(id string) Route {
	if len(s.invalidRoutes) != 0 {
		return ""
	}
	if raw, ok := s.ProviderRoutes[id]; ok {
		var route Route
		if json.Unmarshal(raw, &route) == nil && (route == RouteDirect || route == RouteProxy || route == RouteGlobal) {
			return route
		}
		return ""
	}
	for _, provider := range builtinProviders() {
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
