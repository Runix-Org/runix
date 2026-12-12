//go:build !generate_assets

package contentlanguage

import (
	"encoding/json"

	"runix/data/languages"
)

func buildCatalog() (map[string]struct{}, []Choice) {
	var items []Choice
	if err := json.Unmarshal(languages.Content, &items); err != nil {
		panic(err)
	}
	supported := make(map[string]struct{}, len(items))
	for _, item := range items {
		if item.Code != "system" {
			supported[item.Code] = struct{}{}
		}
	}
	return supported, items
}
