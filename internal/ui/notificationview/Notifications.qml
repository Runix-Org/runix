import Runix.Input 1.0
import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import QtQuick.Window

Item {
    id: root
    property var hostWindow
    property bool presentationVisible: !!hostWindow && hostWindow.visible
    onPresentationVisibleChanged: request("visible", 0, presentationVisible)
    property var searchControl
    property bool recording: false
    property bool guarded: false
    property var footerControl: null
    property bool historyAvailable: false
    signal historyRequested()
    signal settingsRequested(string section)
    signal routeRequested(string route)
    property double routeSerial: 0
    property var entries: []
    property real progress: -1
    property bool reducedMotion: false
    readonly property var currentEntry: entries.length ? entries[0] : null
    readonly property bool toastAllowed: !!hostWindow && hostWindow.visible && !recording && !guarded && !expanded
    property var expanded: null
    property var readingID: 0
    property bool technicalExpanded: false
    readonly property alias messageControl: fullText
    readonly property alias detailScroll: scroll
    function actionsFor(entry, details) {
        if (!entry) return []
        const values = []
        function add(id, label, enabled, semantic, group) {
            if (enabled) values.push({id: id, label: label, enabled: true, busy: false,
                semantic: semantic, group: group || "",
                context: entry.id, revision: entry.action_revision})
        }
        add("details", "Show Details", !details && !entry.missing, "details", "")
        for (const source of entry.actions || []) {
            const semantic = ({"review-shortcuts": "hotkey", "cancel-rates": "dismiss",
                "retry-rates": "refresh"})[source.id] || "open"
            if (source.enabled) values.push({id: "source:" + source.id, label: source.label,
                enabled: true, busy: !!source.busy, destructive: !!source.destructive,
                semantic: semantic, group: "Notifications",
                context: entry.id, revision: entry.action_revision, sourceActionID: source.id})
        }
        add("copy-message", "Copy Message", !entry.missing, "copy", "")
        add("copy-details", "Copy Details", !entry.missing, "copy", "")
        add("read", "Mark as Read", !entry.read && !entry.missing, "read", "")
        add("dismiss", "Dismiss Toast", !!currentEntry && currentEntry.id === entry.id, "dismiss", "")
        add("history", "Open Notifications History", historyAvailable, "history", "")
        if (details) add("close", "Close", true, "back", "")
        return values
    }
    readonly property var contextActions: actionsFor(expanded, true)
    function dispatchFor(captured, entry) {
        if (!entry || recording || guarded || !hostWindow.visible || !captured
                || captured.context !== entry.id || captured.revision !== entry.action_revision) return false
        const current = actionsFor(entry, !!expanded).find(action => action.id === captured.id)
        if (!current || !current.enabled || current.busy) return false
        if (current.id === "close") closeDetails()
        else if (current.id === "history") historyRequested()
        else if (current.id === "details") openDetails(entry, hostWindow.activeFocusItem)
        else request(current.sourceActionID ? "source" : current.id, entry.id, false,
            captured.revision, current.sourceActionID)
        return true
    }
    function dispatchAction(captured) { return dispatchFor(captured, expanded) }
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
    function request(op, id, value, revision, actionID) {
        const target = bridge.itemAt(0)
        const entry = expanded && expanded.id === id ? expanded : entries.find(item => item.id === id)
        if (target) target.send(op, id || 0, !!value,
            revision === undefined && entry ? entry.action_revision : revision, actionID)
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
        if (hostWindow) request("visible", 0, presentationVisible)
        Qt.callLater(acknowledgePresentation)
    }
    function usableFocus(item) {
        if (!item || item.Window.window !== hostWindow) return false
        for (let ancestor = item; ancestor; ancestor = ancestor.parent) {
            if (!ancestor.visible || !ancestor.enabled || (ancestor instanceof Loader && !ancestor.active)) return false
        }
        return true
    }
    function restoreFocus() {
        const target = usableFocus(returnFocus) ? returnFocus : searchControl
        if (hostWindow.visible && !recording && !guarded && usableFocus(target)) target.forceActiveFocus()
        returnFocus = null
    }
    function closeDetails() {
        if (!expanded) return false
        request("close", expanded.id)
        expanded = null
        detail.focus = false
        Qt.callLater(restoreFocus)
        return true
    }
    function closeFocusedDetails() { return expanded && !recording && !guarded ? root.closeDetails() : false }
    function openDetails(entry, control) {
        if (!entry || recording || guarded || !hostWindow || !hostWindow.visible) return
        returnFocus = control
        technicalExpanded = false
        expanded = Object.assign({}, entry, {missing: true})
        request("open", entry.id)
        Qt.callLater(function() { if (root.expanded && detail.enabled) fullText.forceActiveFocus() })
    }
    function openDesktopDetails(id, revision) {
        const target = bridge.itemAt(0)
        const entry = target ? target.info.detail : null
        if (!entry || entry.id !== id || entry.action_revision !== revision
                || recording || guarded || !hostWindow || !hostWindow.visible) return false
        openDetails(entry, searchControl)
        return !!expanded && expanded.id === id && !recording && !guarded && hostWindow.visible
    }
    function focusNotifications() {
        if (expanded) { if (!recording && !guarded) fullText.forceActiveFocus(); return }
        if (toastAllowed && footerControl && footerControl.notificationPresented)
            openDetails(currentEntry, hostWindow.activeFocusItem)
    }
    function fullTextFor(entry) {
        return entry ? [entry.title, entry.message].filter(part => !!part).join("\n\n") : ""
    }
    function revealDetail(top, height) {
        if (top < scroll.contentY) scroll.contentY = Math.max(0, top)
        else if (top + height > scroll.contentY + scroll.height)
            scroll.contentY = Math.max(0, top + height - scroll.height)
    }
    function inspectDetails() {
        function bounds(item) {
            if (!item) return null
            const point = item.mapToItem(root.hostWindow.contentItem, 0, 0)
            return {x: point.x, y: point.y, width: item.width, height: item.height,
                visible: !!root.expanded && item.visible, enabled: item.enabled, focused: item.activeFocus}
        }
        return {technicalExpanded: technicalExpanded, scrollY: scroll.contentY,
            selectionStart: fullText.selectionStart, selectionEnd: fullText.selectionEnd,
            message: bounds(fullText), technical: bounds(technicalText), toggle: bounds(technicalToggle.item),
            actions: contextActions.map(function(action, index) {
                const loader = detailActions.itemAt(index)
                return Object.assign({}, action, {bounds: bounds(loader ? loader.item : null)})
            })}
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
            function send(op, id, value, revision, actionID) {
                model.command = JSON.stringify({op: op, id: id, value: value,
                    revision: revision, action_id: actionID})
            }
            onProgressValueChanged: root.progress = progressValue
            readonly property real progressValue: model.progress
            onInfoChanged: {
                root.entries = info.entries || []
                root.reducedMotion = !!info.reduced_motion
                if (root.expanded && info.detail && info.detail.id === root.expanded.id)
                    root.expanded = info.detail
                if (info.route_serial > root.routeSerial) {
                    root.routeSerial = info.route_serial
                    if (info.route_key) root.routeRequested(info.route_key)
                    else root.settingsRequested(info.route_section)
                }
                Qt.callLater(root.acknowledgePresentation)
            }
            Component.onCompleted: {
                if (root.hostWindow) send("visible", 0, root.presentationVisible)
                Qt.callLater(root.acknowledgePresentation)
            }
            Connections {
                target: root.hostWindow
                function onVisibleChanged() {
                    send("visible", 0, root.presentationVisible)
                    Qt.callLater(root.acknowledgePresentation)
                }
            }
        }
    }
    PhysicalShortcut {
        sequence: "Alt+N"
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
        MouseArea { anchors.fill: parent; onPressed: mouse => { mouse.accepted = true } }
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
            RowLayout {
                Layout.fillWidth: true
                Loader {
                    Layout.preferredWidth: 16
                    Layout.preferredHeight: 16
                    sourceComponent: runixIconComponent
                    onLoaded: {
                        item.name = Qt.binding(function() {
                            return root.expanded ? ({info: "info", success: "circle-check", warning: "triangle-alert",
                                error: "circle-x", progress: "loader-circle"})[root.expanded.severity] || "info" : "info"
                        })
                        item.color = Qt.binding(function() {
                            return root.expanded && root.expanded.severity === "progress" ? runixControlStyle.loader
                                : runixControlStyle.hueIcon(root.expanded ? ({info: "blue", success: "green",
                                    warning: "yellow", error: "red"})[root.expanded.severity] || "blue" : "blue")
                        })
                    }
                    Accessible.ignored: true
                }
                Label { text: "Notification details"; font.bold: true; color: runixControlStyle.text }
            }
            Flickable {
                id: scroll
                objectName: "notification-detail-scroll"
                Layout.fillWidth: true
                Layout.fillHeight: true
                contentWidth: width
                contentHeight: document.height
                clip: true
                boundsBehavior: Flickable.StopAtBounds
                ScrollBar.vertical: runixScrollBarComponent.createObject(scroll, {policy: ScrollBar.AsNeeded})
                Column {
                    id: document
                    width: scroll.width - 12
                    spacing: 8
                    component Selectable: TextArea {
                        width: document.width
                        textFormat: TextEdit.PlainText
                        color: runixControlStyle.text
                        selectionColor: activeAppearance.surfaces.selection
                        selectedTextColor: runixControlStyle.selectedText
                        background: Item {}
                        padding: 0
                        readOnly: true
                        selectByMouse: true
                        persistentSelection: true
                        wrapMode: TextEdit.WrapAnywhere
                        activeFocusOnTab: true
                        Keys.priority: Keys.AfterItem
                        Keys.onPressed: event => {
                            if (event.key === Qt.Key_Escape && !inputMethodComposing) {
                                root.closeDetails()
                                event.accepted = true
                            }
                        }
                        onActiveFocusChanged: if (activeFocus) root.revealDetail(y + cursorRectangle.y, cursorRectangle.height)
                        onCursorRectangleChanged: if (activeFocus)
                            root.revealDetail(y + cursorRectangle.y, cursorRectangle.height)
                    }
                    Selectable {
                        id: fullText
                        objectName: "notification-detail-message"
                        text: root.fullTextFor(root.expanded)
                        Accessible.name: "Notification message"
                        KeyNavigation.tab: metadataText
                        onTextChanged: { cursorPosition = 0; scroll.contentY = 0 }
                    }
                    Selectable {
                        id: metadataText
                        objectName: "notification-detail-metadata"
                        text: root.expanded ? root.expanded.metadata || "" : ""
                        color: runixControlStyle.secondary
                        Accessible.name: "Notification metadata"
                    }
                    Label {
                        width: parent.width
                        visible: !!root.expanded && !!root.expanded.missing
                        text: "This notification is no longer in history. The last available content is shown."
                        textFormat: Text.PlainText
                        wrapMode: Text.Wrap
                        color: runixControlStyle.secondary
                    }
                    Label {
                        width: parent.width
                        visible: !!root.expanded && !!root.expanded.action_unavailable
                        text: root.expanded ? root.expanded.action_unavailable || "" : ""
                        textFormat: Text.PlainText
                        wrapMode: Text.Wrap
                        color: runixControlStyle.secondary
                    }
                    Action {
                        id: technicalToggle
                        objectName: "notification-technical-toggle"
                        visible: !!root.expanded && !!root.expanded.technical
                        text: root.technicalExpanded ? "Hide technical details" : "Show technical details"
                        onClicked: root.technicalExpanded = !root.technicalExpanded
                        onLoaded: item.activeFocusChanged.connect(function() {
                            if (item.activeFocus) root.revealDetail(technicalToggle.y, technicalToggle.height)
                        })
                    }
                    Selectable {
                        id: technicalText
                        objectName: "notification-detail-technical"
                        visible: root.technicalExpanded && !!text
                        text: root.expanded ? root.expanded.technical || "" : ""
                        Accessible.name: "Technical details"
                    }
                }
            }
            Flow {
                Layout.fillWidth: true
                Layout.preferredHeight: childrenRect.height
                spacing: 6
                Repeater {
                    id: detailActions
                    model: root.contextActions
                    Action {
                        required property var modelData
                        property var captured: null
                        readonly property var descriptor: modelData
                        objectName: "notification-" + modelData.id
                        text: descriptor ? descriptor.label : ""
                        onClicked: root.dispatchAction(captured)
                        onLoaded: {
                            item.available = Qt.binding(() => !!descriptor && descriptor.enabled)
                            item.inputPending = Qt.binding(() => !!descriptor && !!descriptor.busy)
                            item.busy = Qt.binding(() => item.inputPending)
                            item.destructive = Qt.binding(function() { return !!descriptor && !!descriptor.destructive })
                            item.pressedChanged.connect(function() { if (item.pressed) captured = descriptor })
                            item.KeyNavigation.tab = modelData.id === "close" ? fullText : null
                            if (modelData.id === "close") fullText.KeyNavigation.backtab = item
                        }
                    }
                }
            }
        }
    }
}
