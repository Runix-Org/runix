package shared

import (
	"embed"
	"fmt"
	"runtime"

	"runix/data/branding"
	"runix/data/icons"
	markdownui "runix/internal/ui/markdown"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/qml"
	"runix/internal/ui/qmlasset"
)

//go:embed *.qml.gz
var controls embed.FS

// Install exposes the shared native controls to one engine. The engine owns all Qt resources.
func Install(engine *qml.QQmlApplicationEngine) error {
	if err := installPhysicalShortcuts(); err != nil {
		return err
	}
	if err := markdownui.Install(engine); err != nil {
		return err
	}
	assets := icons.Assets()
	assets["runix"] = branding.Symbol
	values := make(map[string]qt.QVariant, len(assets))
	for name, svg := range assets {
		value := qt.NewQVariant14(svg)
		runtime.SetFinalizer(value, nil)
		values[name] = *value
	}
	iconAssets := qt.NewQVariant20(values)
	for _, value := range values {
		value.Delete()
	}
	engine.RootContext().SetContextProperty2("runixIconAssets", iconAssets)
	iconAssets.Delete()
	resources := [...]struct{ name, context string }{
		{"ControlStyle", "runixControlStyle"},
		{"Icon", "runixIconComponent"},
		{"Keycaps", "runixKeycapsComponent"},
		{"HotkeyRecorder", "runixHotkeyRecorderComponent"},
		{"TextField", "runixTextFieldComponent"},
		{"TextArea", "runixTextAreaComponent"},
		{"FieldError", "runixFieldErrorComponent"},
		{"SettingsEdit", "runixSettingsEditComponent"},
		{"SettingsTextEditor", "runixSettingsTextEditorComponent"},
		{"SettingsRow", "runixSettingsRowComponent"},
		{"SettingsSection", "runixSettingsSectionComponent"},
		{"SettingsTable", "runixSettingsTableComponent"},
		{"Button", "runixButtonComponent"},
		{"CheckBox", "runixCheckBoxComponent"},
		{"RadioButton", "runixRadioButtonComponent"},
		{"Switch", "runixSwitchComponent"},
		{"Slider", "runixSliderComponent"},
		{"ComboBox", "runixComboBoxComponent"},
		{"Menu", "runixMenuComponent"},
		{"MenuItem", "runixMenuItemComponent"},
		{"Popup", "runixPopupComponent"},
		{"ToolTip", "runixToolTipComponent"},
		{"Supporting", "runixSupportingComponent"},
		{"TextBadge", "runixTextBadgeComponent"},
		{"CollectionRow", "runixCollectionRowComponent"},
		{"CollectionList", "runixCollectionListComponent"},
		{"CollectionQuery", "runixCollectionQueryComponent"},
		{"DetailView", "runixDetailViewComponent"},
		{"DetailHeader", "runixDetailHeaderComponent"},
		{"DetailSection", "runixDetailSectionComponent"},
		{"DetailText", "runixDetailTextComponent"},
		{"DetailLink", "runixDetailLinkComponent"},
		{"DetailTags", "runixDetailTagsComponent"},
		{"DetailStatus", "runixDetailStatusComponent"},
		{"DetailDivider", "runixDetailDividerComponent"},
		{"ScrollBar", "runixScrollBarComponent"},
		{"ActionHost", "runixActionHostComponent"},
		{"ActionPanel", "runixActionPanelComponent"},
		{"SearchableChoice", "runixSearchableChoiceComponent"},
		{"SearchableComboBox", "runixSearchableComboBoxComponent"},
		{"OrderedList", "runixOrderedListComponent"},
		{"OrderedLanguageEditor", "runixOrderedLanguageEditorComponent"},
		{"ActionFooter", "runixActionFooterComponent"},
		{"CalculatorCard", "runixCalculatorCardComponent"},
		{"ConfirmationDialog", "runixConfirmationDialogComponent"},
		{"EmptyState", "runixEmptyStateComponent"},
		{"MarkdownView", "runixMarkdownViewComponent"},
		{"MarkdownEditor", "runixMarkdownEditorComponent"},
	}
	for _, resource := range resources {
		document, err := qmlasset.ReadFile(controls, resource.name+".qml")
		if err != nil {
			return fmt.Errorf("read shared %s: %w", resource.name, err)
		}
		component := qml.NewQQmlComponent2(engine.QQmlEngine)
		component.SetParent(engine.QObject)
		url := qt.NewQUrl3("qrc:/runix/shared/" + resource.name + ".qml")
		component.SetData(document, url)
		url.Delete()
		if !component.IsReady() {
			return fmt.Errorf("load shared %s: %s", resource.name, component.ErrorString())
		}
		if resource.context == "runixControlStyle" {
			style := component.Create(engine.RootContext())
			if style == nil {
				return fmt.Errorf("create shared control style: %s", component.ErrorString())
			}
			// Destroy bound QML objects before the engine's QObject teardown.
			style.SetParent(engine.RootContext().QObject)
			engine.RootContext().SetContextProperty(resource.context, style)
			engine.RootContext().SetContextProperty("runixControlStyleComponent", component.QObject)
		} else {
			engine.RootContext().SetContextProperty(resource.context, component.QObject)
		}
	}
	return nil
}
