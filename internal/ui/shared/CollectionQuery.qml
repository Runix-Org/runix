import QtQuick
import QtQuick.Controls

FocusScope {
    id: root
    property string text: ""
    property string placeholderText: ""
    property bool search: false
    property bool launcherSearch: false
    property bool inputAllowed: true
    property bool pageNavigation: false
    readonly property alias editor: field.item
    signal queryEdited(string text)
    signal moveRequested(int delta)
    signal primaryRequested()
    signal pageRequested(int delta)
    implicitHeight: field.item ? field.item.implicitHeight : runixControlStyle.fieldHeight
    onTextChanged: if (field.item && field.item.text !== text) field.item.text = text

    Loader {
        id: field
        anchors.fill: parent
        sourceComponent: runixTextFieldComponent
        onLoaded: {
            item.text = root.text
            item.placeholderText = Qt.binding(() => root.placeholderText)
            item.search = Qt.binding(() => root.search)
            item.launcherSearch = Qt.binding(() => root.launcherSearch)
            item.enabled = Qt.binding(() => root.inputAllowed)
            item.textEdited.connect(() => root.queryEdited(item.text))
            item.Keys.pressed.connect(event => root.routeKey(event, item))
        }
    }
    function routeKey(event, target) {
        target = target || editor
        if (!inputAllowed || !target) return false
        if (target.inputMethodComposing || (event.modifiers & ~Qt.KeypadModifier) !== Qt.NoModifier) {
            event.accepted = false
            return false
        }
        if (event.key === Qt.Key_Up || event.key === Qt.Key_Down) {
            moveRequested(event.key === Qt.Key_Up ? -1 : 1)
            event.accepted = true
            return true
        }
        if ((event.key === Qt.Key_Return || event.key === Qt.Key_Enter) && !event.isAutoRepeat) {
            primaryRequested()
            event.accepted = true
            return true
        }
        if (pageNavigation && (event.key === Qt.Key_PageUp || event.key === Qt.Key_PageDown)) {
            pageRequested(event.key === Qt.Key_PageUp ? -1 : 1)
            event.accepted = true
            return true
        }
        return false
    }
}
