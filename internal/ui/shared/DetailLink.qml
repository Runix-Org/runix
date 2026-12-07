import QtQuick
import QtQuick.Controls

AbstractButton {
    id: root
    property string url: ""
    signal activationRequested(string url)
    implicitWidth: label.implicitWidth
    implicitHeight: Math.max(runixControlStyle.fieldHeight, label.implicitHeight)
    visible: text.length > 0
    focusPolicy: Qt.StrongFocus
    Accessible.name: text
    Accessible.role: Accessible.Link
    onClicked: activationRequested(url)
    Keys.onPressed: function(event) {
        if ((event.key === Qt.Key_Return || event.key === Qt.Key_Enter)
                && event.modifiers === Qt.NoModifier) {
            event.accepted = true
            if (!event.isAutoRepeat) root.clicked()
        }
    }
    contentItem: Text {
        id: label
        text: root.text
        textFormat: Text.PlainText
        wrapMode: Text.Wrap
        verticalAlignment: Text.AlignVCenter
        font.family: root.font.family
        font.pointSize: root.font.pointSize
        font.underline: true
        color: runixControlStyle.hueText("blue")
    }
    background: Rectangle {
        color: "transparent"
        radius: runixControlStyle.radius
        border.width: root.visualFocus ? 2 : 0
        border.color: runixControlStyle.focus
    }
}
