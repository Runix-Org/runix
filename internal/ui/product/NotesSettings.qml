import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

ScrollView {
    id: root
    property var info: ({retentionDays: 30, retentionReady: false, retentionBusy: false, retentionError: ""})
    property Item retentionControl: null
    readonly property Item actionFocusControl: retentionControl
    readonly property var policies: [7, 30, 90, 0]
    readonly property var policyLabels: ["7 days", "30 days", "90 days", "Never"]
    Repeater {
        id: bridge
        model: notesState
        delegate: Item {
            readonly property var snapshotInfo: JSON.parse(model.snapshot)
            onSnapshotInfoChanged: root.info = snapshotInfo
            Component.onCompleted: root.info = snapshotInfo
            function send(days) { model.command = JSON.stringify({action: "retention-set", text: String(days)}) }
        }
    }
    function reveal(control) {
        const view = contentItem
        const y = control.mapToItem(content, 0, 0).y + content.y
        const inset = runixControlStyle.spacing
        const height = Math.min(control.height, Math.max(0, availableHeight - inset * 2))
        if (y - inset < view.contentY) view.contentY = Math.max(0, y - inset)
        else if (y + height + inset > view.contentY + availableHeight)
            view.contentY = Math.min(Math.max(0, contentHeight - availableHeight),
                                    y + height + inset - availableHeight)
    }
    ScrollBar.vertical: runixScrollBarComponent.createObject(null)
    background: Item {}
    clip: true
    contentWidth: availableWidth
    contentHeight: content.implicitHeight + runixControlStyle.spacing
    ColumnLayout {
        id: content
        x: runixControlStyle.spacing / 2
        y: runixControlStyle.spacing / 2
        width: Math.max(0, root.availableWidth - runixControlStyle.spacing)
        spacing: runixControlStyle.sectionSpacing
        Loader {
            Layout.fillWidth: true
            Layout.maximumWidth: runixControlStyle.settingsGroupMaxWidth
            Layout.minimumWidth: 0
            sourceComponent: runixSettingsSectionComponent
            onLoaded: {
                item.title = "Recently Deleted"
                item.description = "Deleted notes keep their images until permanent deletion. "
                    + "Automatic deletion runs only while runix is running."
                item.contentComponent = retentionRow
            }
        }
    }
    Component {
        id: retentionRow
        Loader {
            sourceComponent: runixSettingsRowComponent
            onLoaded: {
                item.label = "Keep deleted notes"
                item.anchorId = "notes-retention"
                item.description = "A shorter period may permanently delete existing notes. "
                    + "runix asks before saving a period that makes notes ready for deletion."
                item.pending = Qt.binding(() => !!root.info.retentionBusy)
                item.errorText = Qt.binding(() => root.info.retentionError || "")
                item.editorComponent = retentionEditor
                item.revealRequested.connect(root.reveal)
            }
        }
    }
    Component {
        id: retentionEditor
        Loader {
            objectName: "settings-notes-retention"
            sourceComponent: runixComboBoxComponent
            onLoaded: {
                root.retentionControl = item
                item.Accessible.name = "Keep deleted notes"
                item.Accessible.description = Qt.binding(() => root.info.retentionError || "")
                item.model = root.policyLabels
                item.currentIndex = Qt.binding(() => root.policies.indexOf(root.info.retentionDays))
                item.displayText = Qt.binding(function() {
                    const index = root.policies.indexOf(root.info.retentionDays)
                    return root.info.retentionReady && index >= 0 ? root.policyLabels[index] : "Unavailable"
                })
                item.available = Qt.binding(() => root.info.retentionReady)
                item.inputPending = Qt.binding(() => root.info.retentionBusy)
                item.activated.connect(function(index) {
                    if (index >= 0 && index < root.policies.length && root.info.retentionReady && !root.info.retentionBusy)
                        bridge.itemAt(0).send(root.policies[index])
                    item.currentIndex = Qt.binding(() => root.policies.indexOf(root.info.retentionDays))
                })
            }
        }
    }
}
