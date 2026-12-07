import QtQuick

Item {
    id: root
    property string text: ""
    property string kind: ""
    visible: text.length > 0
    implicitHeight: label.implicitHeight
    Text {
        id: indicator
        visible: root.kind.length > 0
        text: "●"
        color: runixControlStyle.hueIcon(root.kind)
        font: Qt.application.font
        Accessible.ignored: true
    }
    Text {
        id: label
        x: indicator.visible ? indicator.width + runixControlStyle.spacing : 0
        width: Math.max(0, root.width - x)
        text: root.text
        textFormat: Text.PlainText
        wrapMode: Text.Wrap
        color: runixControlStyle.text
        font: Qt.application.font
    }
}
