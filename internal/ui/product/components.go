package product

import (
	_ "embed"
	"fmt"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/qml"
	"runix/internal/ui/qmlasset"
)

//go:embed AppearanceSettings.qml.gz
var appearanceDocumentGzip string

var appearanceDocument = qmlasset.MustDecode("AppearanceSettings.qml", appearanceDocumentGzip)

//go:embed ThemePreview.qml.gz
var themePreviewDocumentGzip string

var themePreviewDocument = qmlasset.MustDecode("ThemePreview.qml", themePreviewDocumentGzip)

//go:embed BrowserSettings.qml.gz
var browserDocumentGzip string

var browserDocument = qmlasset.MustDecode("BrowserSettings.qml", browserDocumentGzip)

//go:embed CalculatorSettings.qml.gz
var calculatorSettingsDocumentGzip string

var calculatorSettingsDocument = qmlasset.MustDecode("CalculatorSettings.qml", calculatorSettingsDocumentGzip)

//go:embed NetworkSettings.qml.gz
var networkSettingsDocumentGzip string

var networkSettingsDocument = qmlasset.MustDecode("NetworkSettings.qml", networkSettingsDocumentGzip)

//go:embed ShortcutForm.qml.gz
var shortcutFormDocumentGzip string

var shortcutFormDocument = qmlasset.MustDecode("ShortcutForm.qml", shortcutFormDocumentGzip)

//go:embed ShortcutGroupForm.qml.gz
var shortcutGroupFormDocumentGzip string

var shortcutGroupFormDocument = qmlasset.MustDecode("ShortcutGroupForm.qml", shortcutGroupFormDocumentGzip)

//go:embed ShortcutGroups.qml.gz
var shortcutGroupsDocumentGzip string

var shortcutGroupsDocument = qmlasset.MustDecode("ShortcutGroups.qml", shortcutGroupsDocumentGzip)

//go:embed AliasForm.qml.gz
var aliasFormDocumentGzip string

var aliasFormDocument = qmlasset.MustDecode("AliasForm.qml", aliasFormDocumentGzip)

//go:embed TranslateView.qml.gz
var translateDocumentGzip string

var translateDocument = qmlasset.MustDecode("TranslateView.qml", translateDocumentGzip)

//go:embed TranslatorSettings.qml.gz
var translatorSettingsDocumentGzip string

var translatorSettingsDocument = qmlasset.MustDecode("TranslatorSettings.qml", translatorSettingsDocumentGzip)

//go:embed NotesView.qml.gz
var notesDocumentGzip string

var notesDocument = qmlasset.MustDecode("NotesView.qml", notesDocumentGzip)

//go:embed NotesSettings.qml.gz
var notesSettingsDocumentGzip string

var notesSettingsDocument = qmlasset.MustDecode("NotesSettings.qml", notesSettingsDocumentGzip)

//go:embed StorageSettings.qml.gz
var storageSettingsDocumentGzip string

var storageSettingsDocument = qmlasset.MustDecode("StorageSettings.qml", storageSettingsDocumentGzip)

//go:embed StorageInformation.qml.gz
var storageInformationDocumentGzip string

var storageInformationDocument = qmlasset.MustDecode("StorageInformation.qml", storageInformationDocumentGzip)

//go:embed ApplicationPreview.qml.gz
var applicationPreviewDocumentGzip string

var applicationPreviewDocument = qmlasset.MustDecode("ApplicationPreview.qml", applicationPreviewDocumentGzip)

//go:embed HotkeyRecovery.qml.gz
var hotkeyRecoveryDocumentGzip string

var hotkeyRecoveryDocument = qmlasset.MustDecode("HotkeyRecovery.qml", hotkeyRecoveryDocumentGzip)

// productResource registers a component without creating its visual tree.
// The engine owns the component on both successful and failed installation.
type productResource struct {
	name, path, description string
	data                    []byte
}

func (r productResource) install(engine *qml.QQmlApplicationEngine) error {
	component := qml.NewQQmlComponent2(engine.QQmlEngine)
	component.SetParent(engine.QObject)
	url := qt.NewQUrl3("qrc:/runix/product/" + r.path)
	component.SetData(r.data, url)
	url.Delete()
	if !component.IsReady() {
		return fmt.Errorf("load %s: %s", r.description, component.ErrorString())
	}
	engine.RootContext().SetContextProperty(r.name, component.QObject)
	return nil
}

func installProductComponents(engine *qml.QQmlApplicationEngine) error {
	for _, resource := range [...]productResource{
		{"runixThemePreviewComponent", "ThemePreview.qml", "theme preview", themePreviewDocument},
		{"runixAppearanceSettingsComponent", "AppearanceSettings.qml", "appearance settings", appearanceDocument},
		{"runixBrowserSettingsComponent", "BrowserSettings.qml", "browser settings", browserDocument},
		{
			"runixCalculatorSettingsComponent", "CalculatorSettings.qml",
			"calculator settings", calculatorSettingsDocument,
		},
		{"runixShortcutGroupsComponent", "ShortcutGroups.qml", "shortcut groups", shortcutGroupsDocument},
		{"runixNetworkSettingsComponent", "NetworkSettings.qml", "general settings", networkSettingsDocument},
		{"runixShortcutGroupFormComponent", "ShortcutGroupForm.qml", "shortcut group form", shortcutGroupFormDocument},
		{"runixShortcutFormComponent", "ShortcutForm.qml", "shortcut form", shortcutFormDocument},
		{"runixAliasFormComponent", "AliasForm.qml", "alias form", aliasFormDocument},
		{
			"runixApplicationPreviewComponent", "ApplicationPreview.qml",
			"application preview", applicationPreviewDocument,
		},
		{"runixHotkeyRecoveryComponent", "HotkeyRecovery.qml", "hotkey recovery", hotkeyRecoveryDocument},
		{"runixTranslateComponent", "TranslateView.qml", "Translate", translateDocument},
		{"runixNotesComponent", "NotesView.qml", "Notes", notesDocument},
		{"runixNotesSettingsComponent", "NotesSettings.qml", "Notes settings", notesSettingsDocument},
		{"runixStorageSettingsComponent", "StorageSettings.qml", "storage settings", storageSettingsDocument},
		{
			"runixTranslatorSettingsComponent", "TranslatorSettings.qml",
			"translator settings", translatorSettingsDocument,
		},
		{
			"runixStorageInformationComponent", "StorageInformation.qml",
			"storage information", storageInformationDocument,
		},
	} {
		if err := resource.install(engine); err != nil {
			return err
		}
	}
	return nil
}
