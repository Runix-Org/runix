// Package icons contains the pinned, bundled Lucide SVG artwork used by runix.
package icons

import (
	"embed"
	"fmt"
)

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
	notices, err := NoticesChecked()
	if err != nil {
		panic(err)
	}
	return notices
}

// NoticesChecked returns the embedded provenance and license texts or an honest read error.
func NoticesChecked() (map[string]string, error) {
	notices := make(map[string]string, 3)
	for _, name := range []string{"LICENSE", "FEATHER-LICENSE", "UPSTREAM"} {
		data, err := files.ReadFile(name)
		if err != nil {
			return nil, fmt.Errorf("read embedded icon notice %s: %w", name, err)
		}
		notices[name] = string(data)
	}
	return notices, nil
}

var names = []string{
	"app-window", "search", "settings", "palette", "keyboard", "globe", "network", "calculator",
	"languages", "link", "bell", "pin", "info", "circle-check", "triangle-alert", "circle-x",
	"loader-circle", "chevron-down", "chevron-up", "arrow-right", "circle-help", "check", "minus", "plus",
	"chevron-left", "arrow-left-right", "copy", "download",
	"inbox", "circle", "table-2", "file-text", "move-diagonal-2", "folder",
	"pencil", "star", "star-off", "tag", "keyboard-off", "rotate-ccw", "refresh-cw", "trash-2", "history",
	"save", "pin-off", "external-link", "x", "upload", "play", "ban", "eraser", "clipboard-paste", "wrench", "eye",
}
