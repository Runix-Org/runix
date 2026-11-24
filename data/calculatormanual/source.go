// Package calculatormanual contains the embedded offline calculator manual.
package calculatormanual

import "embed"

// Assets contains the static files served by the calculator manual owner.
//
//go:embed index.html style.css
var Assets embed.FS
