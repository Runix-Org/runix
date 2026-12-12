import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

Item {
    id: root
    property bool active: false
    property bool manageAllowed: true
    property bool inputAllowed: true
    property var pendingViewport: null
    property Item focusControl: queryField.item ? queryField.item.editor : null
    property var info: ({status: "loading", error: "", generation: 0, rows: []})
    property string query: ""
    onQueryChanged: {
        if (queryField.item && queryField.item.text !== query) queryField.item.text = query
        if (bridge.itemAt(0)) bridge.itemAt(0).send("query", {query: root.query})
        if (list.item) list.item.captureViewport()
        filterRows()
        if (root.active && list.item) Qt.callLater(() => list.item.restoreViewport(root.visibleRows.map(row => row.id)))
    }
    property string selectedId: ""
    property int selectedPosition: -1
    property var visibleRows: []
    property var captured: null
    signal groupOpened(string id, double generation)
    signal createRequested()
    signal editRequested(string id, double revision)
	signal groupsChanged(var ids)

    Repeater {
        id: bridge
        model: shortcutGroupsState
        delegate: Item {
            readonly property var snapshot: JSON.parse(model.snapshot)
            onSnapshotChanged: root.updateSnapshot(snapshot)
            function send(action, values) {
                model.command = JSON.stringify(Object.assign({action: action}, values || {}))
            }
        }
    }
    function refresh() { if (bridge.itemAt(0)) bridge.itemAt(0).send("refresh") }
    function deleteGroup(id, revision, source) {
        if (!root.active || !root.inputAllowed || info.status !== "ready"
                || id === "general" || !bridge.itemAt(0)) return false
        bridge.itemAt(0).send("delete", {group_id: id, group_revision: revision, source_instance: source})
        return true
    }
    function filterRows() {
        const rows = new Map((root.info.rows || []).map(row => [row.id, row]))
        root.visibleRows = root.info.query === root.query
            ? (root.info.matches || []).map(id => rows.get(id)).filter(row => !!row) : []
        if (!root.visibleRows.some(row => row.id === root.selectedId)) {
            root.selectedPosition = Math.max(0, Math.min(root.selectedPosition, root.visibleRows.length - 1))
            root.selectedId = root.visibleRows.length ? root.visibleRows[root.selectedPosition].id : ""
        } else root.selectedPosition = root.visibleRows.findIndex(row => row.id === root.selectedId)
    }
    function captureViewState() {
        return {query: query, selected_id: selectedId, selected_position: selectedPosition,
            viewport: list.item ? list.item.captureViewport() : pendingViewport}
    }
    function restoreViewState(state) {
        if (!state) return false
        query = state.query || ""
        selectedId = state.selected_id || ""
        selectedPosition = Number(state.selected_position || 0)
        filterRows()
        pendingViewport = state.viewport || null
        Qt.callLater(() => root.restoreViewport())
        return true
    }
    function restoreViewport() {
        if (!list.item) return
        if (pendingViewport) {
            list.item.viewportAnchor = pendingViewport
            pendingViewport = null
        }
        list.item.restoreViewport(visibleRows.map(row => row.id))
    }
    function updateSnapshot(value) {
        const oldIndex = Math.max(0, root.visibleRows.findIndex(row => row.id === root.selectedId))
        if (list.item) list.item.captureViewport()
        info = value
        if (info.status === "ready") groupsChanged((info.rows || []).map(row => row.id))
        selectedPosition = oldIndex
        filterRows()
		if (root.active && list.item) Qt.callLater(() => list.item.restoreViewport(root.visibleRows.map(row => row.id)))
    }
    function select(id, index) {
        selectedId = id
        selectedPosition = index
    }
    function captureTarget(id) {
        const row = visibleRows.find(value => value.id === id)
        return row ? {id: row.id, revision: row.revision, generation: info.generation} : null
    }
    function activate(target) {
        if (!root.active || !root.inputAllowed || info.status !== "ready"
                || !target || target.generation !== info.generation
                || !visibleRows.some(row => row.id === target.id && row.revision === target.revision)) return false
        root.select(target.id, root.visibleRows.findIndex(row => row.id === target.id))
        groupOpened(target.id, target.generation)
        return true
    }
    function openSelected() { return activate(captureTarget(selectedId)) }
    function create() {
        if (!root.active || !root.inputAllowed || !root.manageAllowed || info.status !== "ready") return false
		createRequested()
		return true
	}
    function edit() {
		const row = visibleRows.find(value => value.id === selectedId)
        if (!root.active || !root.inputAllowed || !root.manageAllowed || info.status !== "ready" || !row) return false
		editRequested(row.id, row.revision)
		return true
	}
    function inspect() {
        return {status: info.status, error: info.error, generation: info.generation, query: query,
            selected_id: selectedId, selected_position: selectedPosition,
            rows: visibleRows.map(row => ({id: row.id, name: row.name, icon: row.icon,
                member_count: row.member_count, revision: row.revision})),
			list: list.item ? list.item.inspect() : null}
    }
    onActiveChanged: if (active) refresh()
    ColumnLayout {
		anchors.fill: parent
		spacing: 0
		Loader {
		    id: queryField
		    Layout.fillWidth: true
		    sourceComponent: runixCollectionQueryComponent
		    onLoaded: {
		        item.editor.objectName = "groups-query"
                item.editor.Accessible.name = "Search shortcut groups"
		        item.placeholderText = "Search shortcut groups"
		        item.text = root.query
                item.inputAllowed = Qt.binding(() => root.active && root.inputAllowed)
		        item.queryEdited.connect(text => root.query = text)
		        item.moveRequested.connect(delta => list.item && list.item.move(delta))
                item.pageRequested.connect(delta => list.item && list.item.move(delta * 6))
		        item.primaryRequested.connect(() => root.openSelected())
		    }
		}
		Item {
		    Layout.fillWidth: true
		    Layout.fillHeight: true
		    Loader {
		        id: list
		        anchors.fill: parent
		        visible: root.info.status === "ready" && root.visibleRows.length > 0
		        sourceComponent: runixCollectionListComponent
		        onLoaded: {
		            item.objectName = "groups-list"
		            item.sourceModel = Qt.binding(() => root.visibleRows)
		            item.rowKeys = Qt.binding(() => root.visibleRows.map(row => row.id))
		            item.selectedKey = Qt.binding(() => root.selectedId)
		            item.selectedIndex = Qt.binding(() => root.visibleRows.findIndex(row => row.id === root.selectedId))
                    item.inputAllowed = Qt.binding(() => root.active && root.inputAllowed)
		            item.mapRow = function(row) {
		                row = row.modelData || row
		                return {key: row.id, title: row.name, secondaryText: row.member_count === 1
		                    ? "1 shortcut" : row.member_count + " shortcuts",
		                    iconSource: row.icon_source || "", presentationEnabled: true}
		            }
		            item.captureTarget = id => root.captureTarget(id)
		            item.activateTarget = target => root.activate(target)
		            item.moveTarget = function(delta) {
		                const index = Math.max(0, Math.min(root.visibleRows.length - 1,
	                    root.visibleRows.findIndex(row => row.id === root.selectedId) + delta))
		                if (root.visibleRows.length) root.select(root.visibleRows[index].id, index)
		                return true
		            }
		            item.primaryRequested.connect(() => root.openSelected())
                    Qt.callLater(() => root.restoreViewport())
		        }
		    }
		    Loader {
		        anchors.fill: parent
                Loader {
                    id: groupsDelay
                    active: root.info.status === "loading"
                    sourceComponent: runixControlStyle.progressDelay
                }
                active: (!!groupsDelay.item && groupsDelay.item.elapsed) || root.info.status === "error"
		            || root.info.status === "ready" && !root.visibleRows.length
		        sourceComponent: runixEmptyStateComponent
		        onLoaded: {
		            item.title = Qt.binding(() => root.info.status === "loading" ? "Loading shortcut groups"
		                : root.info.status === "error" ? "Could not load shortcut groups"
		                : root.query.length ? "No matching groups" : "No shortcut groups")
		            item.description = Qt.binding(() => root.info.status === "error" ? root.info.error
		                : root.info.status === "loading" ? "Please wait while groups load."
		                : root.query.length ? "Try a different search."
		                : "Create a group to organize shortcuts.")
		            item.kind = Qt.binding(() => root.info.status === "loading" ? "loading"
		                : root.info.status === "error" ? "error" : "no-results")
                    item.actionText = Qt.binding(() => root.info.status === "ready" && root.manageAllowed
                        ? "Create group" : "")
                    item.actionRequested.connect(() => root.create())
		        }
		    }
		}
	}
}
