package product

import (
	_ "embed"
	"encoding/json"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/qml"
	"runix/data/licenses"
	"runix/internal/ui/qmlasset"
	"runix/internal/ui/settingsnavigation"
)

//go:embed AboutLicenses.qml.gz
var aboutLicensesDocumentGzip string

var aboutLicensesDocument = qmlasset.MustDecode("AboutLicenses.qml", aboutLicensesDocumentGzip)

//go:embed SettingsWindow.qml.gz
var settingsWindowDocumentGzip string

var settingsWindowDocument = qmlasset.MustDecode("SettingsWindow.qml", settingsWindowDocumentGzip)

//go:embed ShortcutSettings.qml.gz
var shortcutSettingsDocumentGzip string

var shortcutSettingsDocument = qmlasset.MustDecode("ShortcutSettings.qml", shortcutSettingsDocumentGzip)

//go:embed CalculatorInformation.qml.gz
var calculatorInformationDocumentGzip string

var calculatorInformationDocument = qmlasset.MustDecode("CalculatorInformation.qml", calculatorInformationDocumentGzip)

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
