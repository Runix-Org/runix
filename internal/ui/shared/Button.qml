import QtQuick
import QtQuick.Controls
import QtQuick.Controls.impl

Button {
    id: control
    property bool iconOnly: false
    property string iconName: ""
    readonly property bool ownedIconOnly: !!iconName && display === AbstractButton.IconOnly
    property bool destructive: false
    property bool busy: false
    property bool available: true
    property bool inputPending: false
    enabled: available && !inputPending
    property bool showActiveFocus: false
    property var editLifecycle: null
    implicitWidth: iconOnly ? 36 : Math.max(84, contentItem.implicitWidth + leftPadding + rightPadding)
    implicitHeight: 36
    padding: 9
    leftPadding: iconOnly ? 0 : 13
    rightPadding: iconOnly ? 0 : 13
    display: iconOnly ? AbstractButton.IconOnly : AbstractButton.TextBesideIcon
    icon.width: 18
    icon.height: 18
    icon.color: !runixControlStyle.inputAvailable(control) ? runixControlStyle.disabled
        : destructive ? runixControlStyle.errorIcon : runixControlStyle.icon
    contentItem: Item {
        implicitWidth: (label.visible ? label.implicitWidth : 0) + (control.busy ? 22 : 0)
            + (ownedIcon.visible ? ownedIcon.width + (label.visible ? 6 : 0) : 0)
        implicitHeight: Math.max(label.implicitHeight, 18)
        Loader {
            anchors.left: parent.left
            anchors.verticalCenter: parent.verticalCenter
            width: control.busy ? 18 : 0
            height: 18
            visible: control.busy
            sourceComponent: runixIconComponent
            onLoaded: { item.name = "loader-circle"; item.size = 18; item.color = Qt.binding(() => runixControlStyle.loader) }
            RotationAnimator on rotation { from: 0; to: 360; duration: 900; loops: Animation.Infinite; running: control.busy && control.visible }
        }
        Loader {
            id: ownedIcon
            x: control.ownedIconOnly ? (parent.width - width) / 2 : 0
            anchors.verticalCenter: parent.verticalCenter
            width: control.icon.width
            height: control.icon.height
            visible: !!control.iconName && control.display !== AbstractButton.TextOnly && !control.busy
            sourceComponent: runixIconComponent
            onLoaded: {
                item.name = Qt.binding(() => control.iconName)
                item.size = Qt.binding(() => control.icon.width)
                item.color = Qt.binding(() => control.icon.color)
            }
        }
        IconLabel {
            id: label
            anchors.fill: parent
            anchors.leftMargin: control.busy ? 22 : ownedIcon.visible && !control.ownedIconOnly ? ownedIcon.width + 6 : 0
            icon: control.icon
            text: control.text
            font: control.font
            spacing: 6
            mirrored: control.mirrored
            visible: !control.ownedIconOnly
            display: control.iconName ? AbstractButton.TextOnly
                : control.iconOnly && !control.icon.name && !control.icon.source.toString()
                    ? AbstractButton.TextOnly : control.display
            color: !runixControlStyle.inputAvailable(control) ? runixControlStyle.disabled
                : control.iconOnly ? control.icon.color
                    : control.destructive ? runixControlStyle.error : runixControlStyle.text
        }
    }
    background: Item {
        Rectangle {
            anchors.fill: parent
            anchors.margins: -2
            radius: runixControlStyle.radius + 2
            color: "transparent"
            border.width: (control.showActiveFocus ? control.activeFocus : runixControlStyle.focusVisible(control)) ? 2 : 0
            border.color: runixControlStyle.focus
        }
        Rectangle {
            anchors.fill: parent
            radius: runixControlStyle.radius
            color: control.iconOnly ? "transparent" : runixControlStyle.button
            border.width: control.iconOnly ? 0 : 1
            border.color: runixControlStyle.separator
        }
        Rectangle {
            anchors.fill: parent
            radius: runixControlStyle.radius
            color: runixControlStyle.wash(control)
        }
    }
}
