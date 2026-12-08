package shared

/*
#cgo CXXFLAGS: -std=c++17
#cgo pkg-config: Qt6Quick Qt6Gui Qt6Qml xkbcommon
int runix_physical_shortcuts_install(void);
*/
import "C"

import "fmt"

//go:generate sh -c "$(pkg-config --variable=libexecdir Qt6Core)/moc physical_shortcut.h -o physical_shortcut_moc.inc"

func installPhysicalShortcuts() error {
	if C.runix_physical_shortcuts_install() == 0 {
		return fmt.Errorf("initialize physical shortcuts with the US XKB keymap")
	}
	return nil
}
