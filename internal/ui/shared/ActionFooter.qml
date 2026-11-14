import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

Item {
    id: root
    implicitHeight: 44
    property var actions: []
    property bool allowed: true
    property bool toggleAllowed: true
    property string primaryObjectName: "context-primary-action"
    property string contextLabel: ""
    property string contextIcon: ""
    readonly property var primaryAction: actions.length ? actions[0] : null
    property string primaryShortcut: primaryAction ? primaryAction.shortcut || "" : ""
    readonly property alias primaryControl: primaryButton
    readonly property alias actionsControl: actionsButton
    signal triggered(var action)
    signal toggleRequested()

    function invoke(captured) {
        if (!captured || !allowed) return
        const current = actions.find(function(action) { return action.id === captured.id })
        if (current && current.enabled && !current.busy) triggered(captured)
    }
    component Target: Button {
        id: control
        property string shortcut: ""
        property bool busy: false
        property bool destructive: false
        property var capture: null
        property var captureTarget: function() { return null }
        signal invoked(var captured)
        implicitWidth: contentItem.implicitWidth + leftPadding + rightPadding
        implicitHeight: 36
        leftPadding: runixControlStyle.spacing
        rightPadding: runixControlStyle.spacing
        focusPolicy: Qt.StrongFocus
        autoRepeat: false
        Accessible.name: text
        Accessible.description: shortcut
        contentItem: RowLayout {
            spacing: runixControlStyle.spacing
            Label {
                visible: control.busy
                text: "◌"
                color: runixControlStyle.loader
            }
            Label {
                id: label
                Layout.fillWidth: true
                Layout.minimumWidth: 0
                text: control.text
                textFormat: Text.PlainText
                elide: Text.ElideRight
                color: !control.enabled ? runixControlStyle.disabled
                    : control.destructive ? runixControlStyle.error : runixControlStyle.text
            }
            Rectangle {
                id: keycap
                visible: control.shortcut.length > 0
                implicitWidth: visible ? keyLabel.implicitWidth + 16 : 0
                implicitHeight: 22
                radius: runixControlStyle.radius
                color: runixControlStyle.button
                Label {
                    id: keyLabel
                    anchors.centerIn: parent
                    text: control.shortcut
                    textFormat: Text.PlainText
                    color: runixControlStyle.foreground(control)
                }
            }
        }
        background: Rectangle {
            radius: runixControlStyle.radius
            color: !control.enabled ? "transparent" : pointer.pressed ? runixControlStyle.press
                : pointer.containsMouse ? runixControlStyle.hover : "transparent"
            border.width: control.visualFocus ? 2 : 0
            border.color: runixControlStyle.focus
        }
        onClicked: invoked(captureTarget())
        Keys.onPressed: function(event) {
            if (![Qt.Key_Return, Qt.Key_Enter, Qt.Key_Space].includes(event.key)) return
            if (!event.isAutoRepeat) invoked(captureTarget())
            event.accepted = true
        }
        Keys.onReleased: function(event) {
            if ([Qt.Key_Return, Qt.Key_Enter, Qt.Key_Space].includes(event.key)) event.accepted = true
        }
        MouseArea {
            id: pointer
            anchors.fill: parent
            acceptedButtons: Qt.LeftButton
            hoverEnabled: true
            onPressed: {
                control.forceActiveFocus(Qt.MouseFocusReason)
                control.capture = control.captureTarget()
            }
            onClicked: {
                const captured = control.capture
                control.capture = null
                control.invoked(captured)
            }
            onCanceled: control.capture = null
            onDoubleClicked: function(event) { event.accepted = true }
        }
    }
    Rectangle {
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.top: parent.top
        height: 1
        color: runixControlStyle.separator
    }
    RowLayout {
        anchors.fill: parent
        spacing: runixControlStyle.spacing
        Image {
            visible: root.contextIcon.length > 0
            source: root.contextIcon
            sourceSize: Qt.size(20, 20)
            Layout.preferredWidth: 20
            Layout.preferredHeight: 20
        }
        Label {
            visible: root.contextLabel.length > 0
            text: root.contextLabel
            textFormat: Text.PlainText
            color: runixControlStyle.secondary
            elide: Text.ElideRight
            Layout.minimumWidth: 0
            Layout.maximumWidth: Math.max(0, root.width - primaryButton.implicitWidth
                - actionsButton.implicitWidth - 20 - 4 * parent.spacing)
        }
        Item { Layout.fillWidth: true; Layout.minimumWidth: 0 }
        Target {
            id: primaryButton
            objectName: root.primaryObjectName
            Layout.minimumWidth: 0
            Layout.maximumWidth: Math.max(0, root.width - actionsButton.implicitWidth - parent.spacing)
            text: !root.primaryAction ? "" : root.primaryAction.busy
                ? root.primaryAction.busyLabel || "Working…" : root.primaryAction.label
            shortcut: root.primaryShortcut
            busy: !!root.primaryAction && !!root.primaryAction.busy
            destructive: !!root.primaryAction && !!root.primaryAction.destructive
            enabled: root.allowed && !!root.primaryAction && !!root.primaryAction.enabled && !busy
            captureTarget: function() { return root.primaryAction }
            onInvoked: function(captured) { root.invoke(captured) }
        }
        Target {
            id: actionsButton
            text: "Actions"
            shortcut: "Alt+A"
            enabled: root.allowed && root.toggleAllowed && root.actions.length > 0
            onInvoked: root.toggleRequested()
        }
    }
}
