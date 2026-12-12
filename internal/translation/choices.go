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

// LanguageChoices exposes the adapter catalog and explains unsupported pairs.
func LanguageChoices(provider Provider, source bool, counterpart string) []choices.Item {
	return languageChoices(provider, source, counterpart, true)
}

// SessionLanguageChoices orders the catalog with its automatic mode and preferred
// languages first. Modes are picker choices only; they are never language codes.
func SessionLanguageChoices(provider Provider, source bool, preferred []string, selected string) []choices.Item {
	items := languageChoices(provider, source, "", false)
	byID := make(map[string]choices.Item, len(items))
	for _, item := range items {
		byID[item.ID] = item
	}
	mode := "automatic"
	name := "Automatic"
	description := "Choose from preferred languages"
	if source {
		mode, name, description = "auto", "Auto-detect", ""
	}
	var modeAvailable bool
	if source {
		for _, target := range provider.Capabilities.Targets {
			if provider.Capabilities.SupportsAutoDetectTo(target) {
				modeAvailable = true
				break
			}
		}
	} else {
		modeAvailable = providerAvailable(provider)
	}
	ordered := make([]choices.Item, 0, len(items)+1)
	if modeAvailable {
		ordered = append(ordered, choices.Item{
			ID: mode, Name: name, Description: description,
			Terms: []string{mode, name}, Available: providerAvailable(provider),
		})
	}
	seen := map[string]bool{mode: true}
	for _, code := range preferred {
		if item, ok := byID[code]; ok && !seen[code] {
			item.Group = "Preferred languages"
			ordered = append(ordered, item)
			seen[code] = true
		}
	}
	for _, item := range items {
		if !seen[item.ID] {
			ordered = append(ordered, item)
			seen[item.ID] = true
		}
	}
	if selected != "" && (!seen[selected] || (selected == mode && !modeAvailable)) {
		language, ok := translationlanguage.Lookup(selected)
		name := selected
		terms := []string{selected}
		reason := "This language is unavailable for the current provider."
		if selected == mode && source {
			name = "Auto-detect"
			reason = "Automatic source detection is unavailable for this provider. Choose a source language."
		} else if selected == mode {
			name = "Automatic"
			reason = providerUnavailableReason(provider)
		} else if ok {
			name = language.Name
			terms = append(terms, language.NativeName)
			terms = append(terms, language.Aliases...)
		}
		ordered = append(ordered, choices.Item{
			ID: selected, Name: name, Code: selected, Group: "Unavailable", Reason: reason, Terms: terms,
		})
	}
	return ordered
}

func languageChoices(provider Provider, source bool, counterpart string, filterPairs bool) []choices.Item {
	codes := provider.Capabilities.Targets
	if source {
		codes = provider.Capabilities.Sources
	}
	ordered := make([]string, 0, len(codes))
	seenCodes := make(map[string]struct{}, len(codes))
	for _, code := range codes {
		if _, seen := seenCodes[code]; seen {
			continue
		}
		seenCodes[code] = struct{}{}
		ordered = append(ordered, code)
	}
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
			ID: "auto", Name: "Auto-detect", Code: "auto",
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
			ID: code, Name: languageName(code), Code: code, Group: "All languages",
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
