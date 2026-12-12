import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import QtQuick.Window

Item {
    id: root
    property Window hostWindow: null
    property var presentation: ({active: false})
    property bool reducedMotion: false
    property var openingKeys: []
    property var popup: popupLoader.item
    property int requestId: 0
    property bool logicalOpen: false
    readonly property bool active: logicalOpen || !!popup && popup.visible
    readonly property Item cancelControl: popup && popup.contentItem ? popup.contentItem.cancelControl : null
    readonly property Item discardControl: popup && popup.contentItem ? popup.contentItem.discardControl : null
    readonly property Item confirmControl: popup && popup.contentItem ? popup.contentItem.confirmControl : null
    signal decided(int id, string outcome)
    signal closed()

    function present(snapshot) {
        if (!popup || !snapshot || !snapshot.active) return
        presentation = snapshot
        requestId = Number(snapshot.id)
        openingKeys = (snapshot.opening_keys || []).slice()
        logicalOpen = true
        popup.contentItem.resetScroll()
        popup.open()
        const id = requestId
        Qt.callLater(function() {
            if (!root.logicalOpen || root.requestId !== id || !root.hostWindow || !root.hostWindow.visible) return
            const target = Number(root.presentation.kind) === 0 && Number(root.presentation.initial_action) === 1
                ? root.confirmControl : root.cancelControl
            if (target) target.forceActiveFocus(Qt.TabFocusReason)
        })
    }
    function dismiss() {
        logicalOpen = false
        if (popup) popup.close()
    }
    function resolve(outcome) {
        if (!logicalOpen) return
        const id = requestId
        // Logical closure and disabled controls precede delivery, independently of the exit transition.
        logicalOpen = false
        popup.close()
        decided(id, outcome)
    }
    function inspect() {
        return {active: active, id: requestId, resolving: !logicalOpen,
            kind: presentation.kind, title: presentation.title, message: presentation.message,
            information: presentation.information, reduced_motion: reducedMotion,
            scroll_y: popup && popup.contentItem ? popup.contentItem.scrollY : 0,
            cancel_focused: !!cancelControl && cancelControl.activeFocus,
            confirm_focused: !!confirmControl && confirmControl.activeFocus}
    }
    function press(event, target) {
        if (!logicalOpen || openingKeys.includes(event.key) || event.isAutoRepeat) {
            event.accepted = true
            return
        }
        if (target && target.inputMethodComposing) return
        if (event.key === Qt.Key_Tab || event.key === Qt.Key_Backtab) {
            event.accepted = false
            return
        } else if (event.key === Qt.Key_Left || event.key === Qt.Key_Right
                   || event.key === Qt.Key_Up || event.key === Qt.Key_Down) {
            const backward = event.key === Qt.Key_Left || event.key === Qt.Key_Up
            const middle = discardControl && discardControl.visible
            const next = backward ? middle && target === confirmControl ? discardControl : cancelControl
                                  : middle && target === cancelControl ? discardControl : confirmControl
            if (next && next.enabled) next.forceActiveFocus(Qt.TabFocusReason)
        } else if (event.key === Qt.Key_Escape) resolve("cancelled")
        else if (event.key === Qt.Key_Return || event.key === Qt.Key_Enter) {
            if (target && target.activeFocus && target.enabled) {
                if (target === discardControl) resolve("discarded")
                else if (target === confirmControl) resolve("confirmed")
                else if (target === cancelControl) resolve("cancelled")
            }
        } else if (event.key === Qt.Key_Space) {
            // The focused shared AbstractButton owns native Space press/release activation.
            event.accepted = target !== cancelControl && target !== confirmControl && target !== discardControl
            return
        }
        event.accepted = true
    }
    function release(event) {
        if (openingKeys.includes(event.key)) {
            if (!event.isAutoRepeat) openingKeys = openingKeys.filter(key => key !== event.key)
            event.accepted = true
        } else event.accepted = !logicalOpen || event.isAutoRepeat || event.key !== Qt.Key_Space
    }
    function prepareButton(button, confirm, discard = false) {
        button.text = Qt.binding(function() {
            if (discard) return String(root.presentation.discard_label || "")
            return String(confirm ? root.presentation.confirm_label || "Confirm" : root.presentation.cancel_label || "Cancel")
        })
        button.enabled = Qt.binding(function() { return root.logicalOpen })
        button.showActiveFocus = true
        button.destructive = Qt.binding(function() { return confirm && Number(root.presentation.kind) === 2 })
        button.font.bold = confirm
        button.Accessible.name = Qt.binding(function() { return button.text })
        button.Accessible.description = Qt.binding(function() {
            if (discard) return "Discard changes"
            return confirm ? Number(root.presentation.kind) === 2 ? "Destructive action"
                : Number(root.presentation.kind) === 1 ? "Warning action" : "Confirm action" : "Cancel confirmation"
        })
        button.Keys.priority = Keys.BeforeItem
        button.Keys.pressed.connect(function(event) { root.press(event, button) })
        button.Keys.released.connect(root.release)
        button.clicked.connect(function() { root.resolve(discard ? "discarded" : confirm ? "confirmed" : "cancelled") })
    }
    Loader {
        id: popupLoader
        sourceComponent: runixPopupComponent
        onLoaded: {
            item.parent = Qt.binding(function() { return root.hostWindow ? root.hostWindow.Overlay.overlay : null })
            item.modalScrim = true
            item.restoreFocusOnClose = false
            item.closePolicy = Popup.NoAutoClose
            item.padding = runixControlStyle.sectionSpacing
            item.scrimFadeDuration = Qt.binding(function() { return root.reducedMotion ? 0 : 120 })
            item.width = Qt.binding(function() { return Math.min(400, 480, Math.max(0, root.hostWindow ? root.hostWindow.width - 32 : 400)) })
            item.x = Qt.binding(function() { return ((root.hostWindow ? root.hostWindow.width : 0) - item.width) / 2 })
            item.y = Qt.binding(function() { return ((root.hostWindow ? root.hostWindow.height : 0) - item.height) / 2 })
            // The visual container owns the content for the lifetime of this Popup.
            item.contentItem = dialogContent.createObject(item.contentItem.parent)
            item.height = Qt.binding(function() { return item.contentItem.implicitHeight + item.topPadding + item.bottomPadding })
            item.enter = enterTransition.createObject(item)
            item.exit = exitTransition.createObject(item)
        }
    }
    Connections {
        target: root.popup
        function onOpened() {
            if (!root.logicalOpen || !root.hostWindow || !root.hostWindow.visible) return
            const target = root.hostWindow.activeFocusItem
            if (target === root.cancelControl || target === root.confirmControl)
                target.forceActiveFocus(Qt.TabFocusReason)
        }
        function onClosed() { if (!root.logicalOpen) root.closed() }
    }
    Component {
        id: enterTransition
        Transition { NumberAnimation { property: "opacity"; from: 0; to: 1; duration: root.reducedMotion ? 0 : 150 } }
    }
    Component {
        id: exitTransition
        Transition { NumberAnimation { property: "opacity"; from: 1; to: 0; duration: root.reducedMotion ? 0 : 100 } }
    }
    Component {
        id: dialogContent
        ColumnLayout {
            id: content
            readonly property Item cancelControl: cancelLoader.item
            readonly property Item discardControl: discardLoader.item
            readonly property Item confirmControl: confirmLoader.item
            readonly property real scrollY: body.contentY
            function resetScroll() { body.contentY = 0 }
            spacing: runixControlStyle.formRowSpacing
            focus: true
            Keys.priority: Keys.BeforeItem
            Keys.onPressed: event => root.press(event, root.hostWindow ? root.hostWindow.activeFocusItem : null)
            Keys.onReleased: event => root.release(event)
            implicitHeight: body.implicitHeight + spacing + buttons.implicitHeight
            Accessible.role: Accessible.Dialog
            Accessible.name: String(root.presentation.title || "")
            Accessible.description: [root.presentation.message, root.presentation.information].filter(Boolean).join("\n\n")
            Flickable {
                id: body
                Layout.fillWidth: true
                Layout.preferredHeight: implicitHeight
                Layout.minimumHeight: implicitHeight
                implicitHeight: Math.min(Math.ceil(document.implicitHeight), Math.max(0, Math.floor(
                    (root.hostWindow ? root.hostWindow.height : 420) - 32
                    - 2 * runixControlStyle.sectionSpacing - content.spacing - buttons.implicitHeight)))
                contentWidth: width
                contentHeight: Math.ceil(document.implicitHeight)
                boundsBehavior: Flickable.StopAtBounds
                clip: true
                ScrollBar.vertical: runixScrollBarComponent.createObject(body, {policy: ScrollBar.AsNeeded})
                ColumnLayout {
                    id: document
                    width: Math.max(0, body.width - 12)
                    spacing: runixControlStyle.formRowSpacing
                    RowLayout {
                        Layout.fillWidth: true
                        spacing: runixControlStyle.spacing
                        Item {
                            Layout.preferredWidth: 40
                            Layout.preferredHeight: 40
                            Layout.alignment: Qt.AlignTop
                            visible: !!root.presentation.icon
                            Loader {
                                anchors.centerIn: parent
                                width: 24; height: 24
                                sourceComponent: runixIconComponent
                                onLoaded: {
                                    item.name = Qt.binding(() => root.presentation.icon === "warning" ? "triangle-alert"
                                        : root.presentation.icon === "delete" ? "circle-x" : root.presentation.icon === "info" ? "info" : "")
                                    item.size = 24
                                    item.color = Qt.binding(() => Number(root.presentation.kind) === 2
                                        ? runixControlStyle.errorIcon : runixControlStyle.icon)
                                }
                                Accessible.ignored: true
                            }
                        }
                        Label {
                            Layout.fillWidth: true
                            text: String(root.presentation.title || "")
                            textFormat: Text.PlainText
                            wrapMode: Text.Wrap
                            font.pixelSize: runixControlStyle.headingSize
                            font.bold: true
                            color: runixControlStyle.text
                        }
                    }
                    Label {
                        Layout.fillWidth: true
                        text: String(root.presentation.message || "")
                        textFormat: Text.PlainText
                        wrapMode: Text.Wrap
                        color: runixControlStyle.text
                    }
                    Label {
                        Layout.fillWidth: true
                        visible: !!text
                        text: String(root.presentation.information || "")
                        textFormat: Text.PlainText
                        wrapMode: Text.Wrap
                        color: runixControlStyle.secondary
                    }
                }
            }
            Item {
                Layout.fillWidth: true
                implicitHeight: buttons.implicitHeight
                GridLayout {
                    id: buttons
                    anchors.right: parent.right
                    width: Math.min(parent.width, implicitWidth)
                    columns: parent.width >= cancelLoader.implicitWidth + confirmLoader.implicitWidth + columnSpacing
                        + (discardLoader.visible ? discardLoader.implicitWidth + columnSpacing : 0)
                        ? (discardLoader.visible ? 3 : 2) : 1
                    columnSpacing: runixControlStyle.spacing
                    rowSpacing: runixControlStyle.spacing
                    Loader {
                        id: cancelLoader
                        Layout.maximumWidth: content.width
                        Layout.fillWidth: buttons.columns === 1
                        Layout.alignment: Qt.AlignLeft
                        sourceComponent: runixButtonComponent
                        onLoaded: root.prepareButton(item, false)
                    }
                    Loader {
                        id: discardLoader
                        active: !!root.presentation.discard_label
                        visible: active
                        Layout.maximumWidth: content.width
                        Layout.fillWidth: buttons.columns === 1
                        sourceComponent: runixButtonComponent
                        onLoaded: root.prepareButton(item, false, true)
                    }
                    Loader {
                        id: confirmLoader
                        Layout.maximumWidth: content.width
                        Layout.fillWidth: buttons.columns === 1
                        Layout.alignment: Qt.AlignRight
                        sourceComponent: runixButtonComponent
                        onLoaded: root.prepareButton(item, true)
                    }
                }
            }
        }
    }
}
