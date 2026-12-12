import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

Control {
    id: table
    property var headers: []
    property int rowCount: 0
    property Component cell: null
    property string helpText: ""
    padding: runixControlStyle.settingsRowInset
    verticalPadding: runixControlStyle.settingsRowPadding
    implicitHeight: contentItem.implicitHeight + topPadding + bottomPadding
    contentItem: ColumnLayout {
        spacing: runixControlStyle.spacing
        GridLayout {
            Layout.fillWidth: true
            columns: Math.max(1, table.headers.length)
            columnSpacing: runixControlStyle.formColumnGap
            rowSpacing: runixControlStyle.settingsDescriptionGap
            Repeater {
                model: table.headers
                Label {
                    required property int index
                    required property string modelData
                    Layout.fillWidth: index === 0
                    Layout.minimumWidth: 0
                    text: modelData
                    textFormat: Text.PlainText
                    font.bold: true
                    color: runixControlStyle.secondary
                    wrapMode: Text.Wrap
                }
            }
            Rectangle {
                Layout.columnSpan: parent.columns
                Layout.fillWidth: true
                implicitHeight: 1
                color: runixControlStyle.separator
            }
            Repeater {
                model: table.rowCount * table.headers.length
                Loader {
                    required property int index
                    readonly property int rowIndex: Math.floor(index / table.headers.length)
                    readonly property int columnIndex: index % table.headers.length
                    Layout.fillWidth: columnIndex === 0
                    Layout.minimumWidth: 0
                    Layout.alignment: (columnIndex === 0 ? Qt.AlignLeft : Qt.AlignHCenter) | Qt.AlignVCenter
                    sourceComponent: table.cell
                }
            }
        }
        Label {
            Layout.fillWidth: true
            visible: text.length > 0
            text: table.helpText
            textFormat: Text.PlainText
            color: runixControlStyle.secondary
            wrapMode: Text.Wrap
        }
    }
}
