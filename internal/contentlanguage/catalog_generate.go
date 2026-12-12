//go:build generate_assets

package contentlanguage

import (
	"sort"
	"strings"

	"golang.org/x/text/language"
	"golang.org/x/text/language/display"
)

func buildCatalog() (map[string]struct{}, []Choice) {
	english := display.English.Languages()
	result := make(map[string]struct{})
	pinned := []Choice{
		{Code: "system", Label: "System", Search: "System system locale"},
		{Code: "en", Label: "English", Search: "English English en"},
		{Code: "ru", Label: "Russian", Search: "Russian Русский ru"},
	}
	var rest []Choice
	for _, base := range display.Supported.BaseLanguages() {
		code := base.String()
		name := english.Name(base)
		if code == "" || name == "" {
			continue
		}
		result[code] = struct{}{}
		if code == "en" || code == "ru" {
			continue
		}
		nativeName := display.Languages(language.Make(code)).Name(base)
		label := name
		if nativeName != "" && nativeName != name {
			label += " — " + nativeName
		}
		label += " (" + code + ")"
		rest = append(rest, Choice{Code: code, Label: label, Search: name + " " + nativeName + " " + code})
	}
	for i := 1; i < len(pinned); i++ {
		result[pinned[i].Code] = struct{}{}
	}
	sort.Slice(rest, func(i, j int) bool {
		left, _, _ := strings.Cut(rest[i].Label, " —")
		right, _, _ := strings.Cut(rest[j].Label, " —")
		if left != right {
			return left < right
		}
		return rest[i].Code < rest[j].Code
	})
	return result, append(pinned, rest...)
}
