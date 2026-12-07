import QtQuick

Column {
    id: root
    property string heading: ""
    default property alias content: body.data
    readonly property alias contentItem: body
    readonly property bool hasContent: body.implicitHeight > 0
    visible: hasContent
    spacing: runixControlStyle.spacing
    topPadding: hasContent ? runixControlStyle.formRowSpacing : 0
    Text {
        visible: root.hasContent && text.length > 0
        width: parent.width
        text: root.heading
        textFormat: Text.PlainText
        wrapMode: Text.Wrap
        color: runixControlStyle.secondary
        font.family: Qt.application.font.family
        font.pointSize: Qt.application.font.pointSize
        font.weight: Font.Medium
    }
    Column { id: body; width: parent.width; spacing: runixControlStyle.formRowSpacing }
}
