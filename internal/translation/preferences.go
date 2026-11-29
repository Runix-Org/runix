package translation

import (
	"encoding/json"
	"errors"
	"fmt"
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
	DefaultProvider         string            `json:"defaultProvider"`
	AutoTranslate           bool              `json:"autoTranslate"`
	CloudEnabled            bool              `json:"cloudEnabled"`
	CloudConsentVersion     string            `json:"cloudConsentVersion"`
	EnabledProviders        []string          `json:"enabledProviders"`
	AcceptedProviderNotices map[string]string `json:"acceptedProviderNotices"`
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
		DefaultProvider: "yandex", AutoTranslate: true, CloudEnabled: false,
		EnabledProviders: []string{"yandex"}, AcceptedProviderNotices: map[string]string{},
	}
}

func cloneSettings(settings Settings) Settings {
	settings.EnabledProviders = append([]string(nil), settings.EnabledProviders...)
	if settings.AcceptedProviderNotices == nil {
		settings.AcceptedProviderNotices = make(map[string]string)
	} else {
		notices := make(map[string]string, len(settings.AcceptedProviderNotices))
		for key, value := range settings.AcceptedProviderNotices {
			notices[key] = value
		}
		settings.AcceptedProviderNotices = notices
	}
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
	decode("cloudEnabled", &settings.CloudEnabled)
	decode("cloudConsentVersion", &settings.CloudConsentVersion)
	decode("enabledProviders", &settings.EnabledProviders)
	decode("acceptedProviderNotices", &settings.AcceptedProviderNotices)
	return settings, decodeErr
}

func saveSettings(store preferenceStore, settings Settings) error {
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
	validSource := languages.Source == "auto" || languages.Source == "en" || languages.Source == "ru"
	validTarget := languages.Target == "en" || languages.Target == "ru"
	validReverse := languages.ReverseTarget == "en" || languages.ReverseTarget == "ru"
	if !validSource || !validTarget || !validReverse {
		return fmt.Errorf("unsupported language choice")
	}
	if languages.AutoReverse && languages.Target == languages.ReverseTarget {
		return errors.New("translation targets must differ")
	}
	return nil
}
