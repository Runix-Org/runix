// Package icons contains the pinned, bundled Lucide SVG artwork used by runix.
package icons

import "embed"

//go:embed *.svg *.png LICENSE FEATHER-LICENSE UPSTREAM
var files embed.FS

// Assets returns the finite semantic icon map for QML installation.
// Keys and values are copied so callers cannot mutate the embedded catalog.
func Assets() map[string]string {
	assets := make(map[string]string, len(names))
	for _, name := range names {
		data, err := files.ReadFile(name + ".svg")
		if err != nil {
			panic("embedded icon missing: " + name)
		}
		assets[name] = string(data)
	}
	return assets
}

// AppWindowPNG returns the bundled neutral raster derived from app-window.svg.
func AppWindowPNG() []byte {
	data, err := files.ReadFile("app-window.png")
	if err != nil {
		panic("embedded app-window raster missing")
	}
	return data
}

// Notices returns the upstream provenance and complete applicable license texts.
func Notices() map[string]string {
	notices := make(map[string]string, 3)
	for _, name := range []string{"LICENSE", "FEATHER-LICENSE", "UPSTREAM"} {
		data, err := files.ReadFile(name)
		if err != nil {
			panic("embedded icon notice missing: " + name)
		}
		notices[name] = string(data)
	}
	return notices
}

var names = []string{
	"app-window", "search", "settings", "palette", "keyboard", "globe", "network", "calculator",
	"languages", "link", "bell", "pin", "info", "circle-check", "triangle-alert", "circle-x",
	"loader-circle", "chevron-down", "chevron-up", "arrow-right", "circle-help", "check", "minus", "plus",
	"chevron-left",
	"inbox", "circle", "table-2", "file-text", "move-diagonal-2",
}
