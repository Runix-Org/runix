import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

ScrollView {
    id: root
    property var browserInfo: ({id: "", choices: [], busy: false, ready: false, error: ""})
    Repeater {
        id: commands
        model: defaultBrowserState
        delegate: Item {
            readonly property var info: JSON.parse(model.snapshot)
            onInfoChanged: { root.browserInfo = info; browserBox.refresh() }
            function save(id) { model.command = id }
        }
    }
    ScrollBar.vertical: runixScrollBarComponent.createObject(null)
    background: Item {}
    clip: true
    contentWidth: availableWidth
    contentHeight: content.implicitHeight + 8

    ColumnLayout {
        id: content
        x: 4; y: 4
        width: Math.max(0, root.availableWidth - 8)
        spacing: runixControlStyle.formRowSpacing
        Label { text: "Browser"; font.pixelSize: runixControlStyle.headingSize; font.bold: true }
        Label {
            Layout.fillWidth: true
            text: "Choose the browser for runix. This does not change your system default."
            color: runixControlStyle.secondary
            wrapMode: Text.Wrap
        }
        GridLayout {
            Layout.fillWidth: true
            Layout.minimumWidth: 0
            columns: width >= runixControlStyle.formLabelWidth + runixControlStyle.formColumnGap
                + runixControlStyle.formControlMinWidth ? 2 : 1
            columnSpacing: runixControlStyle.formColumnGap
            rowSpacing: runixControlStyle.spacing
            Label {
                text: "Default browser"
                color: runixControlStyle.secondary
                wrapMode: Text.Wrap
                Layout.preferredWidth: parent.columns === 2 ? runixControlStyle.formLabelWidth : -1
                Layout.fillWidth: parent.columns === 1
                Layout.alignment: Qt.AlignTop
                Layout.topMargin: parent.columns === 2 ? runixControlStyle.spacing : 0
            }
            ColumnLayout {
                Layout.fillWidth: true
                Layout.minimumWidth: 0
                spacing: runixControlStyle.spacing
                Loader {
                    id: browserBox
                    objectName: "settings-default-browser"
                    Layout.fillWidth: true
                    Layout.minimumWidth: 0
                    sourceComponent: runixComboBoxComponent
                    onLoaded: {
                        item.Accessible.name = "Default browser"
                        item.enabled = Qt.binding(function() { return root.browserInfo.ready && !root.browserInfo.busy })
                        item.activated.connect(function(index) {
                            const choice = root.browserInfo.choices[index]
                            if (choice && !choice.unavailable) commands.itemAt(0).save(choice.id)
                            refresh()
                        })
                        refresh()
                    }
                    function refresh() {
                        if (!item) return
                        item.model = root.browserInfo.choices.map(function(choice) { return choice.label })
                        item.currentIndex = root.browserInfo.choices.findIndex(function(choice) {
                            return choice.id === root.browserInfo.id
                        })
                        item.displayText = !root.browserInfo.ready ? "Unavailable"
                            : item.currentIndex < 0 ? "System default" : item.model[item.currentIndex]
                    }
                }
                Label {
                    Layout.fillWidth: true
                    text: root.browserInfo.busy ? "Saving…"
                        : "Changes are saved now. Shortcuts with their own browser keep that choice."
                    color: runixControlStyle.secondary
                    wrapMode: Text.Wrap
                }
                Label {
                    Layout.fillWidth: true
                    visible: root.browserInfo.choices.some(function(choice) { return choice.unavailable })
                    text: "The saved browser is not available. Choose another browser or System default."
                    color: runixControlStyle.secondary
                    wrapMode: Text.Wrap
                }
                Label {
                    Layout.fillWidth: true
                    visible: root.browserInfo.error.length > 0
                    text: root.browserInfo.error
                    textFormat: Text.PlainText
                    color: runixControlStyle.text
                    wrapMode: Text.Wrap
                }
            }
        }
    }
}
