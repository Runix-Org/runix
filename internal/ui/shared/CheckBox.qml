import QtQuick
import QtQuick.Controls

CheckBox {
    id: control
    property bool available: true
    property bool inputPending: false
    enabled: available && !inputPending
    spacing: runixControlStyle.spacing
    background: Rectangle {
        color: runixControlStyle.wash(control)
    }
    contentItem: Text {
        text: control.text
        font: control.font
        color: runixControlStyle.foreground(control)
        verticalAlignment: Text.AlignVCenter
        leftPadding: control.indicator.width + control.spacing
    }
    indicator: Item {
        implicitWidth: 18
        implicitHeight: 18
        x: control.text ? 0 : (control.width - width) / 2
        y: (control.height - height) / 2
        Rectangle {
            anchors.fill: parent
            radius: 4
            color: control.checked && runixControlStyle.inputAvailable(control) ? runixControlStyle.selectedFill : "transparent"
            border.width: control.checked && runixControlStyle.inputAvailable(control) ? 0 : 1
            border.color: runixControlStyle.inputAvailable(control) ? runixControlStyle.unchecked : runixControlStyle.disabled
            Loader {
                anchors.centerIn: parent
                width: 13
                height: 13
                active: control.checked || control.checkState === Qt.PartiallyChecked
                sourceComponent: runixIconComponent
                onLoaded: {
                    item.name = Qt.binding(() => control.checkState === Qt.PartiallyChecked ? "minus" : "check")
                    item.size = 13
                    item.color = Qt.binding(() => runixControlStyle.inputAvailable(control) && control.checked
                        ? runixControlStyle.onChecked : runixControlStyle.disabled)
                }
            }
        }
        Rectangle {
            anchors.fill: parent
            anchors.margins: -2
            radius: 6
            color: "transparent"
            border.width: runixControlStyle.focusVisible(control) ? 2 : 0
            border.color: runixControlStyle.focus
        }
    }
}
