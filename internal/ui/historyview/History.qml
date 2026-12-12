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
    readonly property bool activationPending: pendingIntent || (!!searchField && searchField.text !== acceptedQuery)
        || (!!severityFilter && severityFilter.currentText !== acceptedFilter) || filter !== acceptedFilter
    readonly property bool actionsAllowed: interactionActive && inputAllowed && !busy && !loading && !activationPending
    readonly property var info: ({entries: entries, total_count: totalCount, unread_count: unreadCount,
        selected_id: selectedID, query: query, filter: filter, loading: loading, busy: busy,
        pending: activationPending, error: warning, unavailable: !available, action_revision: actionRevision, context_actions: contextActions})
    readonly property var searchField: queryLoader.item ? queryLoader.item.editor : null
    readonly property var severityFilter: filterLoader.item
    readonly property var listControl: listLoader.item

    readonly property var contextActions: [
        {id:"details", role:"primary", label:"Show Details", semantic:"details", enabled:!!selectedEntry && actionsAllowed, context:selectedID, revision:actionRevision},
        {id:"copy-message", label:"Copy Message", semantic:"copy", enabled:!!selectedEntry && actionsAllowed, context:selectedID, revision:actionRevision},
        {id:"copy-details", label:"Copy Details", semantic:"copy", enabled:!!selectedEntry && actionsAllowed, context:selectedID, revision:actionRevision},
        {id:"read", label:"Mark as Read", semantic:"read", enabled:!!selectedEntry && !selectedEntry.read && actionsAllowed, context:selectedID, revision:actionRevision},
        {id:"read-all", label:"Mark All as Read", semantic:"read", group:"Collection", enabled:unreadCount > 0 && actionsAllowed, context:0, revision:actionRevision},
        {id:"delete", label:"Delete Notification…", semantic:"delete", destructive:true, group:"Maintenance", enabled:!!selectedEntry && actionsAllowed, context:selectedID, revision:actionRevision},
        {id:"clear", label:"Clear Notifications History…", semantic:"delete", destructive:true, group:"Collection", enabled:totalCount > 0 && actionsAllowed, context:0, revision:actionRevision}
    ]
    signal detailsRequested(var entry, var control)
    property var entries: []
    property int totalCount: 0
    property int unreadCount: 0
    property string query: ""
    property string filter: "All"
    property string acceptedQuery: ""
    property string acceptedFilter: "All"
    property bool pendingIntent: false
    property double selectedID: 0
    property bool loading: true
    property bool available: false
    property bool busy: false
    property string warning: ""
    property var focusTarget: searchField
    readonly property var focusControl: focusTarget || searchField
    readonly property var selectedEntry: entries.find(entry => entry.id === selectedID) || null
    function captureViewState() {
        const list = listLoader.item
        return {selected: selectedID, index: list ? list.selectedIndex : -1,
            anchor: list ? list.captureViewport() : null}
    }
    function restoreViewState(state, reset) {
        const list = listLoader.item
        if (!state || !list) return
        if (reset) selectedID = entries.length ? entries[0].id : 0
        else {
            const selected = entries.findIndex(entry => entry.id === state.selected)
            const nearest = selected >= 0 ? selected : Math.min(Math.max(0, state.index), entries.length - 1)
            selectedID = nearest >= 0 ? entries[nearest].id : 0
        }
        if (!interactionActive) return
        if (reset || !entries.length) list.beginning()
        else {
            list.viewportAnchor = state.anchor
            list.restoreViewport()
        }
    }
    function editQuery(value) {
        if (value === query) return
        query = value
        pendingIntent = true
        surfaceRevision++
        send("query", null, value)
    }
    function editFilter(value) {
        if (value === filter) return
        filter = value
        if (filterLoader.item && filterLoader.item.currentText !== value)
            filterLoader.item.currentIndex = filterLoader.item.model.indexOf(value)
        pendingIntent = true
        surfaceRevision++
        send("filter", null, value)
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
    function captureTarget(key) {
        if (!actionsAllowed || activationPending) return null
        const entry = entries.find(item => String(item.id) === key)
        return entry ? {id: key, revision: actionRevision} : null
    }
    function activateTarget(captured) {
        if (!captured || captured.revision !== actionRevision || !actionsAllowed || activationPending) return false
        const entry = entries.find(item => String(item.id) === captured.id)
        if (!entry) return false
        selectedID = entry.id
        return openSelected()
    }
    function inspect() {
        function bounds(item) {
            if (!item) return null
            const point = item.mapToItem(root, 0, 0)
            return {x:point.x, y:point.y, width:item.width, height:item.height, visible:item.visible, focused:item.activeFocus}
        }
        const list = listLoader.item
        const selected = list && list.selectedIndex >= 0 ? list.view.itemAtIndex(list.selectedIndex) : null
        const summary = Object.assign({}, info, {entry_count: entries.length})
        delete summary.entries
        return Object.assign(summary, {query_control:bounds(searchField), filter_control:bounds(severityFilter),
            list_control:bounds(list ? list.view : null),
            selected_control:bounds(selected ? selected.rowPresentation : null),
            collection:list ? list.inspect() : null,
            empty_state:emptyStateLoader.visible && emptyStateLoader.item ? emptyStateLoader.item.inspect() : null})
    }
    function openSelected() { return actionHost ? actionHost.invokeRole("primary") : dispatchAction("details") }
    function moveSelection(offset) {
        if (!actionsAllowed || !entries.length) return false
        const current = entries.findIndex(entry => entry.id === selectedID)
        const next = Math.max(0, Math.min(entries.length - 1, (current < 0 ? 0 : current) + offset))
        selectedID = entries[next].id
        if (offset !== 0) Qt.callLater(() => listLoader.item && listLoader.item.revealSelection())
        return true
    }
    onInteractionActiveChanged: send("active", null, interactionActive)
    onInputAllowedChanged: send("input", null, inputAllowed)
    onSelectedIDChanged: surfaceRevision++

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
                const viewport = root.captureViewState()
                const reset = !snapshotData.loading &&
                    (root.acceptedQuery !== snapshotData.query || root.acceptedFilter !== snapshotData.filter)
                root.loading = !!snapshotData.loading
                root.pendingIntent = !!snapshotData.loading || snapshotData.query !== root.query
                    || snapshotData.filter !== root.filter
                root.totalCount = snapshotData.total_count || 0
                root.unreadCount = snapshotData.unread_count || 0
                root.available = !!snapshotData.available
                root.busy = !!snapshotData.busy
                root.warning = snapshotData.warning || ""
                root.serviceRevision = snapshotData.revision || 0
                if (!snapshotData.loading) {
                    root.entries = snapshotData.entries || []
                    root.acceptedQuery = snapshotData.query || ""
                    root.acceptedFilter = snapshotData.filter || "All"
                    const revision = root.actionRevision
                    Qt.callLater(function() {
                        if (root.actionRevision === revision) root.restoreViewState(viewport, reset)
                    })
                }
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
        ColumnLayout {
            Layout.fillWidth: true
            Loader {
                id: queryLoader
                Layout.fillWidth: true
                sourceComponent: runixCollectionQueryComponent
                onLoaded: {
                    item.editor.objectName = "notification-history-query"
                    item.editor.Accessible.name = "Search history"
                    item.text = Qt.binding(() => root.query)
                    item.placeholderText = "Search history"
                    item.inputAllowed = Qt.binding(() => root.interactionActive && root.inputAllowed && !root.busy)
                    item.queryEdited.connect(value => root.editQuery(value))
                    item.moveRequested.connect(delta => listLoader.item && listLoader.item.move(delta))
                    item.pageRequested.connect(delta => listLoader.item && listLoader.item.move(delta * 6))
                    item.primaryRequested.connect(() => root.openSelected())
                    item.editor.activeFocusChanged.connect(function() {
                        if (item.editor.activeFocus) root.focusTarget = item.editor
                    })
                }
            }
            Loader {
                id: filterLoader
                Layout.leftMargin: runixControlStyle.contentInset
                Layout.rightMargin: runixControlStyle.contentInset
                sourceComponent: runixComboBoxComponent
                onLoaded: {
                    item.objectName = "notification-history-filter"
                    item.model = ["All", "Errors", "Warnings", "Success", "Info"]
                    item.currentTextChanged.connect(function() { root.editFilter(item.currentText) })
                    item.activeFocusChanged.connect(function() { if (item.activeFocus) root.focusTarget = item })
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
            Loader {
                id: listLoader
                anchors.fill: parent
                sourceComponent: runixCollectionListComponent
                onLoaded: {
                    item.view.objectName = "notification-history-list"
                    item.sourceModel = Qt.binding(() => root.entries)
                    item.rowKeys = Qt.binding(() => root.entries.map(entry => String(entry.id)))
                    item.selectedKey = Qt.binding(() => root.selectedEntry ? String(root.selectedID) : "")
                    item.selectedIndex = Qt.binding(() => root.entries.findIndex(entry => entry.id === root.selectedID))
                    item.selectionVisible = Qt.binding(() => !!root.selectedEntry)
                    item.inputAllowed = Qt.binding(() => root.actionsAllowed && !root.activationPending)
                    item.validityToken = Qt.binding(() => root.actionRevision + ":"
                        + (root.searchField ? root.searchField.text : root.query) + ":"
                        + (root.severityFilter ? root.severityFilter.currentText : root.filter) + ":"
                        + root.activationPending)
                    item.sectionLabels = Qt.binding(() => root.entries.map((entry, index) =>
                        index === 0 || root.entries[index - 1].day !== entry.day ? entry.day : ""))
                    item.captureTarget = key => root.captureTarget(key)
                    item.keyRouter = (event, editor) => queryLoader.item
                        ? queryLoader.item.routeKey(event, editor || queryLoader.item.editor) : false
                    item.activateTarget = captured => root.activateTarget(captured)
                    item.moveTarget = delta => root.moveSelection(delta)
                    item.primaryRequested.connect(() => root.openSelected())
                    item.mapRow = function(source, index) {
                        const entry = source.modelData
                        const icons = {success:"circle-check", warning:"triangle-alert", error:"circle-x",
                            progress:"loader-circle", info:"info"}
                        const accessories = []
                        if (entry.repeated) accessories.push({kind:"text", text:entry.count_text + " times",
                            accessibleText:entry.count_text + " times"})
                        if (entry.source) accessories.push({kind:"text", text:entry.source,
                            accessibleText:"Source: " + entry.source})
                        return {key:String(entry.id), title:entry.title || entry.message || "",
                            secondaryText:entry.local_time || "", iconSource:"runix-icon:" + (icons[entry.icon] || "info"),
                            iconTone:entry.severity || "info", markerText:entry.read ? "" : "Unread",
                            accessories:accessories}
                    }
                }
            }
            Loader {
                id: emptyStateLoader
                anchors.fill: parent
                visible: !root.entries.length && (!root.loading || !!historyDelay.item && historyDelay.item.elapsed)
                Loader {
                    id: historyDelay
                    active: root.loading && !root.entries.length
                    sourceComponent: runixControlStyle.progressDelay
                }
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
    }
}
