import QtQuick
import QtQuick.Controls

TextField {
    id: control
    property bool search: false
    property bool launcherSearch: false
    property bool inputPending: false
    property bool available: true
    enabled: available && !inputPending
    property var controlStyle: runixControlStyle
    property string errorText: ""
    property var editLifecycle: null
    Keys.onShortcutOverride: function(event) {
        if (inputMethodComposing && event.key === Qt.Key_Escape && event.modifiers === Qt.NoModifier)
            event.accepted = true
    }
    Accessible.description: errorText
    color: controlStyle.foreground(control)
    placeholderTextColor: controlStyle.inputAvailable(control) ? controlStyle.placeholder : controlStyle.disabled
    selectByMouse: true
    cursorDelegate: Rectangle {
        width: 1
        height: control.cursorRectangle.height
        color: controlStyle.caret
        visible: control.cursorVisible && control.enabled && !control.readOnly
    }
    selectionColor: controlStyle.selection
    selectedTextColor: controlStyle.selectedText
    palette.highlight: controlStyle.selection
    palette.highlightedText: controlStyle.selectedText
    implicitHeight: Math.max(controlStyle.fieldHeight, contentHeight + topPadding + bottomPadding)
    padding: launcherSearch ? 12 : search ? 9 : 6
    leftPadding: launcherSearch ? 44 : search ? 11 : controlStyle.spacing
    rightPadding: launcherSearch ? controlStyle.contentInset : leftPadding
    background: Item {
        Rectangle {
            anchors.fill: parent
            anchors.margins: -2
            radius: controlStyle.radius + 2
            color: "transparent"
            border.width: control.activeFocus && !control.launcherSearch ? 2 : 0
            border.color: controlStyle.focus
        }
        Rectangle {
            anchors.fill: parent
            radius: controlStyle.radius
            color: control.readOnly || control.search || control.launcherSearch ? "transparent" : controlStyle.surface
            border.width: control.search || control.launcherSearch ? 0 : 1
            border.color: !controlStyle.inputAvailable(control) ? controlStyle.disabledBorder
                : control.errorText.length > 0 ? controlStyle.error
                    : control.hovered && !control.readOnly
                        ? controlStyle.hoverBorder : controlStyle.fieldBorder
            Rectangle {
                anchors.left: parent.left
                anchors.right: parent.right
                anchors.bottom: parent.bottom
                height: 1
                color: control.search || control.launcherSearch ? controlStyle.separator : "transparent"
            }
        }
        Loader {
            anchors.left: parent.left
            anchors.leftMargin: controlStyle.contentInset
            anchors.verticalCenter: parent.verticalCenter
            width: 20
            height: 20
            active: control.launcherSearch
            sourceComponent: runixIconComponent
            onLoaded: {
                item.name = "search"
                item.size = 20
                item.color = Qt.binding(() => controlStyle.secondary)
            }
        }
    }
}
