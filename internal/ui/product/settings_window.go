package product

import (
	_ "embed"
	"fmt"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/qml"
	"runix/internal/ui/settingsnavigation"
)

//go:embed SettingsWindow.qml
var settingsWindowDocument []byte

//go:embed ShortcutSettings.qml
var shortcutSettingsDocument []byte

func installSettingsHost(engine *qml.QQmlApplicationEngine) error {
	settingsnavigation.Install(engine)
	for _, resource := range []struct {
		name string
		path string
		data []byte
	}{
		{"runixShortcutSettingsComponent", "ShortcutSettings.qml", shortcutSettingsDocument},
		{"runixSettingsWindowComponent", "SettingsWindow.qml", settingsWindowDocument},
	} {
		component := qml.NewQQmlComponent2(engine.QQmlEngine)
		component.SetParent(engine.QObject)
		url := qt.NewQUrl3("qrc:/runix/product/" + resource.path)
		component.SetData(resource.data, url)
		url.Delete()
		if !component.IsReady() {
			return fmt.Errorf("load settings window resource: %s", component.ErrorString())
		}
		engine.RootContext().SetContextProperty(resource.name, component.QObject)
	}
	return nil
}
