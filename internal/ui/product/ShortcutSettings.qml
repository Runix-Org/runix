import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

ScrollView {
    id: root
    property var info: ({})
    property bool onboarding: false
    signal requested(string action)
    readonly property Item actionFocusControl: recordButton.item
    property var recorder: null
    property bool recorderWasOpen: false
    property bool restoreRecorderFocus: false
    ScrollBar.vertical: runixScrollBarComponent.createObject(null)
    background: Item {}
    clip: true
    contentWidth: availableWidth
    contentHeight: content.implicitHeight + 8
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
            unassigned: "No shortcut saved", degraded: "Could not check the shortcut"})[value] || "Checking…"
    }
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
        recorder.cancelled.connect(function() { root.requested("cancel") })
        recorder.confirmed.connect(function() { root.requested("confirm") })
        syncRecorder()
    }
    onInfoChanged: syncRecorder()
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
        spacing: runixControlStyle.formRowSpacing
        Label {
            text: root.onboarding ? "Set up your shortcut" : "Show or hide runix"
            font.pixelSize: runixControlStyle.headingSize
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
                text: "· " + root.savedStatus(root.info.status)
                textFormat: Text.PlainText
                wrapMode: Text.Wrap
            }
        }
        Notice { text: root.info.error || "" }
        Label {
            Layout.fillWidth: true
            text: "The shortcut works while runix is running, even with the launcher hidden. "
                + "Quit disables it until you start runix again."
            color: runixControlStyle.secondary
            wrapMode: Text.Wrap
        }
        RowLayout {
            Layout.fillWidth: true
            Label {
                Layout.fillWidth: true
                text: "Only the runix toggle is assigned here. Start at login is in General settings."
                color: runixControlStyle.secondary
                wrapMode: Text.Wrap
            }
        }
        Loader {
            id: recordButton
            objectName: "shortcut-record"
            sourceComponent: runixButtonComponent
            onLoaded: {
                item.text = "Record shortcut"
                item.enabled = Qt.binding(function() {
                    return !root.info.busy && !root.info.recording && root.info.available
                })
                item.clicked.connect(function() { root.requested("record") })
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
}
