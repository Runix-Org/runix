// Package branding renders the trusted embedded Runix mark on the GUI thread.
package branding

import (
	"fmt"
	"runtime"
	"strings"

	artwork "runix/data/branding"

	qt "github.com/mappu/miqt/qt6"
)

// NewIcon renders density-independent tray/window representations in a fixed RGB color.
// The caller owns the returned icon. Call only on the GUI thread.
func NewIcon(color string) *qt.QIcon {
	if len(color) != 7 || color[0] != '#' || strings.IndexFunc(color[1:], func(r rune) bool {
		return (r < '0' || r > '9') && (r < 'a' || r > 'f') && (r < 'A' || r > 'F')
	}) >= 0 {
		panic("invalid Runix icon color")
	}
	tinted := strings.ReplaceAll(artwork.Symbol, "currentColor", color)
	icon := qt.NewQIcon()
	runtime.SetFinalizer(icon, nil)
	for _, size := range [...]int{16, 22, 32, 48, 64, 128} {
		document := strings.Replace(tinted, `width="32" height="32"`,
			fmt.Sprintf(`width="%d" height="%d"`, size, size), 1)
		pixmap := qt.NewQPixmap()
		runtime.SetFinalizer(pixmap, nil)
		if !pixmap.LoadFromData4([]byte(document), "SVG") {
			pixmap.Delete()
			icon.Delete()
			panic("bundled Runix icon could not be decoded")
		}
		icon.AddPixmap(pixmap)
		pixmap.Delete()
	}
	return icon
}

// InstallApplicationIcon sets the shared native window icon before windows are created.
func InstallApplicationIcon() {
	icon := NewIcon(artwork.UniversalColor)
	qt.QGuiApplication_SetWindowIcon(icon)
	icon.Delete()
}
