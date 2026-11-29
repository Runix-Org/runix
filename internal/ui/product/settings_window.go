package product

import (
	_ "embed"

	"github.com/mappu/miqt/qt6/qml"
	"runix/internal/ui/settingsnavigation"
)

//go:embed SettingsWindow.qml
var settingsWindowDocument []byte

//go:embed ShortcutSettings.qml
var shortcutSettingsDocument []byte

func installSettingsHost(engine *qml.QQmlApplicationEngine) error {
	settingsnavigation.Install(engine)
	for _, resource := range [...]productResource{
		{
			"runixShortcutSettingsComponent", "ShortcutSettings.qml",
			"settings window resource", shortcutSettingsDocument,
		},
		{"runixSettingsWindowComponent", "SettingsWindow.qml", "settings window resource", settingsWindowDocument},
	} {
		if err := resource.install(engine); err != nil {
			return err
		}
	}
	return nil
}
