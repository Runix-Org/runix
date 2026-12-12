import QtQuick
import QtQuick.Controls

Item {
    id: root
    property var browserInfo: ({id: "", choices: [], busy: false, ready: false, error: ""})
    readonly property var editState: runixSettingsEditComponent.createObject(root)
    signal revealRequested(var control)
    implicitHeight: section.implicitHeight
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
    property var browserBox: null
    readonly property Item actionFocusControl: browserBox ? browserBox.item : null
    Loader {
        id: section
        width: parent.width
        sourceComponent: browserRow
    }
    Component {
        id: browserRow
        Loader {
            sourceComponent: runixSettingsRowComponent
            onLoaded: {
                item.separator = true
                item.label = "Default browser"
                item.anchorId = "default-browser"
                item.pending = Qt.binding(function() { return root.browserInfo.busy })
                item.status = Qt.binding(function() {
                    if (!root.browserInfo.ready) return "The browser setting is not available."
                    if (root.browserInfo.choices.some(function(choice) { return choice.unavailable }))
                        return "The saved browser is not available. Choose another browser or System default."
                    return "Choose the default browser for runix. This does not change your system default."
                })
                item.errorText = Qt.binding(function() { return root.browserInfo.error })
                item.editorComponent = browserEditor
                item.revealRequested.connect(root.revealRequested)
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
                item.available = Qt.binding(() => root.browserInfo.ready)
                item.inputPending = Qt.binding(() => root.browserInfo.busy)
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
