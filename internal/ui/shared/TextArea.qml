import QtQuick
import QtQuick.Controls

TextArea {
    id: control
    property bool inputPending: false
    property bool available: true
    enabled: available && !inputPending
    property string errorText: ""
    Keys.onShortcutOverride: event => { if (inputMethodComposing) event.accepted = true }
    color: runixControlStyle.foreground(control)
    Accessible.description: errorText
    placeholderTextColor: runixControlStyle.inputAvailable(control) ? runixControlStyle.placeholder : runixControlStyle.disabled
    selectByMouse: true
    cursorDelegate: Rectangle {
        width: 1
        height: control.cursorRectangle.height
        color: runixControlStyle.caret
        visible: control.cursorVisible && control.enabled && !control.readOnly
    }
    selectionColor: activeAppearance.surfaces.selection
    selectedTextColor: runixControlStyle.selectedText
    palette.highlight: activeAppearance.surfaces.selection
    palette.highlightedText: runixControlStyle.selectedText
    padding: 14
    background: Rectangle {
        radius: runixControlStyle.radius
        color: control.readOnly ? "transparent" : runixControlStyle.surface
        border.width: 1
        border.color: !runixControlStyle.inputAvailable(control) ? runixControlStyle.disabledBorder
            : control.errorText.length > 0 ? runixControlStyle.error
                : control.activeFocus ? runixControlStyle.focus
                    : control.hovered && !control.readOnly
                        ? runixControlStyle.hoverBorder : runixControlStyle.fieldBorder
    }
}
