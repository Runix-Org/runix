import QtQuick
import QtQuick.Controls

Rectangle {
    id: root
    property alias text: label.text
    implicitWidth: label.implicitWidth + 2 * runixControlStyle.textBadgePadding
    implicitHeight: label.implicitHeight + 2 * runixControlStyle.textBadgePadding
    radius: runixControlStyle.textBadgeRadius
    color: "transparent"
    border.width: 1
    border.color: runixControlStyle.separator
    Accessible.ignored: true
    Label {
        id: label
        anchors.fill: parent
        anchors.margins: runixControlStyle.textBadgePadding
        textFormat: Text.PlainText
        font.pixelSize: runixControlStyle.textBadgeSize
        color: root.enabled ? runixControlStyle.secondary : runixControlStyle.disabled
        elide: Text.ElideRight
        maximumLineCount: 1
    }
}
