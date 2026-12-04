// Package branding embeds Runix-owned artwork, separate from third-party icons.
package branding

import _ "embed"

// Symbol is the original monochrome Runix mirror mark supplied for this project.
// Its geometry is shared by the interface, tray and system application icon.
//
//go:embed runix.svg
var Symbol string

// UniversalColor is the fixed brand color for standalone system artwork.
const UniversalColor = "#168D7D"
