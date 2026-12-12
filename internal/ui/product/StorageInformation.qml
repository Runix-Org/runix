import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

Item {
    id: root
    property var info: ({})
    Loader {
        id: progressDelay
        active: !!root.info.busy
        sourceComponent: runixControlStyle.progressDelay
    }
    readonly property bool progressVisible: !!progressDelay.item && progressDelay.item.elapsed
    property string mode: "details"
    signal request(string action)
    readonly property var contextActions: mode === "diagnostics" ? [
        ({id: "copy-diagnostics", label: "Copy Diagnostics", semantic: "copy", enabled: !!info.diagnostics,
            busy: false, destructive: false}),
        ({id: "refresh", label: "Refresh Statistics", semantic: "refresh", enabled: !!info.ready && !info.busy,
            busy: !!info.busy && info.operation === "refresh", destructive: false})
    ] : [
        ({id: "refresh", label: "Refresh Statistics", semantic: "refresh", enabled: !!info.ready && !info.busy,
            busy: !!info.busy && info.operation === "refresh", destructive: false})
    ]
    Repeater {
        id: bridge
        model: storageSettingsState
        delegate: Item {
            readonly property var snapshotInfo: JSON.parse(model.snapshot)
            function send(action) { model.command = JSON.stringify({action: action}) }
            onSnapshotInfoChanged: root.info = snapshotInfo
            Component.onCompleted: root.info = snapshotInfo
        }
    }
    function send(action) { if (bridge.count) bridge.itemAt(0).send(action) }
    readonly property string actionRevision: JSON.stringify([mode, info.ready, info.statsStale,
        info.busy, info.operation, !!info.diagnostics])
    readonly property Item actionFocusControl: detailView.item ? detailView.item.focusControl : null
    readonly property var contentItem: detailView.item ? detailView.item.scrollView : null
    function dispatchAction(id) {
        const action = contextActions.find(value => value.id === id)
        if (!action || !action.enabled || action.busy) return false
        request(id)
        return true
    }
    Loader {
        id: detailView
        anchors.fill: parent
        sourceComponent: runixDetailViewComponent
        onLoaded: pageContent.createObject(item.contentItem)
    }
    Component {
        id: pageContent
        Loader {
            width: parent.width
            sourceComponent: root.mode === "diagnostics" ? diagnosticsDocument : detailsDocument
            onLoaded: detailView.item.initialFocus()
        }
    }
    function bytes(value) {
        let size = Number(value || 0)
        if (size < 1024) return size + " B"
        const units = ["KiB", "MiB", "GiB", "TiB"]
        for (const unit of units) { size /= 1024; if (size < 1024) return size.toFixed(1) + " " + unit }
        return size.toFixed(1) + " PiB"
    }
    function fieldValue(label) {
        switch (label) {
        case "Database path": return info.path || "Not available"
        case "Snapshot": return info.statsReady ? (info.statsStale ? "Last available · " : "")
            + info.snapshotTime : "Not available"
        case "Maintenance": return progressVisible && info.busy ? info.statusText || "Working…" : info.maintenance || "Not available"
        case "Last successful operation": return info.lastSuccess || "Not available"
        case "Last error": return info.status && info.status.Error || info.error || "No error reported"
        }
        if (!info.statsReady) return "Not available"
        const stats = info.stats
        switch (label) {
        case "Database size":
        case "Physical database size": return bytes(stats.MainBytes + stats.WALBytes)
        case "Reusable space": return bytes(stats.FreePages * stats.PageSize)
        case "Images": return bytes(stats.MediaBytes)
        case "Unique images": return String(stats.MediaCount)
        case "Active notes": return String(stats.ActiveNotes)
        case "Recently deleted notes": return String(stats.TrashNotes)
        case "Main file": return bytes(stats.MainBytes)
        case "WAL": return bytes(stats.WALBytes)
        case "SHM": return bytes(stats.SHMBytes)
        case "Auto-vacuum": return ["NONE", "FULL", "INCREMENTAL"][Number(stats.AutoVacuum)] || "Not available"
        }
        return "Not available"
    }
    Component {
        id: detailsDocument
        ColumnLayout {
            spacing: runixControlStyle.formRowSpacing
            Repeater {
                model: ["Database size", "Reusable space", "Images", "Unique images", "Active notes", "Recently deleted notes"]
                delegate: Loader {
                    id: field
                    required property string modelData
                    Layout.fillWidth: true
                    sourceComponent: runixDetailTextComponent
                    onLoaded: {
                        item.label = field.modelData
                        item.compact = true
                        item.text = Qt.binding(() => root.fieldValue(field.modelData))
                    }
                }
            }
            Loader {
                Layout.fillWidth: true
                sourceComponent: runixDetailTextComponent
                onLoaded: {
                    item.text = Qt.binding(() => root.info.statsStale
                        ? "Showing the last available snapshot. Statistics may be out of date."
                        : "Reusable space is space inside the database that can be used again. It is not free disk space or a guaranteed size reduction.")
                }
            }
            Loader {
                Layout.fillWidth: true
                sourceComponent: runixDetailTextComponent
                onLoaded: { item.text = "Database size includes the main database and its write log. Image storage is already included in the database size." }
            }
        }
    }
    Component {
        id: diagnosticsDocument
        ColumnLayout {
            spacing: runixControlStyle.formRowSpacing
            Repeater {
                model: ["Database path", "Main file", "WAL", "SHM", "Physical database size", "Reusable space",
                    "Auto-vacuum", "Snapshot", "Maintenance", "Last successful operation", "Last error"]
                delegate: Loader {
                    id: field
                    required property string modelData
                    Layout.fillWidth: true
                    sourceComponent: runixDetailTextComponent
                    onLoaded: {
                        item.label = field.modelData
                        item.compact = !["Database path", "Last error"].includes(field.modelData)
                        item.technical = ["Database path", "Last error"].includes(field.modelData)
                        item.text = Qt.binding(() => root.fieldValue(field.modelData))
                    }
                }
            }
            Loader {
                Layout.fillWidth: true
                sourceComponent: runixDetailTextComponent
                onLoaded: { item.text = "Physical database size is main + WAL; SHM is separate. Reusable pages are inside the database, not free disk space or a guaranteed saving after compaction." }
            }
            Loader {
                objectName: "settings-storage-diagnostics-refresh"
                sourceComponent: runixButtonComponent
                onLoaded: {
                    item.text = "Refresh"
                    item.available = Qt.binding(() => root.info.ready)
                    item.inputPending = Qt.binding(() => root.info.busy)
                    item.clicked.connect(() => root.request("refresh"))
                }
            }
            Loader {
                objectName: "settings-storage-copy-diagnostics"
                sourceComponent: runixButtonComponent
                onLoaded: {
                    item.text = "Copy diagnostics"
                    item.enabled = Qt.binding(() => !!root.info.diagnostics)
                    item.clicked.connect(() => root.request("copy-diagnostics"))
                }
            }
        }
    }
}
