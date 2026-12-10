package product

import (
	_ "embed"
	"fmt"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/qml"
)

//go:embed AppearanceSettings.qml
var appearanceDocument []byte

//go:embed ThemePreview.qml
var themePreviewDocument []byte

//go:embed BrowserSettings.qml
var browserDocument []byte

//go:embed CalculatorSettings.qml
var calculatorSettingsDocument []byte

//go:embed NetworkSettings.qml
var networkSettingsDocument []byte

//go:embed ShortcutForm.qml
var shortcutFormDocument []byte

//go:embed ShortcutGroupForm.qml
var shortcutGroupFormDocument []byte

//go:embed ShortcutGroups.qml
var shortcutGroupsDocument []byte

//go:embed AliasForm.qml
var aliasFormDocument []byte

//go:embed TranslateView.qml
var translateDocument []byte

//go:embed TranslatorSettings.qml
var translatorSettingsDocument []byte

//go:embed NotesView.qml
var notesDocument []byte

//go:embed NotesSettings.qml
var notesSettingsDocument []byte

//go:embed StorageSettings.qml
var storageSettingsDocument []byte

//go:embed StorageInformation.qml
var storageInformationDocument []byte

//go:embed ApplicationPreview.qml
var applicationPreviewDocument []byte

//go:embed HotkeyRecovery.qml
var hotkeyRecoveryDocument []byte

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
