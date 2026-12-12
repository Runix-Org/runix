package translationlanguage

import (
	"sort"
	"strings"

	"golang.org/x/text/language"
)

// Language identifies a searchable translation language independently of provider support.
type Language struct {
	ID         string
	Name       string
	NativeName string
	Aliases    []string
}

var (
	known   = buildLanguages()
	aliases = buildAliases()
)

func buildAliases() map[string]string {
	out := make(map[string]string, len(known)*2)
	for id, item := range known {
		out[strings.ToLower(id)] = id
		out[strings.ToLower(item.Name)] = id
		out[strings.ToLower(item.NativeName)] = id
		for _, alias := range item.Aliases {
			out[strings.ToLower(alias)] = id
		}
	}
	return out
}

// Canonical returns a recognized lowercase translation language ID, or empty for unknown input.
func Canonical(code string) string {
	input := strings.TrimSpace(code)
	if input == "" || strings.EqualFold(input, "auto") || strings.EqualFold(input, "und") {
		return ""
	}
	if id := aliases[strings.ToLower(input)]; id != "" {
		return id
	}
	tag, err := language.Parse(input)
	if err != nil {
		return ""
	}
	parsed := strings.ToLower(tag.String())
	if known[parsed].ID != "" {
		return parsed
	}
	return ""
}

// Catalog returns the registry in stable ID order with caller-owned alias slices.
func Catalog() []Language {
	out := make([]Language, 0, len(known))
	for _, item := range known {
		item.Aliases = append([]string(nil), item.Aliases...)
		out = append(out, item)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Lookup returns the registry record for a recognized code or alias.
func Lookup(code string) (Language, bool) {
	id := Canonical(code)
	item, ok := known[id]
	if len(item.Aliases) > 0 {
		item.Aliases = append([]string(nil), item.Aliases...)
	}
	return item, ok
}
