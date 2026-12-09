import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

ScrollView {
    id: root
    property var info: ({})
    property bool onboarding: false
    property var aliases: ({})
    property string targetId: "toggle"
    property var assignmentControl: null
    readonly property var choices: info.choices || []
    readonly property var selectedChoice: choices.find(function(choice) {
        const target = info.selected_target || {action: "toggle"}
		return choice.target.action === target.action && choice.target.provider_id === target.provider_id
			&& choice.target.item_id === target.item_id
    }) || null
    readonly property bool selecting: !!selectedChoice && selectedChoice.id !== targetId
    readonly property var capabilities: info.capabilities || ({})
    readonly property bool systemManaged: capabilities.Ownership === 2
    readonly property bool ready: !info.busy && !info.pending && !info.recording && !selecting
    readonly property bool canRegister: ready && !!info.available && !info.repair_required
        && (!selectedChoice || selectedChoice.available)
    readonly property var selectedStatus: (info.targets || []).find(function(status) {
        const target = info.selected_target || {action: "toggle"}
		return status.target.action === target.action && status.target.provider_id === target.provider_id
			&& status.target.item_id === target.item_id
    }) || null
    readonly property string effectiveLabel: selectedChoice ? selectedChoice.effective_label || "" : ""
    readonly property string systemDescription: selectedChoice ? selectedChoice.description || "" : ""
    readonly property string registrationState: selectedStatus ? selectedStatus.registration : info.state || "unassigned"
    readonly property var contextActions: {
        const values = [{id: "record", label: systemManaged ? "Record preference" : info.saved ? "Change shortcut" : "Assign shortcut",
            enabled: canRegister && !!capabilities.Keyboard}]
        if (systemManaged) {
            if (info.external_dialog) return [{id: "cancel", label: "Cancel request", enabled: true}]
            values.push({id: "assign", label: "Ask system to assign", enabled: canRegister})
            if (capabilities.ExternalConfigure)
                values.push({id: "configure", label: "Configure all system shortcuts", enabled: canRegister})
        }
        if (info.saved) {
            values.push({id: "remove", label: "Remove", enabled: ready && !info.repair_required, destructive: true})
            values.push({id: info.saved.enabled ? "disable" : "enable", label: info.saved.enabled ? "Disable" : "Enable",
                enabled: info.saved.enabled ? ready && !info.repair_required : canRegister})
        }
        values.push({id: "check", label: "Retry", enabled: canRegister && !!info.check_again})
        return values
    }
    readonly property string actionRevision: JSON.stringify([info.selected_target, info.assignments, info.targets,
        info.saved, info.busy, info.pending, info.recording, info.capabilities, info.revision,
        info.backend_generation, info.target_revision, selecting])
    signal requested(string action, var target)
    signal selectionRequested(string id)
    readonly property Item actionFocusControl: recordButton.item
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
        if (recordButton.item && recordButton.item.activeFocus) reveal(recordButton.item)
        else if (assignmentControl && assignmentControl.item && assignmentControl.item.activeFocus)
            reveal(assignmentControl.item)
    }
    function reveal(control) {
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
        return ({active: "Active", registered: "Registered; the system did not report the combination",
            pending: "Waiting for the system", unassigned: "Not assigned", disabled: "Disabled",
            conflict: "Shortcut conflict", denied: "Permission denied", revoked: "Permission removed",
            mismatch: "The system selected a different shortcut",
            unconfirmed: "The system did not confirm the chosen shortcut",
            unsupported: "Not supported", unavailable: "Unavailable", error: "Could not register",
            cancelled: "Cancelled; retry when ready"})[value] || "Not confirmed"
    }
    function syncTarget() {
        if (onboarding || info.busy || info.recording) return
        const target = choices.find(function(choice) { return choice.id === root.targetId })
        if (target && (!selectedChoice || target.id !== selectedChoice.id)) requested("select", target.target)
    }
    function refreshChoices() {
        if (!assignmentControl || !assignmentControl.item) return
        const labels = choices.map(function(choice) {
            const alias = aliases[choice.identity] || ""
            const effective = (choice.state === "active" ? choice.effective_label : "") || choice.description
                || (choice.assigned ? "Saved; not confirmed" : "Not assigned")
            return {id: choice.id, label: choice.title + " — " + effective,
                search: choice.title + " " + alias + " " + (choice.saved_label || "") + " " + effective}
        })
        if (JSON.stringify(assignmentControl.item.model) !== JSON.stringify(labels)) assignmentControl.item.model = labels
        assignmentControl.item.currentIndex = choices.findIndex(function(choice) { return choice.id === root.targetId })
    }
    onTargetIdChanged: { syncTarget(); refreshChoices() }
    onAliasesChanged: refreshChoices()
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
                if (recordButton.item && recordButton.item.enabled) recordButton.item.forceActiveFocus(Qt.TabFocusReason)
            })
        }
    }
    Component.onCompleted: {
        recorder = runixHotkeyRecorderComponent.createObject(root)
        recorder.systemManaged = Qt.binding(function() { return root.systemManaged })
        recorder.parent = root.Overlay.overlay
        recorder.cancelled.connect(function() { root.requested("cancel", root.info.selected_target) })
        recorder.confirmed.connect(function() { root.requested("confirm", root.info.selected_target) })
        syncRecorder()
    }
    onInfoChanged: { syncTarget(); refreshChoices(); syncRecorder() }
    Component.onDestruction: if (recorder) recorder.destroy()
    component Notice: Label {
        Layout.fillWidth: true
        visible: text.length > 0
        textFormat: Text.PlainText
        wrapMode: Text.Wrap
        color: runixControlStyle.error
    }
    ColumnLayout {
        id: content
        x: 4; y: 4
        width: Math.max(0, root.availableWidth - 8)
        spacing: runixControlStyle.sectionSpacing
        Label {
            text: root.onboarding ? "Set up your shortcut" : "Hotkey assignments"
            font.pixelSize: runixControlStyle.headingSize
            font.bold: true
        }
        Loader {
            Layout.fillWidth: true
            Layout.maximumWidth: runixControlStyle.settingsGroupMaxWidth
            Layout.minimumWidth: 0
            visible: !root.onboarding
            sourceComponent: runixSettingsSectionComponent
            onLoaded: {
                item.title = "Commands"
                item.description = "Choose an assignment to record, replace or remove. Start at login is in General settings."
                item.contentComponent = assignmentRow
            }
        }
        Label {
            Layout.fillWidth: true
            text: root.selectedChoice ? root.selectedChoice.title : "Show or hide runix"
            textFormat: Text.PlainText
            wrapMode: Text.Wrap
            font.bold: true
        }
        ColumnLayout {
            Layout.fillWidth: true
            spacing: 8
            Label { text: root.systemManaged ? "Preferred:" : "Saved:" }
            Loader {
                objectName: "shortcut-saved-keycaps"
                Layout.maximumWidth: root.availableWidth - 8
                sourceComponent: runixKeycapsComponent
                onLoaded: {
                    item.text = Qt.binding(function() { return root.info.saved_label
                        || (root.systemManaged ? "No preference" : "Not assigned") })
                    item.accessibleText = Qt.binding(function() { return item.text })
                }
            }
            Label { text: "Effective:" }
            Loader {
                visible: root.effectiveLabel.length > 0
                Layout.maximumWidth: root.availableWidth - 8
                sourceComponent: runixKeycapsComponent
                onLoaded: item.text = Qt.binding(function() { return root.effectiveLabel })
            }
            Label {
                Layout.fillWidth: true
                visible: !root.effectiveLabel
                text: root.systemDescription || "The current combination is not confirmed."
                textFormat: Text.PlainText
                wrapMode: Text.Wrap
            }
            Label {
                objectName: "shortcut-registration-status"
                Layout.fillWidth: true
                text: root.info.pending ? "Waiting for the system…"
                    : root.info.suspended ? "Own shortcuts are paused while recording."
                    : root.savedStatus(root.selectedStatus ? root.selectedStatus.state : root.registrationState)
                textFormat: Text.PlainText
                wrapMode: Text.Wrap
            }
        }
        Notice { text: root.info.error || "" }
        Notice { text: root.selectedChoice ? root.selectedChoice.error : "" }
        Label {
            Layout.fillWidth: true
            text: "The shortcut works while runix is running, even with the launcher hidden. "
                + "Quit disables it until you start runix again."
            color: runixControlStyle.secondary
            wrapMode: Text.Wrap
        }
        Label {
            Layout.fillWidth: true
            visible: root.systemManaged
            text: "The desktop chooses the actual combination. A recorded preference is only a suggestion. "
                + "Assign, Retry or Enable can replace the whole session: all shortcuts may stop until you confirm the system dialog. "
                + "Remove or Disable stops this action in runix, but does not erase the desktop's saved choices."
                + (root.capabilities.ExternalConfigure ? " Configure edits all session shortcuts, not only this action."
                    : " This portal has no configuration dialog API. Use your desktop's shortcut settings, or retry with a preference. Saved system choices may remain.")
            color: runixControlStyle.secondary
            wrapMode: Text.Wrap
        }
        Label {
            Layout.fillWidth: true
            visible: !root.info.available
            text: "Global shortcuts are unavailable. You can view or remove saved assignments. "
                + "Open runix from the application menu or use runix control show in a terminal."
            color: runixControlStyle.secondary
            wrapMode: Text.Wrap
        }
        Loader {
            id: recordButton
            objectName: "shortcut-record"
            sourceComponent: runixButtonComponent
            onLoaded: {
                item.text = Qt.binding(function() { return root.systemManaged ? "Record preference"
                    : root.info.saved ? "Change shortcut" : "Assign shortcut" })
                item.enabled = Qt.binding(function() { return root.canRegister && !!root.capabilities.Keyboard })
                item.clicked.connect(function() { root.requested("record", root.info.selected_target) })
                item.activeFocusChanged.connect(function() { if (item.activeFocus) root.reveal(item) })
            }
        }
        Notice { text: root.info.recorder_error || "" }
        Repeater {
            model: root.contextActions.filter(function(action) { return action.id === "assign" || action.id === "configure" })
            delegate: Loader {
                required property var modelData
                sourceComponent: runixButtonComponent
                onLoaded: {
                    item.text = Qt.binding(function() { return modelData.label })
                    item.enabled = Qt.binding(function() { return modelData.enabled })
                    item.objectName = "shortcut-" + modelData.id
                    item.clicked.connect(function() { root.requested(modelData.id, root.info.selected_target) })
                    item.activeFocusChanged.connect(function() { if (item.activeFocus) root.reveal(item) })
                }
            }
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
        Label {
            Layout.fillWidth: true
            text: "Shortcuts use key symbols, not physical positions. The compositor decides how they match across layouts. "
                + "Recording uses the active layout's unshifted symbol. "
                + "Other apps' bindings that bypass shortcut inhibition cannot be suppressed."
            color: runixControlStyle.secondary
            wrapMode: Text.Wrap
        }
        Label {
            Layout.fillWidth: true
            visible: !!root.info.busy
            text: root.info.external_dialog ? "Waiting for the desktop…" : "Checking or saving shortcut…"
            color: runixControlStyle.loader
            wrapMode: Text.Wrap
        }
    }
    Component {
        id: assignmentRow
        Loader {
            sourceComponent: runixSettingsRowComponent
            onLoaded: {
                item.label = "Assignment"
                item.anchorId = "hotkey-assignments"
                item.editorComponent = assignmentEditor
                item.revealRequested.connect(root.reveal)
            }
        }
    }
    Component {
        id: assignmentEditor
        Loader {
            id: assignmentBox
            objectName: "hotkey-assignments"
            sourceComponent: runixComboBoxComponent
            onLoaded: {
                root.assignmentControl = assignmentBox
                item.Accessible.name = "Hotkey assignment"
                item.searchable = true
                item.textRole = "label"
                item.valueRole = "id"
                item.searchRole = "search"
                item.enabled = Qt.binding(function() { return !root.info.busy && !root.info.recording })
                item.activated.connect(function(index) {
                    const choice = root.choices[index]
                    if (choice && !root.info.busy && !root.info.recording) root.selectionRequested(choice.id)
                    root.refreshChoices()
                })
                item.activeFocusChanged.connect(function() { if (item.activeFocus) root.reveal(item) })
                root.refreshChoices()
            }
        }
    }
}
