package translationlanguage

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"golang.org/x/text/language"
)

// ValidatePreferences checks a complete saved value without applying first-run defaults.
func ValidatePreferences(ids []string) error {
	if len(ids) == 0 {
		return errors.New("keep at least one preferred language")
	}
	seen := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		if _, ok := known[id]; !ok {
			return fmt.Errorf("invalid preferred language %q", id)
		}
		if _, ok := seen[id]; ok {
			return fmt.Errorf("duplicate preferred language %q", id)
		}
		seen[id] = struct{}{}
	}
	return nil
}

// AddPreference returns a new complete value, leaving the input unchanged.
func AddPreference(ids []string, code string) ([]string, error) {
	if err := ValidatePreferences(ids); err != nil {
		return nil, err
	}
	id := Canonical(code)
	if id == "" {
		return nil, fmt.Errorf("unknown language %q", code)
	}
	if slices.Contains(ids, id) {
		return nil, errors.New("language already added")
	}
	return append(slices.Clip(ids), id), nil
}

// RemovePreference preserves order and refuses to remove the final entry.
func RemovePreference(ids []string, code string) ([]string, error) {
	if err := ValidatePreferences(ids); err != nil {
		return nil, err
	}
	index := slices.Index(ids, Canonical(code))
	if index < 0 {
		return nil, errors.New("language is not in the list")
	}
	if len(ids) == 1 {
		return nil, errors.New("keep at least one preferred language")
	}
	out := make([]string, len(ids)-1)
	copy(out, ids[:index])
	copy(out[index:], ids[index+1:])
	return out, nil
}

// MovePreference returns a new value with the requested language at targetIndex.
func MovePreference(ids []string, code string, targetIndex int) ([]string, error) {
	if err := ValidatePreferences(ids); err != nil {
		return nil, err
	}
	from := slices.Index(ids, Canonical(code))
	if from < 0 || targetIndex < 0 || targetIndex >= len(ids) {
		return nil, errors.New("cannot move the language to this position")
	}
	out := slices.Clone(ids)
	if from < targetIndex {
		copy(out[from:targetIndex], ids[from+1:targetIndex+1])
	} else if from > targetIndex {
		copy(out[targetIndex+1:from+1], ids[targetIndex:from])
	}
	out[targetIndex] = ids[from]
	return out, nil
}

// ResolvePreferences normalizes ordered system locale candidates for first initialization only.
func ResolvePreferences(candidates []string) []string {
	var ids []string
	for _, candidate := range candidates {
		if id := localeID(candidate); id != "" && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 || (len(ids) == 1 && ids[0] != "en" && !strings.HasPrefix(ids[0], "en-")) {
		ids = append(ids, "en")
	}
	return ids
}

// ResolveEnvironment reads GNU/Linux message preferences without touching the process locale.
func ResolveEnvironment(getenv func(string) string) []string {
	for _, key := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if message := getenv(key); message != "" {
			if isCLocale(message) {
				break
			}
			return ResolvePreferences(append(strings.Split(getenv("LANGUAGE"), ":"), message))
		}
	}
	// The POSIX default when no category or LANG is set is C.
	return ResolvePreferences(nil)
}

func isCLocale(value string) bool {
	base, _, _ := strings.Cut(value, ".")
	return strings.EqualFold(base, "C") || strings.EqualFold(base, "POSIX")
}

func localeID(value string) string {
	value = strings.TrimSpace(value)
	if value == "" || isCLocale(value) {
		return ""
	}
	name, modifier, _ := strings.Cut(value, "@")
	name, _, _ = strings.Cut(name, ".")
	name = strings.ReplaceAll(name, "_", "-")
	if modifier == "" {
		if exact := Canonical(name); exact != "" {
			return exact
		}
	}
	tag, err := language.Parse(name)
	if err != nil || len(tag.Variants()) != 0 || len(tag.Extensions()) != 0 {
		return ""
	}
	base, script, region := tag.Raw()
	switch strings.ToLower(modifier) {
	case "", "euro": // Monetary modifier does not change translation language.
	case "latin", "cyrillic", "arabic":
		scripts := map[string]string{"latin": "Latn", "cyrillic": "Cyrl", "arabic": "Arab"}
		return Canonical(base.String() + "-" + scripts[strings.ToLower(modifier)])
	default:
		return ""
	}
	if script.String() != "Zzzz" {
		return Canonical(base.String() + "-" + script.String())
	}
	if base.String() == "zh" && region.String() != "ZZ" {
		inferred, _ := tag.Script()
		return Canonical("zh-" + inferred.String())
	}
	if id := Canonical(name); id != "" {
		return id
	}
	return Canonical(base.String())
}

// Resolution distinguishes a suitable target from exhaustion of the candidate list.
type Resolution struct {
	Target string
	Found  bool
}

// ResolveTarget chooses a target for a known source, or for auto-detection when source is empty.
// A nonempty manual target is checked on its own, never replaced by a preferred one.
func ResolveTarget(preferences []string, capabilities Capabilities, source, manualTarget string) Resolution {
	if manualTarget != "" {
		preferences = []string{manualTarget}
	}
	for _, target := range preferences {
		if (source == "" && capabilities.SupportsAutoDetectTo(target)) ||
			(source != "" && capabilities.SupportsPair(source, target)) {
			return Resolution{Target: Canonical(target), Found: true}
		}
	}
	return Resolution{}
}
