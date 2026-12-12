// Package windowpolicy provides a Qt-native, logical-coordinate window policy.
package windowpolicy

import (
	_ "embed"
	"fmt"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/qml"
	"runix/internal/ui/qmlasset"
)

//go:embed Policy.qml.gz
var documentGzip string

var document = qmlasset.MustDecode("Policy.qml", documentGzip)

// Install exposes windowPolicy in the engine context. The engine owns its lifetime.
// Call on the GUI thread before loading the visual tree.
func Install(engine *qml.QQmlApplicationEngine) error {
	return install(engine, "windowPolicy", false)
}

// InstallSettings installs a second policy instance for the independent settings window.
func InstallSettings(engine *qml.QQmlApplicationEngine) error {
	return install(engine, "settingsWindowPolicy", true)
}

func install(engine *qml.QQmlApplicationEngine, property string, settings bool) error {
	component := qml.NewQQmlComponent2(engine.QQmlEngine)
	defer component.Delete()
	url := qt.NewQUrl3("qrc:/runix/windowpolicy/Policy.qml")
	defer url.Delete()
	component.SetData(document, url)
	if !component.IsReady() {
		return fmt.Errorf("load window policy: %s", component.ErrorString())
	}
	object := component.Create(engine.RootContext())
	if object == nil {
		return fmt.Errorf("create window policy: %s", component.ErrorString())
	}
	object.SetParent(engine.RootContext().QObject)
	if settings {
		value := qt.NewQVariant8(true)
		object.SetProperty("settingsWindow", value)
		value.Delete()
	}
	engine.RootContext().SetContextProperty(property, object)
	return nil
}
