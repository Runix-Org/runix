import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

FocusScope {
    id: root
    property bool interactionActive: false
    property bool inputAllowed: false
    property var actionHost: null
    property int serviceRevision: 0
    property int surfaceRevision: 0
    readonly property string actionRevision: serviceRevision + ":" + surfaceRevision
    readonly property bool actionsAllowed: interactionActive && inputAllowed && !busy && !loading
    readonly property var info: ({entries: entries, total_count: totalCount, unread_count: unreadCount,
        selected_id: selectedID, query: query, filter: filter, loading: loading, busy: busy,
        error: warning, unavailable: !available, action_revision: actionRevision, context_actions: contextActions})
    readonly property var focusControl: focusTarget
    readonly property var searchField: searchLoader.item
    readonly property var severityFilter: filterLoader.item
    readonly property var contextActions: [
        {id:"details", role:"primary", label:"Show Details", enabled:!!selectedEntry && actionsAllowed, context:selectedID, revision:actionRevision},
        {id:"copy-message", label:"Copy Message", enabled:!!selectedEntry && actionsAllowed, context:selectedID, revision:actionRevision},
        {id:"copy-details", label:"Copy Details", enabled:!!selectedEntry && actionsAllowed, context:selectedID, revision:actionRevision},
        {id:"read", label:"Mark as Read", enabled:!!selectedEntry && !selectedEntry.read && actionsAllowed, context:selectedID, revision:actionRevision},
        {id:"read-all", label:"Mark All as Read", enabled:unreadCount > 0 && actionsAllowed, context:0, revision:actionRevision},
        {id:"delete", label:"Delete Notification", enabled:!!selectedEntry && actionsAllowed, context:selectedID, revision:actionRevision},
        {id:"clear", label:"Clear Notifications History", enabled:totalCount > 0 && actionsAllowed, context:0, revision:actionRevision}
    ]
    signal detailsRequested(var entry, var control)
    property var entries: []
    property int totalCount: 0
    property int unreadCount: 0
    property string query: ""
    property string filter: "All"
    property double selectedID: 0
    property bool loading: true
    property bool available: false
    property bool busy: false
    property string warning: ""
    property var focusTarget: searchField
    readonly property var selectedEntry: entries.find(entry => entry.id === selectedID) || null
    function captureViewState() {
        const index = list.indexAt(0, list.contentY)
        const row = index >= 0 ? list.itemAtIndex(index) : null
        return {selected: selectedID, index: list.currentIndex,
            anchor: index >= 0 && index < entries.length ? entries[index].id : 0,
            anchorIndex: index, offset: row ? list.contentY - row.y : 0}
    }
    function restoreViewState(state) {
        if (!state || !interactionActive) return
        const selected = entries.findIndex(entry => entry.id === state.selected)
        const nearest = selected >= 0 ? selected : Math.min(Math.max(0, state.index), entries.length - 1)
        selectedID = nearest >= 0 ? entries[nearest].id : 0
        const anchor = entries.findIndex(entry => entry.id === state.anchor)
        const index = anchor >= 0 ? anchor : Math.min(Math.max(0, state.anchorIndex), entries.length - 1)
        if (index < 0) return
        list.positionViewAtIndex(index, ListView.Beginning)
        list.forceLayout()
        const row = list.itemAtIndex(index)
        if (row) list.contentY = Math.max(list.originY, Math.min(row.y + state.offset,
            list.originY + Math.max(0, list.contentHeight - list.height)))
    }

    function send(op, entry, value) {
        const item = bridge.itemAt(0)
        if (item) item.send(op, entry ? entry.id : 0, serviceRevision, value)
    }
    function captureAction(id) {
        const action = contextActions.find(item => item.id === id)
        return action ? Object.assign({}, action) : null
    }
    function dispatchCaptured(captured) {
        if (!captured || captured.revision !== actionRevision || !actionsAllowed) return false
        const action = contextActions.find(item => item.id === captured.id)
        if (!action || !action.enabled || action.context !== captured.context) return false
        const entry = captured.context ? entries.find(item => item.id === captured.context) : null
        if (["details", "copy-message", "copy-details", "read", "delete"].includes(captured.id) && !entry) return false
        if (captured.id === "details") detailsRequested(entry, focusControl)
        else send(captured.id, entry)
        return true
    }
    function dispatchAction(id) { return dispatchCaptured(captureAction(id)) }
    function inspect() {
        function bounds(item) {
            if (!item) return null
            const point = item.mapToItem(root, 0, 0)
            return {x:point.x, y:point.y, width:item.width, height:item.height, visible:item.visible, focused:item.activeFocus}
        }
        return Object.assign({}, info, {query_control:bounds(searchField), filter_control:bounds(severityFilter),
            list_control:bounds(list), selected_control:bounds(list.currentItem),
            empty_state:emptyStateLoader.visible && emptyStateLoader.item ? emptyStateLoader.item.inspect() : null})
    }
    function openSelected() { return actionHost ? actionHost.invokeRole("primary") : dispatchAction("details") }
    function handleEnter(event) {
        if (actionHost) { actionHost.handleKey(event); return }
        if ((event.modifiers & ~Qt.KeypadModifier) !== Qt.NoModifier) { event.accepted = false; return }
        if (!event.isAutoRepeat) openSelected()
        event.accepted = true
    }
    function moveSelection(offset) {
        if (!actionsAllowed || !entries.length) return
        const current = entries.findIndex(entry => entry.id === selectedID)
        const next = Math.max(0, Math.min(entries.length - 1, current + offset))
        selectedID = entries[next].id
        list.positionViewAtIndex(next, ListView.Contain)
    }
    onInteractionActiveChanged: send("active", null, interactionActive)
    onInputAllowedChanged: send("input", null, inputAllowed)
    onSelectedIDChanged: surfaceRevision++
    onEntriesChanged: {
        if (!entries.some(entry => entry.id === selectedID)) {
            const next = Math.max(0, Math.min(list.currentIndex, entries.length - 1))
            selectedID = entries.length ? entries[next].id : 0
        }
    }

    Repeater {
        id: bridge
        model: historyState
        delegate: Item {
            readonly property var snapshotData: JSON.parse(model.snapshot)
            function send(op, id, revision, value) {
                model.command = JSON.stringify({op:op, id:id, revision:revision,
                    value:typeof value === "string" ? value : undefined,
                    bool:typeof value === "boolean" ? value : undefined})
            }
            function apply() {
                root.loading = !!snapshotData.loading
                root.entries = snapshotData.entries || []
                root.totalCount = snapshotData.total_count || 0
                root.unreadCount = snapshotData.unread_count || 0
                root.available = !!snapshotData.available
                root.busy = !!snapshotData.busy
                root.warning = snapshotData.warning || ""
                root.serviceRevision = snapshotData.revision || 0
            }
            onSnapshotDataChanged: apply()
            Component.onCompleted: {
                apply()
                send("active", 0, root.serviceRevision, root.interactionActive)
                send("input", 0, root.serviceRevision, root.inputAllowed)
            }
        }
    }
    ColumnLayout {
        anchors.fill: parent
        spacing: 8
        RowLayout {
            Layout.fillWidth: true
            Loader {
                id: searchLoader
                Layout.fillWidth: true
                sourceComponent: runixTextFieldComponent
                onLoaded: {
                    item.objectName = "notification-history-query"
                    item.search = true
                    item.placeholderText = "Search history"
                    item.textChanged.connect(function() {
                        root.query = item.text
                        root.surfaceRevision++
                        root.send("query", null, item.text)
                    })
                    item.activeFocusChanged.connect(function() { if (item.activeFocus) root.focusTarget = item })
                    item.Keys.returnPressed.connect(handleEnter)
                    item.Keys.enterPressed.connect(handleEnter)
                }
            }
            Loader {
                id: filterLoader
                sourceComponent: runixComboBoxComponent
                onLoaded: {
                    item.objectName = "notification-history-filter"
                    item.model = ["All", "Errors", "Warnings", "Success", "Info"]
                    item.currentTextChanged.connect(function() {
                        root.filter = item.currentText
                        root.surfaceRevision++
                        root.send("filter", null, item.currentText)
                    })
                }
            }
        }
        Label {
            Layout.fillWidth: true
            visible: root.warning !== "" && (root.available || root.totalCount > 0)
            text: root.warning
            textFormat: Text.PlainText
            color: runixControlStyle.secondary
            wrapMode: Text.Wrap
        }
        Item {
            Layout.fillWidth: true
            Layout.fillHeight: true
            ListView {
                id: list
                objectName: "notification-history-list"
                anchors.fill: parent
                visible: root.entries.length > 0
                clip: true
                boundsBehavior: Flickable.StopAtBounds
                ScrollBar.vertical: runixScrollBarComponent.createObject(null)
                model: root.entries
                currentIndex: root.entries.findIndex(entry => entry.id === root.selectedID)
                delegate: Item {
                    id: entryRow
                    required property var modelData
                    required property int index
                    readonly property bool startsDay: index === 0 || root.entries[index - 1].day !== modelData.day
                    width: list.width
                    height: (startsDay ? 26 : 0) + 58
                    Label {
                        anchors.top: parent.top
                        width: parent.width
                        height: entryRow.startsDay ? 26 : 0
                        visible: entryRow.startsDay
                        text: entryRow.modelData.day
                        color: runixControlStyle.secondary
                        font.bold: true
                        verticalAlignment: Text.AlignVCenter
                    }
                    ItemDelegate {
                        id: rowDelegate
                        anchors.bottom: parent.bottom
                        width: parent.width
                        height: 58
                        padding: 8
                        focusPolicy: Qt.NoFocus
                        hoverEnabled: true
                        enabled: root.actionsAllowed
                        highlighted: entryRow.modelData.id === root.selectedID
                        Accessible.name: entryRow.modelData.title || entryRow.modelData.message
                        onClicked: { root.selectedID = entryRow.modelData.id; root.focusTarget = list; list.forceActiveFocus() }
                        onDoubleClicked: root.openSelected()
                        background: Rectangle {
                            color: rowDelegate.highlighted ? activeAppearance.surfaces.selected : runixControlStyle.wash(rowDelegate)
                        }
                        contentItem: RowLayout {
                            spacing: 8
                            Loader {
                                Layout.preferredWidth: 24
                                Layout.preferredHeight: 16
                                sourceComponent: runixIconComponent
                                onLoaded: {
                                    item.name = Qt.binding(function() {
                                        return ({success: "circle-check", warning: "triangle-alert", error: "circle-x",
                                            progress: "loader-circle"})[entryRow.modelData.icon] || "info"
                                    })
                                    item.color = Qt.binding(function() {
                                        return entryRow.modelData.severity === "progress" ? runixControlStyle.loader
                                            : runixControlStyle.hueIcon(({success: "green", warning: "yellow",
                                                error: "red"})[entryRow.modelData.severity] || "blue")
                                    })
                                }
                            }
                            Item {
                                visible: !entryRow.modelData.read
                                Layout.preferredWidth: 8
                                Layout.preferredHeight: 10
                                Rectangle {
                                    anchors.centerIn: parent
                                    width: 6
                                    height: 6
                                    radius: 3
                                    color: activeAppearance.foregrounds["selection-marker"]
                                }
                                Accessible.name: "Unread"
                            }
                            ColumnLayout {
                                Layout.fillWidth: true
                                spacing: 3
                                Label {
                                    Layout.fillWidth: true
                                    text: entryRow.modelData.title || entryRow.modelData.message
                                    textFormat: Text.PlainText
                                    elide: Text.ElideRight
                                    color: runixControlStyle.text
                                }
                                Label {
                                    Layout.fillWidth: true
                                    text: entryRow.modelData.source + " · " + entryRow.modelData.local_time
                                        + (entryRow.modelData.count > 1 ? " · "
                                            + entryRow.modelData.count_text + " times" : "")
                                    textFormat: Text.PlainText
                                    elide: Text.ElideRight
                                    color: runixControlStyle.secondary
                                    font.pixelSize: 12
                                }
                            }
                        }
                    }
                }
                Keys.onReturnPressed: event => root.handleEnter(event)
                Keys.onEnterPressed: event => root.handleEnter(event)
                Keys.onUpPressed: root.moveSelection(-1)
                Keys.onDownPressed: root.moveSelection(1)
            }
            Loader {
                id: emptyStateLoader
                anchors.fill: parent
                visible: !root.entries.length
                sourceComponent: runixEmptyStateComponent
                onLoaded: {
                    item.kind = Qt.binding(function() {
                        return root.loading ? "loading" : root.totalCount > 0 ? "no-results"
                            : !root.available ? "error" : "empty"
                    })
                    item.title = Qt.binding(function() {
                        return root.loading ? "Loading notifications history…"
                            : root.totalCount > 0 ? "No matching notifications"
                            : !root.available ? "Notifications history is not available" : "No notifications yet"
                    })
                    item.description = Qt.binding(function() {
                        return root.loading ? "Please wait."
                            : root.totalCount > 0 ? "Try a different search or filter."
                            : !root.available ? "New notifications from this session will appear here."
                            : "Saved notifications will appear here."
                    })
                }
            }
        }
        Shortcut {
            sequence: "Up"
            context: Qt.WindowShortcut
            enabled: root.actionsAllowed && !!root.searchField && root.searchField.activeFocus
            onActivated: root.moveSelection(-1)
        }
        Shortcut {
            sequence: "Down"
            context: Qt.WindowShortcut
            enabled: root.actionsAllowed && !!root.searchField && root.searchField.activeFocus
            onActivated: root.moveSelection(1)
        }
    }
}
