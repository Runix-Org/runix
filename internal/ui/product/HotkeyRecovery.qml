import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

Item {
    id: screen
    property var owner: null
    property var info: ({})
    property bool inputAllowed: false
    property string instanceID: ""
    onInstanceIDChanged: {
        queryText = ""
        if (owner) owner.queryRecovery(queryText)
        selectedKey = filteredRows.length ? String(filteredRows[0].id) : ""
        if (list.item) list.item.beginning()
    }
    property string selectedKey: ""
    property string queryText: ""
    onQueryTextChanged: if (owner) owner.queryRecovery(queryText)
    readonly property var rows: (info.recovery_rows || []).filter(row => !!row && !!row.id)
    readonly property var filteredRows: {
        if (!queryText.trim().length) return rows
        if (info.recovery_query !== queryText) return []
        const byID = new Map(rows.map(row => [String(row.id), row]))
        return (info.recovery_matches || []).map(id => byID.get(id)).filter(row => !!row)
    }
    readonly property var rowKeys: rows.map(row => String(row.id))
    readonly property var filteredKeys: filteredRows.map(row => String(row.id))
    readonly property int selectedIndex: filteredKeys.indexOf(selectedKey)
    readonly property var selectedRow: rows.find(row => String(row.id) === selectedKey) || null
    readonly property Item focusControl: query.item ? query.item.editor : list.item
    signal selectionChanged(string id)

    function canRetry(row) { return !!row && !!row.can_retry }
    function updateSelection() {
        if (filteredKeys.indexOf(selectedKey) < 0) selectedKey = filteredRows.length ? filteredKeys[0] : ""
    }
    onFilteredKeysChanged: updateSelection()
    onSelectedKeyChanged: if (detail.item) detail.item.scrollTo(0)

    function captureViewState() {
        return {query: queryText, selected: selectedKey, index: selectedIndex,
            anchor: list.item ? list.item.captureViewport() : null,
            detailScrollY: detail.item ? detail.item.scrollView.contentY : 0}
    }
    function restoreViewState(saved) {
        if (!saved) return
        queryText = String(saved.query || "")
        selectedKey = filteredKeys.indexOf(saved.selected) >= 0 ? saved.selected
            : filteredRows.length ? filteredKeys[Math.max(0, Math.min(saved.index, filteredRows.length - 1))] : ""
        if (list.item) {
            list.item.selectedKey = selectedKey
            list.item.viewportAnchor = saved.anchor
            list.item.restoreViewport(filteredKeys)
        }
        if (query.item && query.item.editor) query.item.editor.forceActiveFocus(Qt.OtherFocusReason)
        Qt.callLater(function() { if (detail.item) detail.item.scrollTo(saved.detailScrollY || 0) })
    }
    function rowFor(capture) {
        return capture ? rows.find(row => String(row.id) === String(capture.id)
            && Number(row.source_generation || 0) === Number(capture.source_generation || 0)) || null : null
    }
    function captureTarget(id) {
        const row = filteredRows.find(value => String(value.id) === String(id))
        return row ? {id: String(row.id), source_generation: Number(row.source_generation || 0)} : null
    }
    function select(id) {
        if (filteredKeys.indexOf(String(id)) < 0) return false
        selectedKey = String(id)
        selectionChanged(selectedKey)
        if (list.item) {
            list.item.selectedKey = selectedKey
            list.item.selectedIndex = selectedIndex
            list.item.revealSelection(selectedIndex)
        }
        return true
    }
    function move(delta) {
        if (!filteredRows.length) return false
        const next = Math.max(0, Math.min(filteredRows.length - 1,
            (selectedIndex < 0 ? 0 : selectedIndex) + delta))
        return select(filteredKeys[next])
    }
    function activate(capture) {
        const row = rowFor(capture)
        return row ? select(row.id) : false
    }
    function inspect() {
        return {row_count: rows.length, row_ids: rowKeys.slice(), visible_row_ids: filteredKeys.slice(),
            selected: selectedKey, selected_index: selectedIndex,
            selected_title: selectedRow ? String(selectedRow.title || "") : "",
            selected_label: selectedRow ? String(selectedRow.label || "") : "",
            selected_reason: selectedRow ? String(selectedRow.reason || "") : "",
            selected_state: selectedRow ? String(selectedRow.state || "") : "",
            selected_skipped: !!(selectedRow && selectedRow.skipped),
            collection: list.item ? list.item.inspect() : null,
            detail: {width: detail.width, height: detail.height,
                content_y: detail.item ? detail.item.scrollView.contentY : 0,
                content_height: detail.item ? detail.item.scrollView.contentHeight : 0}}
    }

    ColumnLayout {
        anchors.fill: parent
        spacing: runixControlStyle.spacing
        Loader {
            id: query
            Layout.fillWidth: true
            sourceComponent: runixCollectionQueryComponent
            onLoaded: {
                item.editor.objectName = "recovery-query"
                item.editor.Accessible.name = "Search shortcuts with registration problems"
                item.placeholderText = "Search shortcuts with registration problems"
                item.inputAllowed = Qt.binding(() => screen.inputAllowed)
                item.pageRequested.connect(delta => screen.move(delta * 6))
                item.text = Qt.binding(() => screen.queryText)
                item.queryEdited.connect(text => { screen.queryText = text })
                item.moveRequested.connect(screen.move)
                item.primaryRequested.connect(function() {
                    if (screen.canRetry(screen.selectedRow)) screen.owner.retryRecovery(screen.selectedRow)
                })
            }
        }
        Label {
            Layout.fillWidth: true
            visible: screen.rows.length > 0
            text: "Choose a shortcut to review its saved hotkey and the reason it is unavailable."
            textFormat: Text.PlainText
            color: runixControlStyle.secondary
            wrapMode: Text.Wrap
        }
        Label {
            Layout.fillWidth: true
            Layout.fillHeight: true
            visible: screen.rows.length === 0
            text: screen.info.repair_required
                ? "Saved shortcut assignments could not be read. They have not been changed."
                : "No shortcuts need recovery."
            textFormat: Text.PlainText
            color: runixControlStyle.secondary
            wrapMode: Text.Wrap
            horizontalAlignment: Text.AlignHCenter
            verticalAlignment: Text.AlignVCenter
        }
        Label {
            Layout.fillWidth: true
            visible: screen.rows.length === 0 && !!screen.info.repair_required && !!screen.info.error
            text: String(screen.info.error || "")
            textFormat: Text.PlainText
            color: runixControlStyle.text
            wrapMode: Text.Wrap
        }
        RowLayout {
            visible: screen.rows.length > 0
            Layout.fillWidth: true
            Layout.fillHeight: true
            spacing: runixControlStyle.spacing
            Loader {
                id: list
                Layout.fillWidth: true
                Layout.fillHeight: true
                Layout.preferredWidth: screen.width * 0.45
                Layout.minimumWidth: 0
                sourceComponent: runixCollectionListComponent
                onLoaded: {
                    item.view.objectName = "recovery-list"
                    item.sourceModel = Qt.binding(() => screen.filteredRows)
                    item.rowKeys = Qt.binding(() => screen.filteredKeys)
                    item.selectedKey = Qt.binding(() => screen.selectedKey)
                    item.selectedIndex = Qt.binding(() => screen.selectedIndex)
                    item.inputAllowed = Qt.binding(() => screen.inputAllowed)
                    item.validityToken = Qt.binding(() => JSON.stringify(screen.filteredKeys))
                    item.mapRow = function(row) {
                        return {key: String(row.id || ""), title: String(row.title || "Shortcut"),
                            secondaryText: String(row.reason || "Registration failed"), iconSource: "runix-icon:link",
                            iconTone: row.skipped ? "warning" : "error",
                            accessories: [{kind: "text", text: String(row.label || "No hotkey assigned"),
                                accessibleText: String(row.label || "No hotkey assigned")} ]}
                    }
                    item.captureTarget = screen.captureTarget
                    item.activateTarget = screen.activate
                    item.moveTarget = screen.move
                    item.primaryRequested.connect(function() {
                        if (screen.canRetry(screen.selectedRow)) screen.owner.retryRecovery(screen.selectedRow)
                    })
                    item.forceActiveFocus()
                }
            }
            Rectangle {
                Layout.fillHeight: true
                width: 1
                color: runixControlStyle.separator
            }
            Loader {
                id: detail
                Layout.fillWidth: true
                Layout.fillHeight: true
                Layout.preferredWidth: screen.width * 0.55
                Layout.minimumWidth: 0
                visible: !!screen.selectedRow
                sourceComponent: runixDetailViewComponent
                onLoaded: {
                    item.contentInset = runixControlStyle.spacing
                    item.focusControl.objectName = "recovery-detail"
                    const content = item.contentItem
                    const header = runixDetailHeaderComponent.createObject(content)
                    header.width = Qt.binding(() => content.width)
                    header.title = Qt.binding(() => screen.selectedRow ? String(screen.selectedRow.title || "Shortcut") : "")
                    const chord = runixDetailTextComponent.createObject(content, {label: "Saved hotkey"})
                    chord.width = Qt.binding(() => content.width)
                    chord.text = Qt.binding(() => screen.selectedRow ? String(screen.selectedRow.label || "Not set") : "")
                    const reason = runixDetailTextComponent.createObject(content)
                    reason.width = Qt.binding(() => content.width)
                    reason.label = Qt.binding(() => screen.selectedRow && screen.selectedRow.skipped
                        ? "Skipped for this session" : "Registration problem")
                    reason.text = Qt.binding(() => screen.selectedRow ? String(screen.selectedRow.reason || "") : "")
                    const access = runixDetailTextComponent.createObject(content)
                    access.width = Qt.binding(() => content.width)
                    access.text = Qt.binding(() => screen.selectedRow && screen.selectedRow.target
                        && screen.selectedRow.target.action === "toggle"
                        ? "If the launcher hotkey fails, use the application menu or runix control show." : "")
                }
            }
        }
    }
}
