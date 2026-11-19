import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

Item {
    id: root
    property var hostWindow
    property var searchControl
    property bool recording: false
    property bool guarded: false
    property var footerControl: null
    property var entries: []
    property real progress: -1
    property bool reducedMotion: false
    readonly property var currentEntry: entries.length ? entries[0] : null
    readonly property bool toastAllowed: !!hostWindow && hostWindow.visible && !recording && !guarded && !expanded
    property var expanded: null
    property var readingID: 0
    property bool hovered: false
    onRecordingChanged: Qt.callLater(acknowledgePresentation)
    onGuardedChanged: Qt.callLater(acknowledgePresentation)
    onToastAllowedChanged: Qt.callLater(acknowledgePresentation)
    onFooterControlChanged: Qt.callLater(acknowledgePresentation)
    function reading(value) {
        hovered = value
        acknowledgePresentation()
    }
    property var returnFocus: null
    function request(op, id, value) {
        const target = bridge.itemAt(0)
        if (target) target.send(op, id || 0, !!value)
    }
    function containsFocus(item) {
        let focused = hostWindow ? hostWindow.activeFocusItem : null
        while (focused) {
            if (focused === item) return true
            focused = focused.parent
        }
        return false
    }
    function acknowledgePresentation() {
        const presented = toastAllowed && footerControl && footerControl.notificationPresented && currentEntry
            ? currentEntry.id : 0
        const pausedID = expanded ? expanded.id : presented && hovered ? presented : 0
        if (readingID && readingID !== pausedID) request("reading", readingID, false)
        if (pausedID) request("reading", pausedID, true)
        readingID = pausedID
        request("presented", presented)
    }
    onHostWindowChanged: {
        if (hostWindow) request("visible", 0, hostWindow.visible)
        Qt.callLater(acknowledgePresentation)
    }
    function restoreFocus() {
        const target = returnFocus && returnFocus.visible && returnFocus.enabled ? returnFocus : searchControl
        if (target) target.forceActiveFocus()
        returnFocus = null
    }
    function closeDetails() {
        if (!expanded) return false
        const id = expanded.id
        expanded = null
        detail.focus = false
        request("reading", id, false)
        Qt.callLater(restoreFocus)
        return true
    }
    function closeFocusedDetails() { return expanded && detail.activeFocus ? root.closeDetails() : false }
    function openDetails(entry, control) {
        if (!entry || recording || guarded || !hostWindow || !hostWindow.visible) return
        returnFocus = control
        expanded = entry
        request("reading", entry.id, true)
        request("read", entry.id)
        Qt.callLater(function() { fullText.forceActiveFocus() })
    }
    function focusNotifications() {
        if (expanded) { if (!recording && !guarded) fullText.forceActiveFocus(); return }
        if (toastAllowed && footerControl && footerControl.notificationPresented)
            openDetails(currentEntry, hostWindow.activeFocusItem)
    }
    function fullTextFor(entry) {
        return entry ? [entry.title, entry.message, entry.details, entry.session_details]
            .filter(function(part) { return !!part }).join("\n\n")
            + (entry.count > 1 ? "\n\nRepeated " + entry.count + " times." : "") : ""
    }
    component Action: Loader {
        id: action
        property string text: ""
        signal clicked()
        sourceComponent: runixButtonComponent
        onLoaded: {
            item.text = Qt.binding(function() { return action.text })
            item.clicked.connect(action.clicked)
        }
    }
    Repeater {
        id: bridge
        model: notificationState
        delegate: Item {
            readonly property var info: JSON.parse(model.snapshot)
            function send(op, id, value) { model.command = JSON.stringify({op: op, id: id, value: value}) }
            onProgressValueChanged: root.progress = progressValue
            readonly property real progressValue: model.progress
            onInfoChanged: {
                root.entries = info.entries || []
                root.reducedMotion = !!info.reduced_motion
                if (root.expanded) {
                    const current = info.entries.find(function(entry) { return entry.id === root.expanded.id })
                    if (current) root.expanded = current
                    else root.closeDetails()
                }
                Qt.callLater(root.acknowledgePresentation)
            }
            Component.onCompleted: {
                if (root.hostWindow) send("visible", 0, root.hostWindow.visible)
                Qt.callLater(root.acknowledgePresentation)
            }
            Connections {
                target: root.hostWindow
                function onVisibleChanged() {
                    send("visible", 0, root.hostWindow.visible)
                    Qt.callLater(root.acknowledgePresentation)
                }
            }
        }
    }
    Shortcut {
        sequence: "Alt+N"
        autoRepeat: false
        enabled: root.toastAllowed && !!root.currentEntry && !!root.footerControl
            && root.footerControl.notificationPresented
        onActivated: root.focusNotifications()
    }
    Connections {
        target: root.footerControl
        function onNotificationPresentedChanged() { Qt.callLater(root.acknowledgePresentation) }
    }
    FocusScope {
        id: detail
        enabled: !root.recording && !root.guarded
        visible: !!root.expanded
        anchors.fill: parent
        anchors.margins: 12
        Rectangle {
            anchors.fill: parent
            color: runixControlStyle.popup
            border.color: runixControlStyle.popupBorder
            radius: runixControlStyle.radius
        }
        ColumnLayout {
            anchors.fill: parent
            anchors.margins: 12
            spacing: 8
            Label { text: "Notification details"; font.bold: true; color: runixControlStyle.text }
            Flickable {
                id: scroll
                Layout.fillWidth: true
                Layout.fillHeight: true
                clip: true
                boundsBehavior: Flickable.StopAtBounds
                ScrollBar.vertical: runixScrollBarComponent.createObject(null, {policy: ScrollBar.AsNeeded})
                TextArea.flickable: TextArea {
                    id: fullText
                    text: root.fullTextFor(root.expanded)
                    textFormat: TextEdit.PlainText
                    color: runixControlStyle.text
                    selectionColor: activeAppearance.surfaces.selection
                    selectedTextColor: runixControlStyle.selectedText
                    background: Item {}
                    readOnly: true
                    selectByMouse: true
                    persistentSelection: true
                    wrapMode: TextEdit.WrapAnywhere
                    activeFocusOnTab: true
                    KeyNavigation.tab: copyDetails.item
                    KeyNavigation.backtab: closeButton.item
                    onTextChanged: { cursorPosition = 0; scroll.contentY = 0 }
                }
            }
            RowLayout {
                Action {
                    id: copyDetails
                    text: "Copy full text"
                    onClicked: { if (root.expanded) root.request("copy", root.expanded.id) }
                    onLoaded: {
                        item.KeyNavigation.tab = dismissDetails.item
                        item.KeyNavigation.backtab = fullText
                    }
                }
                Action {
                    id: dismissDetails
                    text: "Dismiss"
                    onClicked: {
                        const id = root.expanded.id
                        root.closeDetails()
                        root.request("dismiss", id)
                    }
                    onLoaded: {
                        item.KeyNavigation.tab = closeButton.item
                        item.KeyNavigation.backtab = copyDetails.item
                    }
                }
                Item { Layout.fillWidth: true }
                Action {
                    id: closeButton
                    text: "Close"
                    onClicked: root.closeDetails()
                    onLoaded: {
                        item.KeyNavigation.tab = fullText
                        item.KeyNavigation.backtab = dismissDetails.item
                    }
                }
            }
        }
    }
}
