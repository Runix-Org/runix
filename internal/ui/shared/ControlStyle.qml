import QtQuick

QtObject {
    // Bind to the color maps, not their QObject owner, which Qt clears during teardown.
    property var foregrounds: activeAppearance.foregrounds
    property var surfaces: activeAppearance.surfaces
    // Per-engine startup policy; laboratory fixtures use the deterministic neutral locale.
    readonly property var numberLocale: Qt.locale(typeof runixNumberLocale !== "undefined" ? runixNumberLocale : "C")
    function number(value, precision) { return Number(value).toLocaleString(numberLocale, "f", precision) }
    function integer(value) { return number(value, 0) }
    function percent(ratio, precision) {
        return number(ratio * 100, precision) + numberLocale.percent
    }
    readonly property int progressDelayMs: 1000
    // Load only while pending. Unloading cancels the timer and clears the elapsed state.
    readonly property Component progressDelay: Component {
        Timer {
            property bool elapsed: false
            property string operationKey: ""
            interval: runixControlStyle.progressDelayMs
            running: true
            onTriggered: elapsed = true
            onOperationKeyChanged: {
                elapsed = false
                restart()
            }
        }
    }
    readonly property Component busyIndicator: Component {
        Loader {
            id: indicator
            property string operationKey: ""
            property bool reducedMotion: false
            property color tint: runixControlStyle.loader
            active: false
            sourceComponent: runixIconComponent
            onLoaded: {
                item.name = "loader-circle"
                item.size = Qt.binding(() => indicator.height)
                item.color = Qt.binding(() => indicator.tint)
            }
            onOperationKeyChanged: {
                active = false
                delay.restart()
            }
            Timer {
                id: delay
                interval: runixControlStyle.progressDelayMs
                running: true
                onTriggered: indicator.active = true
            }
            RotationAnimator on rotation {
                from: 0; to: 360; duration: 900; loops: Animation.Infinite
                running: indicator.active && indicator.visible && !indicator.reducedMotion
            }
        }
    }
    readonly property color text: foregrounds.primary
    readonly property color secondary: foregrounds.secondary
    readonly property color placeholder: foregrounds.placeholder
    readonly property color disabled: foregrounds.disabled
    readonly property color focus: foregrounds.focus
    readonly property color selectionMarker: foregrounds["selection-marker"]
    readonly property color error: foregrounds["red-text"]
    readonly property color icon: foregrounds["monochrome-icon"]
    readonly property color secondaryIcon: foregrounds["secondary-icon"]
    readonly property color errorIcon: foregrounds["red-icon"]
    readonly property color selectedText: foregrounds["selected-text"]
    readonly property color onChecked: foregrounds["on-checked"]
    readonly property color unchecked: foregrounds["unchecked-outline"]
    readonly property color caret: foregrounds.caret
    readonly property color loader: foregrounds.loader
    readonly property color sliderFill: foregrounds["slider-fill"]
    readonly property color sliderThumb: foregrounds["slider-thumb"]
    readonly property color switchThumb: foregrounds["switch-thumb"]
    readonly property color surface: surfaces.field
    readonly property color fieldBorder: surfaces.border
    readonly property color hoverBorder: surfaces.hover_border
    readonly property color separator: surfaces.separator
    readonly property color disabledBorder: surfaces.disabled_border
    readonly property color button: surfaces.button
    readonly property color selectedFill: surfaces.checked
    readonly property color selection: surfaces.selection
    readonly property color selectedRow: surfaces.selected
    readonly property color track: surfaces.track
    readonly property color disabledTrack: surfaces.disabled_track
    readonly property color hover: surfaces.hover
    readonly property color press: surfaces.press
    readonly property color scrim: surfaces.scrim
    readonly property color popup: surfaces.b1
    readonly property color popupBorder: surfaces.border
    readonly property color scrollThumb: surfaces.scrollbar
    readonly property color scrollHover: surfaces.scrollbar_hover
    readonly property color scrollPressed: surfaces.scrollbar_pressed
    function hueIndex(hue) {
        const names = ["red", "orange", "yellow", "green", "blue", "purple", "magenta"]
        const index = names.indexOf(hue)
        return index < 0 ? 4 : index
    }
    function hueText(hue) { return foregrounds[hue + "-text"] || text }
    function hueIcon(hue) { return foregrounds[hue + "-icon"] || icon }
    function tagFill(hue) { return surfaces["tag_" + hueIndex(hue)] || button }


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
    readonly property int detailInset: 24
    readonly property int detailTitleSize: 24
    readonly property int detailArtworkSize: 64

    function inputAvailable(control) {
        return control.enabled || (control.inputPending === true && control.available && (!control.parent || control.parent.enabled))
    }

    function foreground(control) { return inputAvailable(control) ? text : disabled }

    function focusVisible(control) { return control.visualFocus }

    function wash(control) {
        return !inputAvailable(control) ? "transparent"
            : control.pressed ? press : control.hovered ? hover : "transparent"
    }

}
