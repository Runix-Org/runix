// Package manual contains the embedded offline guides.
package manual

import (
	"embed"
	"io/fs"
)

//go:embed calculator/index.html calculator/style.css themes/index.html themes/style.css
var assets embed.FS

// Calculator contains the calculator guide and its stylesheet.
var Calculator fs.FS = section("calculator")

// Themes contains the user theme guide and its stylesheet.
var Themes fs.FS = section("themes")

func section(name string) fs.FS {
	files, err := fs.Sub(assets, name)
	if err != nil {
		panic(err)
	}
	return files
}
