import QtQuick
import QtQuick.Controls

TextEdit {
    readOnly: true
    selectByMouse: true
    activeFocusOnTab: false
    textFormat: TextEdit.PlainText
    wrapMode: TextEdit.Wrap
    color: runixControlStyle.error
    font.pixelSize: 12
    selectionColor: activeAppearance.surfaces.selection
    selectedTextColor: runixControlStyle.selectedText
    Accessible.role: Accessible.StaticText
    Accessible.name: text
}
