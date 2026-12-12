//go:build generate_assets

package translationlanguage

import (
	"strings"

	"golang.org/x/text/language"
	"golang.org/x/text/language/display"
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
