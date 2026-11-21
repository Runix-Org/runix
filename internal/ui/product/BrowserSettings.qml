import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

ScrollView {
    id: root
    property var browserInfo: ({id: "", choices: [], busy: false, ready: false, error: ""})
    readonly property var editState: runixSettingsEditComponent.createObject(root)
    Repeater {
        id: commands
        model: defaultBrowserState
        delegate: Item {
            readonly property var info: JSON.parse(model.snapshot)
            onInfoChanged: {
                root.browserInfo = info
                root.editState.refresh(info.id)
                if (!info.busy && root.editState.pending)
                    root.editState.complete(root.editState.activeToken, info.id, info.error)
                if (browserBox) browserBox.refresh()
            }
            function save(id) { model.command = id }
        }
    }
    Connections {
        target: root.editState
        function onCommitRequested(value, token) { commands.itemAt(0).save(value) }
    }
    ScrollBar.vertical: runixScrollBarComponent.createObject(null)
    background: Item {}
    clip: true
    contentWidth: availableWidth
    contentHeight: content.implicitHeight + runixControlStyle.spacing
    function reveal(item) {
        const view = contentItem
        const y = item.mapToItem(content, 0, 0).y + content.y
        const inset = runixControlStyle.spacing
        const height = Math.min(item.height, Math.max(0, availableHeight - inset * 2))
        if (y - inset < view.contentY) view.contentY = Math.max(0, y - inset)
        else if (y + height + inset > view.contentY + availableHeight)
            view.contentY = Math.min(Math.max(0, contentHeight - availableHeight),
                                    y + height + inset - availableHeight)
    }
    property var browserBox: null
    readonly property Item actionFocusControl: browserBox ? browserBox.item : null
    ColumnLayout {
        id: content
        x: runixControlStyle.spacing / 2
        y: runixControlStyle.spacing / 2
        width: Math.max(0, root.availableWidth - runixControlStyle.spacing)
        spacing: runixControlStyle.formRowSpacing
        Label {
            text: "Browser"
            font.pixelSize: runixControlStyle.titleSize
            font.bold: true
        }
        Loader {
            Layout.fillWidth: true
            Layout.maximumWidth: runixControlStyle.settingsGroupMaxWidth
            Layout.minimumWidth: 0
            sourceComponent: runixSettingsSectionComponent
            onLoaded: {
                item.description = "Choose the browser for runix. This does not change your system default."
                item.contentComponent = browserRow
            }
        }
    }
    Component {
        id: browserRow
        Loader {
            sourceComponent: runixSettingsRowComponent
            onLoaded: {
                item.label = "Default browser"
                item.anchorId = "default-browser"
                item.pending = Qt.binding(function() { return root.browserInfo.busy })
                item.status = Qt.binding(function() {
                    if (!root.browserInfo.ready) return "The browser setting is not available."
                    if (root.browserInfo.choices.some(function(choice) { return choice.unavailable }))
                        return "The saved browser is not available. Choose another browser or System default."
                    return "Shortcuts with their own browser keep that choice."
                })
                item.errorText = Qt.binding(function() { return root.browserInfo.error })
                item.editorComponent = browserEditor
                item.revealRequested.connect(root.reveal)
            }
        }
    }
    Component {
        id: browserEditor
        Loader {
            id: box
            objectName: "settings-default-browser"
            sourceComponent: runixComboBoxComponent
            onLoaded: {
                root.browserBox = box
                item.Accessible.name = "Default browser"
                item.Accessible.description = Qt.binding(function() { return root.browserInfo.error })
                item.enabled = Qt.binding(function() { return root.browserInfo.ready && !root.browserInfo.busy })
                item.activated.connect(function(index) {
                    const choice = root.browserInfo.choices[index]
                    if (choice && !choice.unavailable && root.browserInfo.ready && !root.browserInfo.busy)
                        root.editState.activate(choice.id)
                    refresh()
                })
                refresh()
            }
            function refresh() {
                if (!item) return
                const labels = root.browserInfo.choices.map(function(choice) { return choice.label })
                if (JSON.stringify(item.model) !== JSON.stringify(labels)) item.model = labels
                item.currentIndex = root.browserInfo.choices.findIndex(function(choice) {
                    return choice.id === root.browserInfo.id
                })
                item.displayText = !root.browserInfo.ready ? "Unavailable"
                    : item.currentIndex < 0 ? "System default" : item.model[item.currentIndex]
            }
        }
    }
}
