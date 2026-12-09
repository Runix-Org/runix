package product

import (
	_ "embed"
	"encoding/json"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/qml"
	"runix/data/licenses"
	"runix/internal/ui/settingsnavigation"
)

//go:embed AboutLicenses.qml
var aboutLicensesDocument []byte

//go:embed SettingsWindow.qml
var settingsWindowDocument []byte

//go:embed ShortcutSettings.qml
var shortcutSettingsDocument []byte

//go:embed CalculatorInformation.qml
var calculatorInformationDocument []byte

func installSettingsHost(engine *qml.QQmlApplicationEngine) error {
	components, loadErr := licenses.Load()
	encoded := []byte("[]")
	var inventoryError string
	if loadErr != nil {
		inventoryError = loadErr.Error()
	} else {
		var encodeErr error
		encoded, encodeErr = json.Marshal(components)
		if encodeErr != nil {
			inventoryError = encodeErr.Error()
			encoded = []byte("[]")
		}
	}
	property := qt.NewQVariant14(string(encoded))
	engine.RootContext().SetContextProperty2("runixThirdPartyLicenses", property)
	property.Delete()
	resourceError := qt.NewQVariant14(inventoryError)
	engine.RootContext().SetContextProperty2("runixThirdPartyLicensesError", resourceError)
	resourceError.Delete()
	settingsnavigation.Install(engine)
	for _, resource := range [...]productResource{
		{
			"runixCalculatorInformationComponent", "CalculatorInformation.qml",
			"calculator information", calculatorInformationDocument,
		},
		{"runixAboutLicensesComponent", "AboutLicenses.qml", "third-party licenses", aboutLicensesDocument},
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
