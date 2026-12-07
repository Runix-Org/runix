import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

ScrollView {
    id: root
    property var info: ({})
    property Item automaticControl: null
	readonly property bool dataEditorsBusy: !!Window.window && !!Window.window.dataEditorsBusy
    readonly property Item actionFocusControl: automaticControl
    Repeater {
        id: bridge
        model: storageSettingsState
        delegate: Item {
            readonly property var snapshotInfo: JSON.parse(model.snapshot)
            onSnapshotInfoChanged: root.info = snapshotInfo
            Component.onCompleted: root.info = snapshotInfo
            function send(action, enabled) { model.command = JSON.stringify({action: action, enabled: !!enabled}) }
        }
    }
    function bytes(value) {
        let size = Number(value || 0)
        if (size < 1024) return size + " B"
        const units = ["KiB", "MiB", "GiB", "TiB"]
        for (const unit of units) { size /= 1024; if (size < 1024) return size.toFixed(1) + " " + unit }
        return size.toFixed(1) + " PiB"
    }
    function refresh() { if (bridge.count) bridge.itemAt(0).send("refresh") }
    function reveal(control) {
        const view = contentItem
        const inset = runixControlStyle.spacing
        for (let item = control; item && item !== content; item = item.parent) {
            if (item.anchorId !== undefined && item.height <= availableHeight - inset * 2) {
                control = item
                break
            }
        }
        const y = control.mapToItem(content, 0, 0).y + content.y
        const height = Math.min(control.height, Math.max(0, availableHeight - inset * 2))
        if (y - inset < view.contentY) view.contentY = Math.max(0, y - inset)
        else if (y + height + inset > view.contentY + availableHeight)
            view.contentY = Math.min(Math.max(0, contentHeight - availableHeight),
                y + height + inset - availableHeight)
    }
    Component.onCompleted: Qt.callLater(refresh)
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
            onLoaded: { item.title = "DATA storage"; item.description = "Approximate metadata and file measurements. Physical DATA size is main database plus WAL. Logical media is already included in DATA."; item.contentComponent = storageRows }
        }
        Loader {
            Layout.fillWidth: true
            Layout.maximumWidth: runixControlStyle.settingsGroupMaxWidth
            Layout.minimumWidth: 0
            sourceComponent: runixSettingsSectionComponent
            onLoaded: { item.title = "Maintenance"; item.description = "Automatic maintenance does not change Notes retention. Manual cleanup keeps deleted notes and Undo-held images."; item.contentComponent = maintenanceRows }
        }
    }
    Component {
        id: storageRows
        ColumnLayout {
            spacing: 0
            Loader {
                Layout.fillWidth: true
                sourceComponent: runixSettingsRowComponent
                onLoaded: {
                    item.label = "DATA database"
                    item.anchorId = "storage-maintenance"
                    item.objectName = "storage-maintenance"
                    item.description = Qt.binding(() => root.info.statsReady
                        ? "Main file " + root.bytes(root.info.stats.MainBytes)
                            + " · WAL " + root.bytes(root.info.stats.WALBytes)
                            + " · SHM " + root.bytes(root.info.stats.SHMBytes)
                        : "Metadata unavailable")
                    item.status = Qt.binding(() => root.info.statsReady ? "Physical DATA (main + WAL): "
                        + root.bytes(root.info.stats.MainBytes + root.info.stats.WALBytes)
                        + ". Approximate reusable pages: " + root.bytes(root.info.stats.FreePages * root.info.stats.PageSize)
                        + ". Snapshot: " + new Date(root.info.stats.At).toLocaleString() : "Statistics are not available.")
	                    item.errorText = Qt.binding(() => root.info.errorOperation === "storage"
	                        || root.info.errorOperation === "refresh" ? root.info.error || "" : "")
                    item.revealRequested.connect(root.reveal)
                }
            }
            Loader {
                Layout.fillWidth: true
                sourceComponent: runixSettingsRowComponent
                onLoaded: {
                    item.label = "Original media (logical)"
                    item.description = Qt.binding(() => root.info.statsReady
                        ? root.bytes(root.info.stats.MediaBytes) + " in " + root.info.stats.MediaCount + " unique images" : "Metadata unavailable")
                    item.revealRequested.connect(root.reveal)
                }
            }
            Loader {
                Layout.fillWidth: true
                sourceComponent: runixSettingsRowComponent
                onLoaded: {
                    item.label = "Notes"
                    item.description = Qt.binding(() => root.info.statsReady
                        ? root.info.stats.ActiveNotes + " active · " + root.info.stats.TrashNotes + " deleted" : "Metadata unavailable")
                    item.revealRequested.connect(root.reveal)
                }
            }
            Loader {
                Layout.fillWidth: true
                sourceComponent: runixSettingsRowComponent
                onLoaded: {
                    item.label = "Last maintenance"
	                    item.status = Qt.binding(() => {
	                        if (root.info.busy) {
	                            if (root.info.operation === "compact" || root.info.operation === "Compacting database")
	                                return "Compaction is running…"
	                            if (root.info.operation === "collect") return "Cleaning unused media…"
	                            if (root.info.operation === "refresh") return "Refreshing statistics…"
	                            if (root.info.operation === "Checking free space") return "Checking available space…"
	                        }
	                        const status = root.info.status || ({})
	                        if (status.Pending) return "Automatic maintenance is running…"
	                        if (status.Error) return "Last maintenance failed: " + status.Error
	                        if (status.LastSuccess && status.LastSuccess !== "0001-01-01T00:00:00Z")
	                            return "Completed " + new Date(status.LastSuccess).toLocaleString()
	                        return "No successful maintenance recorded this session"
	                    })
                    item.revealRequested.connect(root.reveal)
                }
            }
            Loader {
                Layout.fillWidth: true
                sourceComponent: runixSettingsRowComponent
                onLoaded: {
                    item.label = "Refresh statistics"
                    item.editorComponent = refreshEditor
	                    item.status = Qt.binding(() => root.info.busy && root.info.operation === "refresh"
	                        ? "Refreshing statistics…" : "")
                    item.revealRequested.connect(root.reveal)
                }
            }
        }
    }
    Component {
        id: maintenanceRows
        ColumnLayout {
            spacing: 0
            Loader {
                Layout.fillWidth: true
                sourceComponent: runixSettingsRowComponent
                onLoaded: {
                    item.label = "Automatic maintenance"
                    item.anchorId = "storage-automatic"
                    item.description = "Run safe unused-media cleanup and incremental work while the app is idle. Notes retention remains active when this is off."
                    item.editorComponent = automaticEditor
                    item.pending = Qt.binding(() => !!root.info.busy && root.info.operation === "automatic")
	                    item.errorText = Qt.binding(() => root.info.errorOperation === "automatic" ? root.info.error || "" : "")
                    item.revealRequested.connect(root.reveal)
                }
            }
            Loader {
                Layout.fillWidth: true
                sourceComponent: runixSettingsRowComponent
                onLoaded: {
                    item.label = "Clean unused media"
                    item.description = "Deletes only media not used by active notes or held for Undo. Deleted notes are kept."
                    item.editorComponent = collectEditor
	                    item.status = Qt.binding(() => root.info.busy && root.info.operation === "collect"
	                        ? "Cleaning unused media…" : root.info.feedbackOperation === "collect" ? root.info.feedback || "" : "")
	                    item.errorText = Qt.binding(() => root.info.errorOperation === "collect" ? root.info.error || "" : "")
                    item.revealRequested.connect(root.reveal)
                }
            }
            Loader {
                Layout.fillWidth: true
                sourceComponent: runixSettingsRowComponent
                onLoaded: {
                    item.label = "Compact database"
                    item.description = "Rebuilds DATA to reduce its physical size when possible."
                    item.editorComponent = compactEditor
	                    item.status = Qt.binding(() => root.info.busy
	                        && (root.info.operation === "compact" || root.info.operation === "Compacting database")
	                        ? "Compaction is running…" : root.info.feedbackOperation === "compact" ? root.info.feedback || "" : "")
	                    item.errorText = Qt.binding(() => root.info.errorOperation === "compact" ? root.info.error || "" : "")
                    item.implicitHeightChanged.connect(function() {
                        if (item.errorText || item.status) Qt.callLater(function() { root.reveal(item) })
                    })
                    item.revealRequested.connect(root.reveal)
                }
            }
        }
    }
    Component {
        id: automaticEditor
        Loader {
            sourceComponent: runixSwitchComponent
            onLoaded: {
                root.automaticControl = item
                item.objectName = "settings-storage-automatic"
                item.Accessible.name = "Automatic maintenance"
                item.checked = Qt.binding(() => !!root.info.automatic)
                item.enabled = Qt.binding(() => !!root.info.ready && !root.info.busy)
	                item.toggled.connect(() => bridge.itemAt(0).send("automatic", item.checked))
            }
        }
    }
    Component {
        id: refreshEditor
        Loader {
            sourceComponent: runixButtonComponent
            onLoaded: {
                item.objectName = "settings-storage-refresh"
                item.text = "Refresh statistics"
                item.enabled = Qt.binding(() => !!root.info.ready && !root.info.busy)
	                item.busy = Qt.binding(() => !!root.info.busy && root.info.operation === "refresh")
                item.clicked.connect(() => bridge.itemAt(0).send("refresh"))
            }
        }
    }
    Component {
        id: collectEditor
        Loader {
            sourceComponent: runixButtonComponent
            onLoaded: {
                item.objectName = "settings-storage-collect"
                item.text = "Clean unused media"
                item.enabled = Qt.binding(() => !!root.info.ready && !root.info.busy)
	                item.busy = Qt.binding(() => !!root.info.busy && root.info.operation === "collect")
                item.clicked.connect(() => bridge.itemAt(0).send("collect"))
            }
        }
    }
    Component {
        id: compactEditor
        ColumnLayout {
            Label {
                Layout.fillWidth: true
                text: "Compaction needs temporary free space and DATA editors cannot save while it runs. It is not a secure erase; interruption may leave the operation unfinished. Existing NONE or FULL auto-vacuum changes to INCREMENTAL during this same compaction."
                wrapMode: Text.Wrap
                color: runixControlStyle.secondary
            }
            Loader {
                Layout.fillWidth: true
                sourceComponent: runixButtonComponent
                onLoaded: {
                    item.objectName = "settings-storage-compact"
                    item.text = "Compact database…"
                    item.enabled = Qt.binding(() => !!root.info.ready && !root.info.busy && !root.dataEditorsBusy)
	                item.busy = Qt.binding(() => !!root.info.busy)
                    item.clicked.connect(function() {
                        const host = root.Window.window
                        if (host && host.owner) host.owner.prepareConfirmation(host)
                        bridge.itemAt(0).send("compact")
                    })
                }
            }
            Label {
                Layout.fillWidth: true
                visible: root.info.planReady
                text: root.info.planReady ? "Estimated required free space: " + root.bytes(root.info.plan.RequiredBytes)
                    + " · DATA filesystem free: " + root.bytes(root.info.plan.DBFreeBytes)
                    + " · temporary filesystem free: " + root.bytes(root.info.plan.TempFreeBytes) : ""
                wrapMode: Text.Wrap
                color: runixControlStyle.secondary
            }
        }
    }
}
