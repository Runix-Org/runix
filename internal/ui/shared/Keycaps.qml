import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

Item {
    id: root
    property string text: ""
    property var controlStyle: runixControlStyle
    property string accessibleText: text
    property bool compact: false
    property bool presentationEnabled: enabled
    property real spacing: controlStyle.spacing / 2
    implicitHeight: content.implicitHeight
    implicitWidth: {
        let total = 0
        let count = 0
        for (let i = 0; i < content.children.length; i++) {
            const childWidth = content.children[i].implicitWidth
            if (childWidth > 0) { total += childWidth; count++ }
        }
        return total + Math.max(0, count - 1) * root.spacing
    }
    Accessible.role: Accessible.StaticText
    Accessible.name: accessibleText
    Loader {
        active: root.hovered && root.accessibleText.length > 0
        sourceComponent: runixToolTipComponent
        onLoaded: {
            item.text = root.accessibleText
            item.delay = 500
            item.timeout = 5000
            item.x = 0
            item.y = root.height + 4
            item.open()
        }
    }
    property bool hovered: pointer.containsMouse
    function keyTokens() {
        return text.includes(" + ") ? text.split(" + ") : text.split("+").map(part => part.trim())
    }
    Flow {
        id: content
        anchors.verticalCenter: parent.verticalCenter
        width: root.width > 0 ? root.width : implicitWidth
        spacing: root.spacing
        flow: Flow.LeftToRight
        Repeater {
            model: {
                const keys = root.keyTokens()
                const items = []
                keys.forEach((key, index) => {
                    if (index > 0) items.push({key: "+", separator: true})
                    items.push({key: key, separator: false})
                })
                return items
            }
            delegate: Rectangle {
                required property var modelData
                implicitWidth: label.implicitWidth + (modelData.separator ? 0 : root.compact ? 10 : 14)
                implicitHeight: label.implicitHeight + 6
                width: implicitWidth
                height: implicitHeight
                radius: root.controlStyle.radius
                color: modelData.separator ? "transparent" : root.controlStyle.button
                border.width: modelData.separator ? 0 : 1
                border.color: root.controlStyle.separator
                Text {
                    id: label
                    anchors.centerIn: parent
                    text: modelData.key
                    textFormat: Text.PlainText
                    color: root.presentationEnabled ? root.controlStyle.text : root.controlStyle.disabled
                    font.bold: true
                }
            }
        }
    }
    MouseArea { id: pointer; anchors.fill: parent; hoverEnabled: true; acceptedButtons: Qt.NoButton }
}
