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
        return choice.target.action === target.action && choice.target.item_id === target.item_id
    }) || null
    readonly property bool selecting: !!selectedChoice && selectedChoice.id !== targetId
    readonly property string actionRevision: JSON.stringify([info.selected_target, info.assignments, info.targets,
        info.saved, info.busy, info.recording, selecting])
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
        return ({active: "Active", suspended: "Suspended while recording", inactive: "Saved, but inactive",
            unassigned: "No shortcut saved", degraded: "Could not check the shortcut",
            unavailable: "Command unavailable"})[value] || "Checking…"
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
            return {label: choice.title + " — " + (choice.saved_label || "Not assigned"),
                search: choice.title + " " + alias + " " + (choice.saved_label || "")}
        })
        if (JSON.stringify(assignmentControl.item.model) !== JSON.stringify(labels)) assignmentControl.item.model = labels
        assignmentControl.item.currentIndex = choices.findIndex(function(choice) { return choice.id === root.targetId })
    }
    onTargetIdChanged: { syncTarget(); refreshChoices() }
    onAliasesChanged: refreshChoices()
    function syncRecorder() {
        if (!recorder) return
        recorder.label = info.recorder_label || ""
        recorder.phase = info.recorder_phase || "waiting"
        recorder.countdownMs = info.recorder_countdown_ms || 0
        recorder.error = info.recorder_error || ""
        if (info.recording && !recorder.visible) recorder.open()
        else if (!info.recording && recorder.visible) recorder.dismiss()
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
        RowLayout {
            Layout.fillWidth: true
            Label { text: "Saved:" }
            Loader {
                objectName: "shortcut-saved-keycaps"
                sourceComponent: runixKeycapsComponent
                onLoaded: {
                    item.text = Qt.binding(function() { return root.info.saved_label || "Not assigned" })
                    item.accessibleText = Qt.binding(function() { return root.info.saved_label || "Not assigned" })
                }
            }
            Label {
                Layout.fillWidth: true
                text: "· " + root.savedStatus(root.selectedChoice ? root.selectedChoice.status : root.info.status)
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
        Loader {
            id: recordButton
            objectName: "shortcut-record"
            sourceComponent: runixButtonComponent
            onLoaded: {
                item.text = "Record shortcut"
                item.enabled = Qt.binding(function() {
                    return !root.info.busy && !root.info.recording && !root.selecting && root.info.available
                        && (!root.selectedChoice || root.selectedChoice.available)
                })
                item.clicked.connect(function() { root.requested("record", root.info.selected_target) })
                item.activeFocusChanged.connect(function() { if (item.activeFocus) root.reveal(item) })
            }
        }
        Notice { text: root.info.recorder_error || "" }
        Label {
            Layout.fillWidth: true
            text: "Shortcuts use key symbols, not physical positions. The compositor decides how they match across layouts. "
                + "Recording uses the active layout's unshifted symbol. "
                + "Other apps' bindings that bypass shortcut inhibition cannot be suppressed."
            color: runixControlStyle.secondary
            wrapMode: Text.Wrap
        }
        Label { visible: !!root.info.busy; text: "Checking or saving shortcut…"; color: runixControlStyle.loader }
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
