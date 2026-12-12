import QtQuick
import QtQuick.Controls
import QtQuick.Window

// The choice adapter owns selection and filtering. The native combo owns popup
// placement and input; never commit Qt's transient highlighted index.
ComboBox {
    id: control
    property var snapshot: ({generation: "", query: "", rows: []})
    property string currentId: ""
    property string contextKey: ""
    property Item fallbackFocus: null
    property string title: "Choose an option"
    property bool allowed: true
    property bool preserveOpenOnCatalogChange: false
    property string displayLabel: ""
    property string secondaryLabel: ""
    property string emptyText: "No choices found"
    readonly property bool opened: popup.visible
    signal filterRequested(string query)
    signal chosen(string id, string generation)
    function inspect() { return choice.item ? choice.item.inspect() : null }
    function open() {
        if (!allowed || !enabled || !visible || opened) return false
        popup.open()
        return opened
    }
    displayText: displayLabel + (secondaryLabel ? " · " + secondaryLabel : "")
    Accessible.name: title
    Accessible.description: displayText
    implicitWidth: Math.max(120, contentItem.implicitWidth + 52)
    implicitHeight: Math.max(runixControlStyle.fieldHeight, contentItem.implicitHeight + 12)
    padding: 0
    focusPolicy: Qt.StrongFocus
    wheelEnabled: false
    Keys.onPressed: event => {
        if (event.modifiers === Qt.NoModifier && [Qt.Key_Return, Qt.Key_Enter, Qt.Key_Down, Qt.Key_Up].includes(event.key)) {
            if (!event.isAutoRepeat) open()
            event.accepted = true
        }
    }
    contentItem: Item {
        implicitWidth: label.implicitWidth + suffix.implicitWidth
        implicitHeight: label.implicitHeight
        Text {
            id: label
            x: 12
            height: parent.height
            width: Math.max(0, Math.min(implicitWidth, parent.width - 40 - suffix.width))
            text: control.displayLabel
            textFormat: Text.PlainText
            font: control.font
            color: runixControlStyle.foreground(control)
            verticalAlignment: Text.AlignVCenter
            elide: Text.ElideRight
        }
        Text {
            id: suffix
            x: label.x + label.width
            height: parent.height
            width: Math.min(implicitWidth, Math.max(0, (parent.width - 40) / 2))
            text: control.secondaryLabel ? " · " + control.secondaryLabel : ""
            textFormat: Text.PlainText
            font: control.font
            color: control.enabled ? runixControlStyle.secondary : runixControlStyle.disabled
            verticalAlignment: Text.AlignVCenter
            elide: Text.ElideRight
        }
    }
    indicator: Loader {
        x: control.width - 24
        y: (control.height - height) / 2
        width: 16; height: 16
        sourceComponent: runixIconComponent
        onLoaded: {
            item.name = "chevron-down"
            item.size = 16
            item.color = Qt.binding(() => control.enabled ? runixControlStyle.icon : runixControlStyle.disabled)
        }
    }
    background: Rectangle {
        radius: runixControlStyle.radius
        color: runixControlStyle.surface
        border.width: control.activeFocus ? 2 : 1
        border.color: control.activeFocus ? runixControlStyle.focus : !control.enabled ? runixControlStyle.disabledBorder
            : control.hovered ? runixControlStyle.hoverBorder : runixControlStyle.fieldBorder
    }
    Loader {
        sourceComponent: runixToolTipComponent
        onLoaded: {
            item.parent = control
            item.text = Qt.binding(() => control.displayText)
            item.visible = Qt.binding(() => control.hovered && !control.opened && (label.truncated || suffix.truncated))
        }
    }
    popup: Popup {
        id: menu
        y: control.height
        width: Math.min(Math.max(control.width, runixControlStyle.formControlMinWidth),
            Math.max(0, (control.Window.window ? control.Window.window.width : 0) - 2 * margins))
        height: Math.max(0, Math.min(360, choice.item ? choice.item.preferredHeight : 0,
            (control.Window.window ? control.Window.window.height : 0) - 2 * margins))
        margins: runixControlStyle.spacing
        padding: 0
        background: null
        closePolicy: Popup.CloseOnPressOutside
        onOpened: {
            if (!choice.item || !choice.item.open()) close()
        }
        onClosed: if (choice.item) choice.item.close(true)
        contentItem: Loader {
            id: choice
            sourceComponent: runixSearchableChoiceComponent
            onLoaded: {
                item.embedded = true
                item.allowed = Qt.binding(() => control.allowed && control.visible && control.enabled)
                item.snapshot = Qt.binding(() => control.snapshot)
                item.currentId = Qt.binding(() => control.currentId)
                item.contextKey = Qt.binding(() => control.contextKey)
                item.fallbackFocus = Qt.binding(() => control.fallbackFocus)
                item.title = Qt.binding(() => control.title)
                item.preserveOpenOnCatalogChange = Qt.binding(() => control.preserveOpenOnCatalogChange)
                item.filterPlaceholder = "Search"
                item.emptyText = Qt.binding(() => control.emptyText)
                item.showCodes = false
                item.filterRequested.connect(query => control.filterRequested(query))
                item.chosen.connect((id, generation) => control.chosen(id, generation))
                item.openedChanged.connect(function() { if (choice.item && !choice.item.opened) menu.close() })
            }
        }
    }
}
