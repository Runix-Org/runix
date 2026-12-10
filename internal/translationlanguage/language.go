package translationlanguage

import (
	"sort"
	"strings"

	"golang.org/x/text/language"
	"golang.org/x/text/language/display"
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

func buildLanguages() map[string]Language {
	out := make(map[string]Language)
	add := func(tag language.Tag) {
		id := strings.ToLower(tag.String())
		if id == "und" || id == "mul" || id == "zxx" {
			return
		}
		name := display.English.Languages().Name(tag)
		native := display.Self.Name(tag)
		if name == "" {
			name = id
		}
		if native == "" {
			native = name
		}
		out[id] = Language{ID: id, Name: name, NativeName: native}
	}
	for _, tag := range language.Supported.Tags() {
		base, _ := tag.Base()
		if !strings.Contains(tag.String(), "-") && base.String() != "und" {
			add(tag)
		}
	}
	for _, catalog := range []string{
		googleEndpointCodes, yandexEndpointCodes, bingEndpointCodes, deeplSourceCodes, deeplTargetCodes,
	} {
		for _, code := range strings.Fields(catalog) {
			if tag, err := language.Parse(code); err == nil {
				add(tag)
			} else {
				// Endpoint snapshots may contain language IDs newer than x/text's registry.
				id := strings.ToLower(code)
				out[id] = Language{ID: id, Name: code, NativeName: code}
			}
		}
	}
	for _, item := range []Language{
		{ID: "zh", Name: "Chinese", NativeName: "中文", Aliases: []string{"Chinese", "中文"}},
		{
			ID: "zh-hans", Name: "Chinese (Simplified)", NativeName: "简体中文",
			Aliases: []string{"Simplified Chinese", "简体中文", "zh-CN"},
		},
		{
			ID: "zh-hant", Name: "Chinese (Traditional)", NativeName: "繁體中文",
			Aliases: []string{"Traditional Chinese", "繁體中文", "zh-TW"},
		},
		{
			ID: "en-us", Name: "English (United States)", NativeName: "English (United States)",
			Aliases: []string{"American English"},
		},
		{
			ID: "en-gb", Name: "English (United Kingdom)", NativeName: "English (United Kingdom)",
			Aliases: []string{"British English"},
		},
		{
			ID: "pt-br", Name: "Portuguese (Brazil)", NativeName: "Português (Brasil)",
			Aliases: []string{"Brazilian Portuguese"},
		},
		{
			ID: "pt-pt", Name: "Portuguese (Portugal)", NativeName: "Português (Portugal)",
			Aliases: []string{"European Portuguese"},
		},
		{ID: "chm", Name: "Mari", NativeName: "Mari"},
		{ID: "mrj", Name: "Hill Mari", NativeName: "Hill Mari", Aliases: []string{"Mari (Hill)"}},
		{ID: "sjn", Name: "Elvish (Sindarin)", NativeName: "Elvish (Sindarin)", Aliases: []string{"Sindarin"}},
		{ID: "emj", Name: "Emoji", NativeName: "Emoji"},
	} {
		out[item.ID] = item
	}
	return out
}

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
