//go:build !generate_assets

package translationlanguage

import (
	"encoding/json"

	"runix/data/languages"
)

func buildLanguages() map[string]Language {
	var items []Language
	if err := json.Unmarshal(languages.Translation, &items); err != nil {
		panic(err)
	}
	out := make(map[string]Language, len(items))
	for _, item := range items {
		out[item.ID] = item
	}
	return out
}
