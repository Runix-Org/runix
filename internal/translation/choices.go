package translation

import (
	"sort"
	"strings"

	"runix/internal/choices"
	"runix/internal/translationlanguage"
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

// LanguageChoices exposes the adapter's source or target catalog.
// Incompatible languages remain visible with a disabled explanation.
func LanguageChoices(provider Provider, source bool, counterpart string) []choices.Item {
	return languageChoices(provider, source, counterpart, true)
}

// LanguageDefaultChoices exposes the adapter catalog without filtering against
// the currently committed counterpart language.
func LanguageDefaultChoices(provider Provider, source bool) []choices.Item {
	return languageChoices(provider, source, "", false)
}

func languageChoices(provider Provider, source bool, counterpart string, filterPairs bool) []choices.Item {
	codes := provider.Capabilities.Targets
	if source {
		codes = provider.Capabilities.Sources
	}
	ordered := append([]string(nil), codes...)
	sort.Slice(ordered, func(i, j int) bool {
		left, right := languageName(ordered[i]), languageName(ordered[j])
		if left == right {
			return ordered[i] < ordered[j]
		}
		return left < right
	})
	hasAuto := false
	for _, target := range provider.Capabilities.Targets {
		if provider.Capabilities.SupportsAutoDetectTo(target) {
			hasAuto = true
			break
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
		language, _ := translationlanguage.Lookup(code)
		terms := append([]string{code, language.NativeName}, language.Aliases...)
		items = append(items, choices.Item{
			ID: code, Name: languageName(code), Code: code, Group: "Languages",
			Reason: reason, Terms: terms, Available: available,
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
	if language, ok := translationlanguage.Lookup(code); ok {
		return language.Name
	}
	return code
}
