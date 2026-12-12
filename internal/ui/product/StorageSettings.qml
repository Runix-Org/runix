import QtQuick.Window
import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

ScrollView {
    id: root
    property var info: ({})
    signal navigate(string object)
    readonly property bool dataEditorsBusy: !!Window.window && !!Window.window.dataEditorsBusy
    Loader {
        id: progressDelay
        visible: false
        active: !!root.info.busy || !!root.info.status?.Pending
        sourceComponent: runixControlStyle.progressDelay
        onLoaded: item.operationKey = Qt.binding(() => root.info.operation || "")
    }
    readonly property bool progressVisible: !!progressDelay.item && progressDelay.item.elapsed
    readonly property Item actionFocusControl: root
    readonly property var contextActions: [
        ({id: "optimize", label: "Optimize Storage…", semantic: "suggest", group: "Maintenance", enabled: !!info.ready && !info.busy && !(info.status && info.status.Pending) && !dataEditorsBusy, busy: !!info.busy && info.operation === "optimize", destructive: false}),
        ({id: "details", label: "View Storage Details", semantic: "details", enabled: true, busy: false, destructive: false}),
        ({id: "refresh", label: "Refresh Statistics", semantic: "refresh", enabled: !!info.ready && !info.busy, busy: !!info.busy && info.operation === "refresh", destructive: false}),
        ({id: "collect", label: "Clean Unused Images", semantic: "suggest", group: "Maintenance", enabled: !!info.ready && !info.busy && !(info.status && info.status.Pending), busy: !!info.busy && info.operation === "collect", destructive: false}),
        ({id: "compact", label: "Compact Database…", semantic: "suggest", group: "Maintenance", enabled: !!info.ready && !info.busy && !(info.status && info.status.Pending) && !dataEditorsBusy, busy: !!info.busy && info.operation === "compact", destructive: false}),
        ({id: "diagnostics", label: "Show Storage Diagnostics", semantic: "details", enabled: true, busy: false, destructive: false})
    ]
	readonly property string actionRevision: JSON.stringify([info.busy, info.operation, info.ready,
	    !!(info.status && info.status.Pending), dataEditorsBusy])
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
	function send(action, enabled) { if (bridge.count) bridge.itemAt(0).send(action, enabled) }
	Component.onCompleted: Qt.callLater(() => send("refresh"))
	function dispatchAction(id) {
		const action = contextActions.find(value => value.id === id)
		if (!action || !action.enabled || action.busy) return false
		if (id === "details") navigate("details")
		else if (id === "diagnostics") navigate("diagnostics")
		else runOperation(id)
		return true
	}
	function runOperation(action) {
		if (action === "compact" || action === "optimize") {
			const host = root.Window.window
			if (host && host.owner) host.owner.prepareConfirmation(host)
		}
		send(action)
	}
    function reveal(control) {
        const view = root.contentItem
        const inset = runixControlStyle.spacing
        const y = control.mapToItem(section, 0, 0).y + section.y
        const height = Math.min(control.height, Math.max(0, availableHeight - inset * 2))
        if (y - inset < view.contentY) view.contentY = Math.max(0, y - inset)
        else if (y + height + inset > view.contentY + availableHeight)
            view.contentY = Math.min(Math.max(0, contentHeight - availableHeight), y + height + inset - availableHeight)
    }
    ScrollBar.vertical: runixScrollBarComponent.createObject(null)
    background: Item {}
    clip: true
    contentWidth: availableWidth
    contentHeight: section.implicitHeight + runixControlStyle.spacing
    Loader {
        id: section
        x: runixControlStyle.spacing / 2
        y: runixControlStyle.spacing / 2
        width: Math.max(0, root.availableWidth - runixControlStyle.spacing)
        sourceComponent: runixSettingsSectionComponent
        onLoaded: {
            item.title = ""
            item.description = ""
            item.contentComponent = storageRows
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
                    item.label = "User data"
                    item.anchorId = "storage-information"
                    item.objectName = "settings-storage-details"
                    item.editorComponent = userDataEditor
                }
            }
            Loader {
                Layout.fillWidth: true
                sourceComponent: runixSettingsRowComponent
                onLoaded: {
                    item.separator = true
                    item.label = "Maintenance"
                    item.anchorId = "storage-automatic"
                    item.objectName = "settings-storage-maintenance"
                    item.editorComponent = maintenanceEditor
                    item.errorText = Qt.binding(() => root.info.errorOperation === "automatic" ? root.info.error || "" : "")
                    item.status = Qt.binding(() => root.progressVisible && root.info.operation === "automatic" ? root.info.statusText : "")
                }
            }
            Loader {
                Layout.fillWidth: true
                sourceComponent: runixSettingsRowComponent
                onLoaded: {
                    item.separator = true
                    item.label = "Optimize storage"
                    item.anchorId = "storage-optimize"
                    item.editorComponent = optimizeEditor
                    item.status = Qt.binding(() => !root.progressVisible ? ""
                        : root.info.busy && !["refresh", "automatic"].includes(root.info.operation)
                            ? root.info.statusText || "Working…"
                            : root.info.status?.Pending ? "Automatic cleanup is running…" : "")
                    item.errorText = Qt.binding(() => ["optimize", "collect", "compact"].includes(root.info.errorOperation)
                        ? root.info.error || "" : "")
                }
            }
        }
    }
    Component {
        id: userDataEditor
        ColumnLayout {
            Label {
                Layout.fillWidth: true
                text: root.info.statsReady
                    ? (root.info.statsStale ? "Last available · " : "")
                        + root.bytes(root.info.stats.MainBytes + root.info.stats.WALBytes)
                    : "Not available"
                color: runixControlStyle.text
                wrapMode: Text.Wrap
            }
            Label {
                Layout.fillWidth: true
                text: "Space used by your notes, images, shortcuts and other saved data."
                color: runixControlStyle.secondary
                wrapMode: Text.Wrap
            }
        }
    }
    Component {
        id: maintenanceEditor
        ColumnLayout {
            Loader {
                sourceComponent: runixSwitchComponent
                onLoaded: {
                    item.objectName = "settings-storage-automatic"
                    item.Accessible.name = "Clean up automatically"
                    item.text = "Clean up automatically"
                    item.checked = Qt.binding(() => !!root.info.automatic)
                    item.available = Qt.binding(() => root.info.ready)
                    item.inputPending = Qt.binding(() => root.info.busy)
                    item.toggled.connect(() => root.send("automatic", item.checked))
                }
            }
            Label {
                Layout.fillWidth: true
                text: "Remove unused images and free up space when runix is idle."
                color: runixControlStyle.secondary
                wrapMode: Text.Wrap
            }
        }
    }
    Component {
        id: optimizeEditor
        ColumnLayout {
            Loader {
                sourceComponent: runixButtonComponent
                onLoaded: {
                    item.objectName = "settings-storage-optimize"
                    item.text = "Optimize now…"
                    item.available = Qt.binding(() => !!root.info.ready)
                    item.inputPending = Qt.binding(() => !!root.info.busy || !!root.info.status?.Pending || root.dataEditorsBusy)
                    item.busy = Qt.binding(() => root.info.busy && ["optimize", "collect", "compact"].includes(root.info.operation))
                    item.clicked.connect(() => root.runOperation("optimize"))
                }
            }
            Label {
                Layout.fillWidth: true
                visible: !root.progressVisible || (["refresh", "automatic"].includes(root.info.operation) && !root.info.status?.Pending)
                text: "Free up unused space without removing your saved data."
                color: runixControlStyle.secondary
                wrapMode: Text.Wrap
            }
        }
    }
    function bytes(value) {
        let size = Number(value || 0)
        if (size < 1024) return size + " B"
        const units = ["KiB", "MiB", "GiB", "TiB"]
        for (const unit of units) { size /= 1024; if (size < 1024) return size.toFixed(1) + " " + unit }
        return size.toFixed(1) + " PiB"
    }
}
