import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

Control {
    id: section
    property string title: ""
    property string description: ""
    property Component contentComponent: null
    default property alias contentData: rows.data
    padding: 0
    implicitWidth: runixControlStyle.settingsGroupMaxWidth
    implicitHeight: contentItem.implicitHeight
    contentItem: ColumnLayout {
        spacing: runixControlStyle.spacing
        Label {
            Layout.fillWidth: true
            visible: section.title.length > 0
            text: section.title
            textFormat: Text.PlainText
            font.pixelSize: runixControlStyle.settingsSectionSize
            font.bold: true
            color: runixControlStyle.secondary
            wrapMode: Text.Wrap
        }
        Label {
            Layout.fillWidth: true
            visible: section.description.length > 0
            text: section.description
            textFormat: Text.PlainText
            color: runixControlStyle.secondary
            wrapMode: Text.Wrap
        }
        Rectangle {
            Layout.fillWidth: true
            implicitHeight: rows.implicitHeight
            radius: runixControlStyle.settingsGroupRadius
            color: runixControlStyle.surface
            ColumnLayout {
                Loader {
                    Layout.fillWidth: true
                    Layout.minimumWidth: 0
                    active: section.contentComponent !== null
                    visible: active
                    sourceComponent: section.contentComponent
                }
                id: rows
                width: parent.width
                spacing: 0
            }
        }
    }
}
