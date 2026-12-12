import QtQuick
import QtQuick.Controls

FocusScope {
    id: root
    property var keyRouter: null
    property var state: null
    readonly property var info: state ? JSON.parse(state.snapshot)
        : ({loading: true, selected_index: -1, query_revision: 0, rows_revision: 0, reveal_revision: 0})
    property int iconSize: runixControlStyle.resultIconSize
    readonly property int rowHeight: collection.item ? collection.item.rowHeight : Math.max(44, iconSize + 12)
    property int delegateCount: collection.item ? collection.item.delegateCount : 0
    readonly property var view: collection.item ? collection.item.view : null
    property bool providerLoading: false
    Loader {
        id: providerDelay
        visible: false
        active: root.providerLoading
        sourceComponent: runixControlStyle.progressDelay
    }
    readonly property bool providerProgressVisible: !!providerDelay.item && providerDelay.item.elapsed
    property bool providerUnavailable: false
    property bool selectionVisible: true
    property bool additionalResultsPending: false
    property bool additionalResultsVisible: false
    property string emptyActionText: ""
    property bool emptyActionEnabled: false
    readonly property Item emptyActionControl: emptyState.item ? emptyState.item.actionControl : null
    signal emptyActionRequested()
    readonly property bool presentationPending: !!info.loading || additionalResultsPending
    property var onMoveBoundary: null
    property var onPointerSelection: null
    property var activationHost: null
    property var hotkeyChoices: null
    readonly property string selectedHotkey: {
        if (!hotkeyChoices || !selectionVisible || info.loading) return ""
        const choice = hotkeyChoices.find(value => value.identity === info.selected_id)
        return choice && choice.available && choice.assigned && choice.target.enabled
            && choice.state === "active" ? choice.effective_label || "" : ""
    }
    property int queryRevision: -1
    property int rowsRevision: -1
    property int revealRevision: -1
    property bool queryPending: false
    property bool rowsPending: false
    property int feedbackGeneration: -1
    property bool revealPending: false
    property bool searchProgressVisible: false
    property bool presentedEmpty: false
    property string presentedQuery: ""
    property string presentedSelectedID: ""
    readonly property string validityToken: String(info.applied_generation) + ":" + String(info.generation)
    onAdditionalResultsPendingChanged: updatePresentation()
    onAdditionalResultsVisibleChanged: updatePresentation()

    function decodedRanges(encoded) {
        try { const value = typeof encoded === "string" ? JSON.parse(encoded || "[]") : encoded
            return Array.isArray(value) ? value : [] } catch (_) { return [] }
    }
    function beginning() { if (collection.item) collection.item.beginning() }
    function captureViewport() { return collection.item ? collection.item.captureViewport() : null }
    function restoreViewport(anchor) {
        if (!collection.item) return
        if (anchor !== undefined) collection.item.viewportAnchor = anchor
        collection.item.restoreViewport(info.row_ids || [])
    }
    function revealSelection() { if (collection.item) collection.item.revealSelection(info.selected_index) }
    function handleKey(event, editor) {
        return collection.item ? collection.item.handleKey(event, editor) : false
    }
    function command(op, text, index) {
        if (state) state.command = JSON.stringify({op: op, text: text || "", index: index || 0})
    }
    function select(index) {
        if (index < 0 || index >= info.count || info.loading) return false
        command("select", "", index)
        return true
    }
    function move(delta) {
        const boundary = delta < 0 && info.selected_index <= 0 || delta > 0 && info.selected_index >= info.count - 1
        if (boundary && onMoveBoundary && onMoveBoundary(delta)) return true
        return select(Math.max(0, Math.min(info.count - 1, info.selected_index + delta)))
    }
    function activationTarget() { return {id: info.selected_id || "", generation: info.applied_generation} }
    function activate(target) {
        if (activationHost && activationHost.searchContext)
            return activationHost.searchContext.activatePrimary(target || activationTarget())
        return activateCaptured(target)
    }
    function activateCaptured(target) {
        if (!info.activation_enabled || info.loading || !state) return false
        const captured = target || activationTarget()
        state.command = JSON.stringify({op: "activate", id: captured.id, generation: captured.generation})
        return true
    }
    function inspect() {
        command("icons-stats")
        const summary = Object.assign({}, info)
        delete summary.row_ids
        return Object.assign({state: summary,
            empty_state: emptyState.item && emptyState.visible ? emptyState.item.inspect() : null},
            collection.item ? collection.item.inspect() : {})
    }
    function mapped(source, index) {
        const role = source || ({})
        const alias = role.userAlias || ""
        const aliasDisplay = alias.replace(/ /g, "␣")
        const aliasRanges = decodedRanges(role.aliasRanges)
        const badges = alias ? [{text: aliasDisplay, accessibleText: "Alias: " + alias, ranges: aliasRanges}] : []
        const accessories = []
        if (role.pinned) accessories.push({kind: "icon", name: "pin", accessibleText: "Pinned to Favorites"})
        const chord = role.recordID === info.selected_id ? selectedHotkey : ""
        if (chord) accessories.push({kind: "keycaps", text: chord,
            accessibleText: [role.type, chord].filter(Boolean).join(", ")})
        else if (role.type) accessories.push({kind: "text", text: role.type, accessibleText: role.type})
        return {key: role.recordID || "", title: role.title || "", titleRanges: decodedRanges(role.titleRanges),
            secondaryText: role.subtitle || "", iconSource: role.iconSource || "", section: role.homeSection || "",
            badges: badges, accessories: accessories, reserveAccessorySpace: hotkeyChoices !== null}
    }
    function updatePresentation() {
        if (info.loading || additionalResultsPending) {
            const generation = info.generation || 0
            if (feedbackGeneration !== generation) {
                feedbackGeneration = generation
                searchProgressVisible = false
                searchFeedbackDelay.restart()
            }
        } else {
            searchFeedbackDelay.stop()
            feedbackGeneration = -1
            searchProgressVisible = false
            presentedEmpty = info.count === 0 && !additionalResultsVisible
            presentedQuery = info.query || ""
            presentedSelectedID = info.selected_id || ""
        }
    }
    Timer {
        id: searchFeedbackDelay
        interval: runixControlStyle.progressDelayMs
        onTriggered: root.searchProgressVisible = root.presentationPending
            && root.feedbackGeneration === root.info.generation
    }
    onInfoChanged: {
        updatePresentation()
        const replacingRows = rowsRevision !== info.rows_revision
        if (queryRevision !== info.query_revision) {
            queryRevision = info.query_revision
            queryPending = true
            if (collection.item) collection.item.viewportAnchor = null
        }
        if (replacingRows) {
            rowsRevision = info.rows_revision
            rowsPending = true
            if (!queryPending) captureViewport()
        }
        if (revealRevision !== info.reveal_revision) {
            revealRevision = info.reveal_revision
            revealPending = true
        }
        if (replacingRows) Qt.callLater(root.applyViewport)
        else applyViewport()
    }
    function applyViewport() {
        if (info.loading || !collection.item) return
        if (rowsPending) {
            rowsPending = false
            collection.item.view.forceLayout()
            if (queryPending) beginning()
            else restoreViewport()
        }
        if (revealPending) {
            revealPending = false
            if (info.selected_index >= 0) revealSelection()
        }
        queryPending = false
    }

    Loader {
        id: collection
        anchors.fill: parent
        sourceComponent: runixCollectionListComponent
        onLoaded: {
            item.sourceModel = searchRows
            item.sectionRole = "homeSection"
            item.mapRow = root.mapped
            item.rowKeys = Qt.binding(() => root.info.row_ids || [])
            item.selectedKey = Qt.binding(() => root.presentationPending
                ? root.presentedSelectedID : root.info.selected_id || "")
            item.selectedIndex = Qt.binding(() => root.info.selected_index)
            item.inputAllowed = Qt.binding(() => !root.info.loading && !root.additionalResultsPending)
            item.validityToken = Qt.binding(() => root.validityToken)
            item.selectionVisible = Qt.binding(() => root.selectionVisible)
            item.iconSize = Qt.binding(() => root.iconSize)
            item.keyRouter = Qt.binding(() => root.keyRouter)
            item.moveTarget = root.move
            item.captureTarget = function(key) { return {id: key, generation: root.info.applied_generation} }
            item.activateTarget = function(target) {
                if (!target || target.generation !== root.info.applied_generation) return false
                if (root.onPointerSelection) root.onPointerSelection()
                return root.activate(target)
            }
            item.primaryRequested.connect(() => root.activate())
            Qt.callLater(root.applyViewport)
        }
    }
    Loader {
        id: emptyState
        anchors.fill: parent
        active: collection.item && collection.item.view.count === 0 && !root.additionalResultsVisible
            && ((root.presentedEmpty && !root.providerLoading) || root.searchProgressVisible
                || root.providerProgressVisible || root.providerUnavailable)
        visible: active
        sourceComponent: runixEmptyStateComponent
        onLoaded: {
            item.kind = Qt.binding(() => root.searchProgressVisible || root.providerProgressVisible ? "loading"
                : root.providerUnavailable ? "error" : root.presentedQuery ? "no-results" : "empty")
            item.title = Qt.binding(() => root.searchProgressVisible ? "Searching…" : root.providerProgressVisible
                ? "Loading items…" : root.providerUnavailable ? "Could not load items"
                : root.presentedQuery ? "No results" : "No items yet")
            item.description = Qt.binding(() => root.searchProgressVisible || root.providerProgressVisible ? "Please wait."
                : root.providerUnavailable ? "Check the item source and try again."
                : root.presentedQuery ? "Try a different search." : "Available items will appear here.")
            item.actionText = Qt.binding(() => root.emptyActionText)
            item.actionEnabled = Qt.binding(() => root.emptyActionEnabled)
            item.actionRequested.connect(() => root.emptyActionRequested())
        }
    }
    Label {
        anchors.right: parent.right
        anchors.bottom: parent.bottom
        visible: (collection.item && collection.item.view.count > 0 || root.additionalResultsVisible)
            && (root.searchProgressVisible || root.providerProgressVisible)
        text: root.searchProgressVisible ? "Searching…" : "Loading applications…"
        textFormat: Text.PlainText
        color: runixControlStyle.loader
        padding: runixControlStyle.spacing
    }
}
