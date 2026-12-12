import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

ScrollView {
    id: root
    property var info: ({})
    property bool onboarding: false
    property bool embedded: false
    readonly property Component settingsComponent: shortcutRow
    property bool interactionActive: true
    onInteractionActiveChanged: if (interactionActive) Qt.callLater(root.syncTarget)
    signal revealRequested(var control)
    implicitHeight: contentHeight
    readonly property var target: ({action: "toggle"})
    readonly property bool selecting: !!info.selected_target && info.selected_target.action !== "toggle"
    readonly property var capabilities: info.capabilities || ({})
    readonly property bool systemManaged: capabilities.Ownership === 2
    readonly property bool ready: !info.busy && !info.pending && !info.recording && !selecting
    readonly property bool registerAvailable: !!info.available && !info.repair_required && !selecting && !info.recording
    readonly property bool registerPending: !!info.busy || !!info.pending
    readonly property bool canRegister: registerAvailable && !registerPending
    readonly property var saved: (info.assignments || []).find(value => value.action === "toggle")
        || (!selecting ? info.saved : null)
    readonly property var selectedStatus: (info.targets || []).find(value => value.target.action === "toggle") || null
    readonly property string registrationState: selectedStatus ? selectedStatus.state
        : !selecting ? info.state || "unassigned" : "unassigned"
    readonly property string chosenLabel: !selecting ? info.saved_label || "" : ""
    readonly property string operationError: !selecting ? info.error || "" : ""
    Loader {
        id: shortcutDelay
        visible: false
        active: !!root.info.pending || root.registrationState === "pending"
            || (!!root.info.busy && root.info.autostart_pending === undefined)
        sourceComponent: runixControlStyle.progressDelay
    }
    readonly property string feedback: operationError || (selectedStatus ? selectedStatus.error || "" : "")
        || (shortcutDelay.item && shortcutDelay.item.elapsed
            ? info.pending || registrationState === "pending" ? "Waiting for the system…" : "Checking or saving shortcut…"
            : savedStatus(registrationState))
    readonly property bool feedbackError: !!operationError || !!(selectedStatus && selectedStatus.error)
        || ["conflict", "denied", "revoked", "mismatch", "unconfirmed",
            "unsupported", "unavailable", "error"].includes(registrationState)
    readonly property var contextActions: {
        const values = [{id: "record", semantic: "hotkey",
            label: systemManaged ? "Record Preference" : saved ? "Change Hotkey" : "Assign Hotkey",
            enabled: canRegister && !!capabilities.Keyboard}]
        if (systemManaged) {
            if (info.external_dialog) return [{id: "cancel", label: "Cancel Request", semantic: "dismiss", enabled: true}]
            values.push({id: "assign", label: "Ask System to Assign…", semantic: "hotkey", enabled: canRegister})
            if (capabilities.ExternalConfigure)
                values.push({id: "configure", label: "Configure All System Hotkeys…", semantic: "configure", enabled: canRegister})
        }
        if (saved) {
            values.push({id: "remove", label: "Remove Hotkey", semantic: "removeHotkey",
                enabled: ready && !info.repair_required})
            values.push({id: saved.enabled ? "disable" : "enable", label: saved.enabled ? "Disable Hotkey" : "Enable Hotkey",
                semantic: saved.enabled ? "disable" : "check",
                enabled: saved.enabled ? ready && !info.repair_required : canRegister})
        }
        values.push({id: "check", label: "Retry", semantic: "refresh", enabled: canRegister && !!info.check_again})
        return values
    }
    readonly property string actionRevision: JSON.stringify([info.selected_target, info.assignments, info.targets,
        info.saved, info.busy, info.pending, info.recording, info.capabilities, info.revision,
        info.backend_generation, info.target_revision, selecting])
    signal requested(string action, var target)
    property Item recordControl: null
    readonly property Item actionFocusControl: recordControl
    property var recorder: null
    property bool recorderWasOpen: false
    property bool restoreRecorderFocus: false
    ScrollBar.vertical: runixScrollBarComponent.createObject(null)
    background: Item {}
    clip: true
    contentWidth: availableWidth
    contentHeight: content.implicitHeight + 8
    onAvailableHeightChanged: Qt.callLater(root.revealFocusedControl)
    onAvailableWidthChanged: Qt.callLater(root.revealFocusedControl)
    onContentHeightChanged: Qt.callLater(root.revealFocusedControl)
    function revealFocusedControl() {
        if (recordControl && recordControl.activeFocus) reveal(recordControl)
    }
    function reveal(control) {
        if (embedded) {
            revealRequested(control)
            return
        }
        const view = contentItem
        const point = control.mapToItem(view.contentItem, 0, 0)
        const top = view.contentY
        const bottom = top + view.height
        let target = top
        if (point.y < top + 8) target = point.y - 8
        else if (point.y + control.height > bottom - 8) target = point.y + control.height - view.height + 8
        view.contentY = Math.max(0, Math.min(target, Math.max(0, view.contentHeight - view.height)))
    }
    function savedStatus(value) {
        return ({active: "", registered: "The system did not confirm the chosen shortcut.",
            unassigned: "", disabled: "Disabled",
            conflict: "Shortcut conflict", denied: "Permission denied", revoked: "Permission removed",
            mismatch: "The system selected a different shortcut",
            unconfirmed: "The system did not confirm the chosen shortcut",
            unsupported: "Not supported", unavailable: "Unavailable", error: "Could not register",
            cancelled: "Cancelled; retry when ready"})[value] || ""
    }
    function syncTarget() {
        if (!interactionActive || onboarding || info.busy || info.recording || !selecting) return
        requested("select", target)
    }
    function syncRecorder() {
        if (!recorder) return
		recorder.title = info.recorder_title || "Record shortcut"
		recorder.itemTitle = info.recorder_item_title || ""
		recorder.label = info.recorder_label || ""
		recorder.error = info.recorder_error || ""
		recorder.waitingForSystem = !!info.external_dialog
        recorder.phase = info.recorder_phase || "waiting"
		if (info.recording && !info.recorder_source_instance && !recorder.visible) recorder.open()
		else if ((!info.recording || info.recorder_source_instance) && recorder.visible) recorder.dismiss()
        if (recorderWasOpen && !info.recording) restoreRecorderFocus = true
        recorderWasOpen = !!info.recording
        if (restoreRecorderFocus && !info.recording && !info.busy) {
            restoreRecorderFocus = false
            Qt.callLater(function() {
                if (recordControl && recordControl.enabled) recordControl.forceActiveFocus(Qt.TabFocusReason)
            })
        }
    }
    Component.onCompleted: {
        recorder = runixHotkeyRecorderComponent.createObject(root)
        recorder.systemManaged = Qt.binding(function() { return root.systemManaged })
        recorder.parent = root.Overlay.overlay
        recorder.cancelled.connect(function() { root.requested("cancel", root.target) })
        recorder.confirmed.connect(function() { root.requested("confirm", root.target) })
        syncRecorder()
    }
    onInfoChanged: {
        Qt.callLater(root.syncTarget)
        syncRecorder()
    }
    Component.onDestruction: if (recorder) recorder.destroy()
    ColumnLayout {
        id: content
        x: 4; y: 4
        width: Math.max(0, root.availableWidth - 8)
        spacing: runixControlStyle.sectionSpacing
        Label {
            visible: root.onboarding
            text: "Set up your shortcut"
            font.pixelSize: runixControlStyle.headingSize
            font.bold: true
        }
        Loader {
            Layout.fillWidth: true
            Layout.maximumWidth: runixControlStyle.settingsGroupMaxWidth
            Layout.minimumWidth: 0
            active: !root.embedded
            sourceComponent: shortcutSection
        }
    }
    Component {
        id: shortcutSection
        Loader {
            sourceComponent: runixSettingsSectionComponent
            onLoaded: item.contentComponent = shortcutRow
        }
    }
    Component {
        id: shortcutRow
        Loader {
            sourceComponent: runixSettingsRowComponent
            onLoaded: {
                item.separator = Qt.binding(function() { return root.embedded })
                item.label = "Global shortcut"
                item.anchorId = "toggle-shortcut"
                item.status = Qt.binding(function() { return root.feedbackError ? "" : root.feedback })
                item.errorText = Qt.binding(function() { return root.feedbackError ? root.feedback : "" })
                item.editorComponent = shortcutEditor
                item.revealRequested.connect(root.reveal)
            }
        }
    }
    Component {
        id: shortcutEditor
        ColumnLayout {
            spacing: runixControlStyle.spacing
            Loader {
                objectName: "shortcut-record"
                sourceComponent: runixButtonComponent
                onLoaded: {
                    root.recordControl = item
                    item.text = Qt.binding(function() { return root.chosenLabel || "Assign shortcut" })
                    item.Accessible.name = Qt.binding(function() {
                        return root.chosenLabel ? "Change shortcut: " + root.chosenLabel : "Assign shortcut"
                    })
                    item.contentItem = shortcutButtonContent.createObject(item)
                    item.implicitHeight = Qt.binding(function() {
                        return Math.max(36, item.contentItem.implicitHeight + item.topPadding + item.bottomPadding)
                    })
                    item.available = Qt.binding(() => root.registerAvailable && !!root.capabilities.Keyboard)
                    item.inputPending = Qt.binding(() => root.registerPending)
                    item.clicked.connect(function() { root.requested("record", root.target) })
                }
            }
            Repeater {
                readonly property var actions: root.contextActions.filter(action => action.id === "assign" || action.id === "configure")
                id: registrationActions
                model: actions.length
                delegate: Loader {
                    required property int index
                    readonly property var action: registrationActions.actions[index]
                    sourceComponent: runixButtonComponent
                    onLoaded: {
                        item.text = Qt.binding(() => action.label)
                        item.available = Qt.binding(() => root.registerAvailable)
                        item.inputPending = Qt.binding(() => root.registerPending)
                        item.objectName = Qt.binding(() => "shortcut-" + action.id)
                        item.clicked.connect(() => root.requested(action.id, root.target))
                    }
                }
            }
            Label {
                Layout.fillWidth: true
                text: "Show or hide runix from any application, as long as runix is running."
                color: runixControlStyle.secondary
                wrapMode: Text.Wrap
            }
            Label {
                Layout.fillWidth: true
                visible: root.systemManaged
                text: "The desktop must confirm your chosen shortcut. A recorded preference is only a suggestion. "
                    + "Assign, Retry or Enable can replace the whole session: all shortcuts may stop until you confirm the system dialog. "
                    + "Remove or Disable stops this action in runix, but does not erase the desktop's saved choices."
                    + (root.capabilities.ExternalConfigure ? " Configure edits all session shortcuts, not only this action."
                        : " Use your desktop's shortcut settings, or retry with a preference. Saved system choices may remain.")
                color: runixControlStyle.secondary
                wrapMode: Text.Wrap
            }
            Label {
                Layout.fillWidth: true
                visible: !root.info.available
                text: "Global shortcuts are unavailable. You can remove or disable this shortcut. "
                    + "Open runix from the application menu or use runix control show in a terminal."
                color: runixControlStyle.secondary
                wrapMode: Text.Wrap
            }
            Label {
                Layout.fillWidth: true
                visible: !!root.info.external_dialog
                text: root.info.dialog_parent_missing
                    ? "The desktop dialog has no runix parent window. Check your desktop if it is not visible."
                    : "Use the desktop shortcut dialog."
                color: runixControlStyle.secondary
                wrapMode: Text.Wrap
            }
        }
    }
    Component {
        id: shortcutButtonContent
        Loader {
            sourceComponent: root.chosenLabel ? runixKeycapsComponent : shortcutButtonLabel
            onLoaded: {
                item.text = Qt.binding(() => root.chosenLabel || "Assign shortcut")
                if (sourceComponent === runixKeycapsComponent)
                    item.presentationEnabled = Qt.binding(() => runixControlStyle.inputAvailable(root.recordControl))
            }
        }
    }
    Component {
        id: shortcutButtonLabel
        Label { color: runixControlStyle.foreground(root.recordControl) }
    }
}
