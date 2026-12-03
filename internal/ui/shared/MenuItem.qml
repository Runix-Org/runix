import QtQuick
import QtQuick.Controls

MenuItem {
    id: control
    property bool destructive: false
    implicitHeight: 36
    contentItem: Text {
        text: control.text
        textFormat: Text.PlainText
        font: control.font
        color: !control.enabled ? runixControlStyle.disabled
            : control.destructive ? runixControlStyle.error : runixControlStyle.text
        verticalAlignment: Text.AlignVCenter
        leftPadding: control.checkable ? 34 : 12
        rightPadding: 12
    }
    indicator: Item {
        implicitWidth: 30
        Loader {
            anchors.centerIn: parent
            width: 16; height: 16
            active: control.checked
            sourceComponent: runixIconComponent
            onLoaded: {
                item.name = Qt.binding(() => control.checkable ? "check" : "circle")
                item.size = 16
                item.color = Qt.binding(() => control.enabled ? runixControlStyle.focus : runixControlStyle.disabled)
            }
        }
    }
    background: Item {
        Rectangle {
            anchors.fill: parent
            color: control.highlighted ? runixControlStyle.selectedRow : "transparent"
        }
        Rectangle {
            anchors.fill: parent
            color: control.hovered && !control.highlighted && control.enabled ? runixControlStyle.hover : "transparent"
        }
    }
}
