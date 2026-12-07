import QtQuick
import QtQuick.Controls

Rectangle {
    id: root
    property string text: ""
    property var controlStyle: runixControlStyle
    property string styledText: ""
    property bool wrapText: false
    implicitWidth: label.implicitWidth + 2 * controlStyle.textBadgePadding
    implicitHeight: label.implicitHeight + 2 * controlStyle.textBadgePadding
    radius: controlStyle.textBadgeRadius
    color: "transparent"
    border.width: 1
    border.color: controlStyle.separator
    Accessible.ignored: true
    Label {
        id: label
        anchors.fill: parent
        anchors.margins: root.controlStyle.textBadgePadding
        text: root.styledText || root.text
        textFormat: root.styledText ? Text.StyledText : Text.PlainText
        font.pixelSize: root.controlStyle.textBadgeSize
        color: root.enabled ? root.controlStyle.secondary : root.controlStyle.disabled
        elide: root.wrapText ? Text.ElideNone : Text.ElideRight
        wrapMode: root.wrapText ? Text.Wrap : Text.NoWrap
        maximumLineCount: root.wrapText ? Number.MAX_VALUE : 1
    }
}
