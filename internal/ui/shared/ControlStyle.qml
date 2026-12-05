import QtQuick

QtObject {
    // Per-engine startup policy; laboratory fixtures use the deterministic neutral locale.
    property var appearance: activeAppearance
    readonly property var numberLocale: Qt.locale(typeof runixNumberLocale !== "undefined" ? runixNumberLocale : "C")
    function number(value, precision) { return Number(value).toLocaleString(numberLocale, "f", precision) }
    function integer(value) { return number(value, 0) }
    function percent(ratio, precision) {
        return number(ratio * 100, precision) + numberLocale.percent
    }
    readonly property color text: appearance.foregrounds.primary
    readonly property color secondary: appearance.foregrounds.secondary
    readonly property color placeholder: appearance.foregrounds.placeholder
    readonly property color disabled: appearance.foregrounds.disabled
    readonly property color focus: appearance.foregrounds.focus
    readonly property color selectionMarker: appearance.foregrounds["selection-marker"]
    readonly property color error: appearance.foregrounds["red-text"]
    readonly property color icon: appearance.foregrounds["monochrome-icon"]
    readonly property color errorIcon: appearance.foregrounds["red-icon"]
    readonly property color selectedText: appearance.foregrounds["selected-text"]
    readonly property color onChecked: appearance.foregrounds["on-checked"]
    readonly property color unchecked: appearance.foregrounds["unchecked-outline"]
    readonly property color caret: appearance.foregrounds.caret
    readonly property color loader: appearance.foregrounds.loader
    readonly property color sliderFill: appearance.foregrounds["slider-fill"]
    readonly property color sliderThumb: appearance.foregrounds["slider-thumb"]
    readonly property color switchThumb: appearance.foregrounds["switch-thumb"]
    readonly property color surface: appearance.surfaces.field
    readonly property color fieldBorder: appearance.surfaces.border
    readonly property color hoverBorder: appearance.surfaces.hover_border
    readonly property color separator: appearance.surfaces.separator
    readonly property color disabledBorder: appearance.surfaces.disabled_border
    readonly property color button: appearance.surfaces.button
    readonly property color selectedFill: appearance.surfaces.checked
    readonly property color selectedRow: appearance.surfaces.selected
    readonly property color track: appearance.surfaces.track
    readonly property color disabledTrack: appearance.surfaces.disabled_track
    readonly property color hover: appearance.surfaces.hover
    readonly property color press: appearance.surfaces.press
    readonly property color scrim: appearance.surfaces.scrim
    readonly property color popup: appearance.surfaces.b1
    readonly property color popupBorder: appearance.surfaces.border
    readonly property color scrollThumb: appearance.surfaces.scrollbar
    readonly property color scrollHover: appearance.surfaces.scrollbar_hover
    readonly property color scrollPressed: appearance.surfaces.scrollbar_pressed
    function hueIndex(hue) {
        const names = ["red", "orange", "yellow", "green", "blue", "purple", "magenta"]
        const index = names.indexOf(hue)
        return index < 0 ? 4 : index
    }
    function hueText(hue) { return appearance.foregrounds[hue + "-text"] || text }
    function hueIcon(hue) { return appearance.foregrounds[hue + "-icon"] || icon }
    function tagFill(hue) { return appearance.surfaces["tag_" + hueIndex(hue)] || button }


    readonly property int radius: 5
    readonly property int spacing: 8

    // Logical units; Qt's existing interface scale applies exactly once.
    readonly property int contentInset: 16
    readonly property int formLabelWidth: 120
    readonly property int formControlMinWidth: 280
    readonly property int formColumnGap: 16
    readonly property int formRowSpacing: 12
    readonly property int fieldHeight: 30
    readonly property int textAreaHeight: 76
    readonly property int headingSize: 18
    readonly property int titleSize: 20
    readonly property int sectionSpacing: 24
    readonly property int resultIconSize: 32
    readonly property int resultRowSpacing: 10
    readonly property int resultTextSpacing: 8
    readonly property int resultRowPadding: 8
    readonly property int resultHorizontalPadding: 12
    readonly property int resultTitleSize: 14
    readonly property int resultSectionSize: 12
    readonly property int resultSectionSpacing: 8
    readonly property int textBadgeSize: 12
    readonly property int textBadgePadding: 4
    readonly property int textBadgeRadius: 3
    readonly property int settingsGroupMaxWidth: 800
    readonly property int settingsGroupRadius: 10
    readonly property int settingsRowInset: 16
    readonly property int settingsRowPadding: 10
    readonly property int settingsRowMinHeight: 44
    readonly property int settingsDescriptionGap: 4
    readonly property int settingsSectionSize: 14

    function foreground(control) { return control.enabled ? text : disabled }

    function focusVisible(control) { return control.visualFocus }

    function wash(control) {
        return !control.enabled ? "transparent"
            : control.pressed ? press : control.hovered ? hover : "transparent"
    }

}
