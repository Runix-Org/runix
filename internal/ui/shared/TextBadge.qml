import QtQuick
import QtQuick.Controls

Rectangle {
    id: root
    property string text: ""
    property var controlStyle: runixControlStyle
    property string styledText: ""
    property bool wrapText: false
    property int verticalPadding: controlStyle.textBadgePadding
    implicitWidth: label.implicitWidth + 2 * controlStyle.textBadgePadding
    implicitHeight: label.implicitHeight + 2 * verticalPadding
    radius: controlStyle.textBadgeRadius
    color: "transparent"
    border.width: 1
    border.color: controlStyle.separator
    Accessible.ignored: true
    Label {
        id: label
        anchors.fill: parent
        anchors.margins: root.controlStyle.textBadgePadding
        anchors.topMargin: root.verticalPadding
        anchors.bottomMargin: root.verticalPadding
        text: root.styledText || root.text
        textFormat: root.styledText ? Text.StyledText : Text.PlainText
        font.pixelSize: root.controlStyle.textBadgeSize
        color: root.enabled ? root.controlStyle.secondary : root.controlStyle.disabled
        elide: root.wrapText ? Text.ElideNone : Text.ElideRight
        wrapMode: root.wrapText ? Text.Wrap : Text.NoWrap
        maximumLineCount: root.wrapText ? Number.MAX_VALUE : 1
    }
}
