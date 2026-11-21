import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

ScrollView {
    id: root
    property var info: ({})
    property bool onboarding: false
    signal requested(string action)
    readonly property Item actionFocusControl: recordButton.item
    ScrollBar.vertical: runixScrollBarComponent.createObject(null)
    background: Item {}
    clip: true
    contentWidth: availableWidth
    contentHeight: content.implicitHeight + 8
    function reveal(control) {
        const view = contentItem
        const point = control.mapToItem(view.contentItem, 0, 0)
        view.contentY = Math.max(0, Math.min(point.y - 8, Math.max(0, view.contentHeight - view.height)))
    }
    function savedStatus(value) {
        return ({active: "Ready to use", inactive: "Saved, but not active", unassigned: "No shortcut saved",
            conflict: "Also used by another shortcut", degraded: "Could not check the shortcut"})[value] || "Checking…"
    }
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
        Label {
            Layout.fillWidth: true
            text: "Saved: " + (root.info.saved_label || "Not assigned") + " · " + root.savedStatus(root.info.status)
            textFormat: Text.PlainText
            wrapMode: Text.Wrap
        }
        Notice { text: root.info.error || "" }
        Label {
            Layout.fillWidth: true
            text: "The shortcut works while runix is running, even with the launcher hidden. "
                + "Quit disables it until you start runix again."
            color: runixControlStyle.secondary
            wrapMode: Text.Wrap
        }
        Loader {
            objectName: "onboarding-autostart"
            visible: root.onboarding
            Layout.fillWidth: true
            sourceComponent: runixCheckBoxComponent
            onLoaded: {
                item.text = "Start at login"
                item.checked = Qt.binding(function() { return !!root.info.autostart && root.info.autostart.enabled })
                item.enabled = Qt.binding(function() { return !root.info.busy && !root.info.recording })
                item.toggled.connect(function() { root.requested(item.checked ? "autostart-on" : "autostart-off") })
            }
        }
        Label {
            visible: root.onboarding
            Layout.fillWidth: true
            text: "Start runix hidden through XDG autostart. Your session must run XDG autostart entries. "
                + "Saving a shortcut does not enable this. Remove duplicate runix startup lines yourself."
            color: runixControlStyle.secondary
            wrapMode: Text.Wrap
        }
        Notice { visible: root.onboarding && text.length > 0; text: root.info.autostart ? root.info.autostart.error || "" : "" }
        Pane {
            Layout.fillWidth: true
            padding: runixControlStyle.contentInset
            background: Rectangle {
                radius: runixControlStyle.radius
                color: runixControlStyle.button
                border.width: root.info.recording ? 2 : 1
                border.color: root.info.recorder_error || root.info.candidate_error ? runixControlStyle.error
                    : root.info.recording ? runixControlStyle.focus : runixControlStyle.separator
            }
            Label {
                width: parent.width
                text: root.info.recording ? "Press a key combination. Press Escape to cancel."
                    : root.info.candidate ? "New shortcut: " + root.info.candidate_label
                        + (root.info.candidate_status === "owned" || root.info.candidate_status === "active"
                            ? " · Assigned to runix" : " · Recorded; checked when you save")
                    : "Press Record shortcut, then press a key. You can hold Ctrl, Alt, Shift, or Super."
                textFormat: Text.PlainText
                color: runixControlStyle.text
                wrapMode: Text.Wrap
            }
        }
        Loader {
            id: recordButton
            objectName: "shortcut-record"
            sourceComponent: runixButtonComponent
            onLoaded: {
                item.text = Qt.binding(function() { return root.info.recording ? "Cancel recording" : "Record shortcut" })
                item.enabled = Qt.binding(function() {
                    return root.info.recording || (!root.info.busy && root.info.available)
                })
                item.clicked.connect(function() { root.requested(root.info.recording ? "cancel" : "record") })
                item.activeFocusChanged.connect(function() { if (item.activeFocus) root.reveal(item) })
            }
        }
        Notice { text: root.info.recorder_error || root.info.candidate_error || "" }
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
