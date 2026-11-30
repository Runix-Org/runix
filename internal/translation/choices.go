package translation

import (
	"strings"

	"runix/internal/choices"
)

// ProviderChoices projects admitted-domain provider metadata into choice rows.
func ProviderChoices(providers []Provider) []choices.Item {
	items := make([]choices.Item, 0, len(providers))
	for _, provider := range providers {
		available := providerAvailable(provider)
		reason := provider.UnavailableReason
		if !available && reason == "" {
			reason = "This provider has not passed admission."
		}
		items = append(items, choices.Item{
			ID: provider.ID, Name: provider.Name, Code: provider.ID, Group: "Providers",
			Reason: reason, Terms: []string{provider.ID}, Available: available,
		})
	}
	return items
}

// LanguageChoices exposes only codes observed in the provider's verified pairs.
// counterpart is the other side of the pair; incompatible observed codes remain visible but disabled.
func LanguageChoices(provider Provider, source bool, counterpart string) []choices.Item {
	return languageChoices(provider, source, counterpart, true)
}

// LanguageDefaultChoices exposes every verified code for a typed default tuple, without
// filtering against the currently committed counterpart language.
func LanguageDefaultChoices(provider Provider, source bool) []choices.Item {
	return languageChoices(provider, source, "", false)
}

func languageChoices(provider Provider, source bool, counterpart string, filterPairs bool) []choices.Item {
	codes := make([]string, 0, len(provider.Pairs))
	seen := make(map[string]struct{}, len(provider.Pairs))
	hasAuto := false
	for _, pair := range provider.Pairs {
		if pair.Source == "auto" {
			hasAuto = true
		}
		code := pair.Target
		if source {
			code = pair.Source
		}
		if code == "" || code == "auto" {
			continue
		}
		if _, ok := seen[code]; !ok {
			seen[code] = struct{}{}
			codes = append(codes, code)
		}
	}
	ordered := make([]string, 0, len(codes))
	for _, priority := range []string{"en", "ru"} {
		if _, ok := seen[priority]; ok {
			ordered = append(ordered, priority)
		}
	}
	for _, code := range codes {
		if code != "en" && code != "ru" {
			ordered = append(ordered, code)
		}
	}
	items := make([]choices.Item, 0, len(ordered)+1)
	if source && hasAuto {
		available := providerAvailable(provider) && (!filterPairs || supports(provider, "auto", counterpart))
		reason := ""
		if !available {
			reason = providerUnavailableReason(provider)
			if reason == "" {
				reason = "This language pair is not supported by this provider."
			}
		}
		items = append(items, choices.Item{
			ID: "auto", Name: "Auto-detect", Code: "auto", Group: "Priority",
			Reason: reason, Available: available,
		})
	}
	for _, code := range ordered {
		available := providerAvailable(provider) &&
			(!filterPairs || supportsForChoice(provider, source, code, counterpart))
		reason := ""
		if !available {
			reason = providerUnavailableReason(provider)
			if reason == "" {
				reason = "This language pair is not supported by this provider."
			}
		}
		group := "Languages"
		if code == "en" || code == "ru" {
			group = "Priority"
		}
		items = append(items, choices.Item{
			ID: code, Name: languageName(code), Code: code, Group: group,
			Reason: reason, Terms: []string{code}, Available: available,
		})
	}
	return items
}

func supportsForChoice(provider Provider, source bool, code, counterpart string) bool {
	if source {
		return supports(provider, code, counterpart)
	}
	return supports(provider, counterpart, code)
}

func providerAvailable(provider Provider) bool {
	return provider.Admitted && strings.TrimSpace(provider.UnavailableReason) == ""
}

func providerUnavailableReason(provider Provider) string {
	if provider.UnavailableReason != "" {
		return provider.UnavailableReason
	}
	if !provider.Admitted {
		return "This provider has not passed admission."
	}
	return ""
}

func languageName(code string) string {
	switch code {
	case "en":
		return "English"
	case "ru":
		return "Russian"
	default:
		return code
	}
}
