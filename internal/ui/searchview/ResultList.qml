import QtQuick
import QtQuick.Controls

FocusScope {
    id: root
    property var state: null
    readonly property var info: state ? JSON.parse(state.snapshot)
        : ({loading: true, selected_index: -1, query_revision: 0, rows_revision: 0, reveal_revision: 0})
    property int iconSize: 32
    readonly property int rowSpacing: 10
    readonly property int textSpacing: 8
    readonly property int rowPadding: 8
    readonly property int rowHorizontalPadding: 12
    readonly property int rowHeight: Math.max(44, iconSize + 12)
    readonly property int keyboardContextRows: 2
    property int delegateCount: 0
    readonly property alias view: list
    property bool providerLoading: false
    property bool selectionVisible: true
    property bool additionalResultsPending: false
    property bool additionalResultsVisible: false
    readonly property bool presentationPending: !!info.loading || additionalResultsPending
    onAdditionalResultsPendingChanged: updatePresentation()
    onAdditionalResultsVisibleChanged: updatePresentation()

    property var onMoveBoundary: null
    property var onPointerSelection: null
    property var activationHost: null
    property int queryRevision: -1
    property int rowsRevision: -1
    property int revealRevision: -1
    property var viewportAnchor: null
    property bool queryPending: false
    property bool rowsPending: false
    property int feedbackGeneration: -1
    property bool searchProgressVisible: false
    property bool presentedEmpty: false
    property string presentedQuery: ""
    property string presentedSelectedID: ""

    Timer {
        id: searchFeedbackDelay
        interval: 1000
        onTriggered: root.searchProgressVisible = root.presentationPending
            && root.feedbackGeneration === root.info.generation
    }
    function decodedRanges(encodedRanges) {
        try {
            const value = JSON.parse(encodedRanges || "[]")
            return Array.isArray(value) ? value : []
        } catch (_) { return [] }
    }
    function escaped(value) {
        return value.replace(/&/g, "&amp;").replace(/</g, "&lt;")
            .replace(/>/g, "&gt;").replace(/\"/g, "&quot;").replace(/'/g, "&#39;")
            .replace(/ /g, "&#160;").replace(/\t/g, "&#9;")
    }
    function highlightedText(value, ranges) {
        let result = "", offset = 0
        for (const range of ranges) {
            const start = Math.max(offset, Math.min(value.length, Number(range.start)))
            const end = Math.max(start, Math.min(value.length, Number(range.end)))
            if (start > offset) result += escaped(value.slice(offset, start))
            if (end > start) result += "<b>" + escaped(value.slice(start, end)) + "</b>"
            offset = end
        }
        return result + escaped(value.slice(offset))
    }
    function beginning() {
        list.cancelFlick()
        list.positionViewAtBeginning()
    }
    function captureViewport() {
        // Keep the first intersecting identity and its clipped offset, not a row index.
        let first = null
        for (const child of list.contentItem.children) {
            if (child.recordKey !== undefined && child.rowIndex >= 0 && child.visible
                    && child.y + child.height > list.contentY
                    && (!first || child.y < first.y)) first = child
        }
        if (first) viewportAnchor = {id: first.recordKey, index: first.rowIndex,
            offset: list.contentY - first.y}
    }
    function restoreViewport() {
        const ids = info.row_ids || []
        if (!ids.length || !viewportAnchor) { beginning(); return }
        let index = ids.indexOf(viewportAnchor.id)
        if (index < 0) index = Math.min(viewportAnchor.index, ids.length - 1)
        list.positionViewAtIndex(index, ListView.Beginning)
        list.forceLayout()
        const row = list.itemAtIndex(index)
        if (row) list.contentY = Math.max(list.originY,
            Math.min(row.y + viewportAnchor.offset,
                list.originY + Math.max(0, list.contentHeight - list.height)))
    }
    function revealSelection() {
        const index = info.selected_index
        if (index < 0 || index >= list.count || list.height <= 0) return
        list.cancelFlick()
        list.forceLayout()
        // Contain is only an explicit reveal intent, never a generic publication.
        // It also materializes distant targets and their bounded context margins.
        let selected = list.itemAtIndex(index)
        if (!selected || selected.y < list.contentY
                || selected.y + selected.height > list.contentY + list.height) {
            list.positionViewAtIndex(index, ListView.Contain)
            list.forceLayout()
            selected = list.itemAtIndex(index)
        }
        if (!selected) return
        let top = selected.y
        let bottom = top + selected.height
        for (let margin = keyboardContextRows; margin > 0; --margin) {
            const first = list.itemAtIndex(Math.max(0, index - margin))
            const last = list.itemAtIndex(Math.min(list.count - 1, index + margin))
            // Actual delegate coordinates include intervening inline headers;
            // positionViewAtIndex's section-attached extent is not row geometry.
            if (first && last && last.y + last.height - first.y <= list.height) {
                top = first.y
                bottom = last.y + last.height
                break
            }
        }
        let next = list.contentY
        if (bottom > next + list.height) next = bottom - list.height
        if (top < next) next = top
        list.contentY = Math.max(list.originY, Math.min(next,
            list.originY + Math.max(0, list.contentHeight - list.height)))
        captureViewport()
    }
    function command(op, text, index) {
        if (state) state.command = JSON.stringify({op: op, text: text || "", index: index || 0})
    }
    function select(index) {
        if (index < 0 || index >= list.count || info.loading) return false
        command("select", "", index)
        return true
    }
    function move(delta) {
        const boundary = delta < 0 && info.selected_index <= 0
            || delta > 0 && info.selected_index >= list.count - 1
        if (boundary && onMoveBoundary && onMoveBoundary(delta)) return true
        return select(Math.max(0, Math.min(list.count - 1, info.selected_index + delta)))
    }
    function activationTarget() {
        return {id: info.selected_id || "", generation: info.applied_generation}
    }
    function activate(target) {
        if (activationHost) return activationHost.searchContext.activatePrimary(target || activationTarget())
        return activateCaptured(target)
    }
    function activateCaptured(target) {
        if (!info.activation_enabled || info.loading || !state) return
        const captured = target || activationTarget()
        state.command = JSON.stringify({op: "activate", id: captured.id, generation: captured.generation})
    }
    function handleEnter(event) {
        if (activationHost) { activationHost.actionHost.handleKey(event); return }
        if ((event.modifiers & ~Qt.KeypadModifier) !== Qt.NoModifier) { event.accepted = false; return }
        if (!event.isAutoRepeat) activate()
        event.accepted = true
    }
    function inspect() {
        command("icons-stats")
        const rows = []
        for (const child of list.contentItem.children) {
            if (child.recordKey !== undefined && child.rowIndex >= 0 && child.visible
                    && child.y + child.height > list.contentY
                    && child.y < list.contentY + list.height)
                rows.push({index: child.rowIndex, id: child.recordKey, title: child.rowTitle,
                    title_ranges: root.decodedRanges(child.titleRanges),
                    alias_ranges: root.decodedRanges(child.aliasRanges),
                    rendered_title: child.renderedTitle, accessible_title: child.accessibleTitle,
                    icon_status: child.iconStatus, icon_width: child.iconWidth,
                    section: child.homeSection, pinned: child.pinned,
                    alias: child.userAlias, badge: child.badgeGeometry,
                    y: child.y, height: child.height, title_width: child.titleWidth,
                    selected: child.highlighted, hovered: child.hovered, pressed: child.pressed})
        }
        rows.sort(function(a, b) { return a.index - b.index })
        return {state: info, delegates: delegateCount, viewport_height: list.height,
                content_y: list.contentY, origin_y: list.originY, visible_rows: rows,
                empty_state: emptyState.item && emptyState.visible ? emptyState.item.inspect() : null}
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
    onInfoChanged: {
        updatePresentation()
        if (queryRevision !== info.query_revision) {
            queryRevision = info.query_revision
            queryPending = true
            viewportAnchor = null
        }
        if (rowsRevision !== info.rows_revision) {
            rowsRevision = info.rows_revision
            rowsPending = true
            if (!queryPending) captureViewport()
            // The adapter publishes this intent before changing model rows.
        }
        if (!info.loading && rowsPending) {
            rowsPending = false
            list.forceLayout()
            if (queryPending) beginning()
            else restoreViewport()
        }
        if (revealRevision !== info.reveal_revision) {
            revealRevision = info.reveal_revision
            if (!info.loading && info.selected_index >= 0) {
                revealSelection()
            }
        }
        if (!info.loading) queryPending = false
    }
    Keys.onUpPressed: move(-1)
    Keys.onDownPressed: move(1)
    Keys.onReturnPressed: event => handleEnter(event)
    Keys.onEnterPressed: event => handleEnter(event)

    ListView {
        id: list
        anchors.fill: parent
        anchors.bottomMargin: providerStatus.visible ? providerStatus.height : 0
        clip: true
        model: searchRows
        // Selection is controller-owned; Qt must not reveal it during data refresh.
        currentIndex: -1
        // Unlike the asynchronously populated cache, display margins materialize
        // neighbor geometry during forceLayout, even for rapid repeated keys.
        // Clipping stays at the viewport; these add no scrollable whitespace.
        displayMarginBeginning: root.keyboardContextRows * (root.rowHeight + sectionMetrics.height
            + runixControlStyle.resultSectionSpacing)
        displayMarginEnd: displayMarginBeginning
        cacheBuffer: 0
        reuseItems: true
        boundsBehavior: Flickable.StopAtBounds
        ScrollBar.vertical: runixScrollBarComponent.createObject(null)
        section.property: "homeSection"
        section.criteria: ViewSection.FullString
        section.labelPositioning: ViewSection.InlineLabels
        section.delegate: Item {
            required property string section
            width: list.width
            height: section.length ? sectionLabel.implicitHeight + runixControlStyle.resultSectionSpacing : 0
            visible: section.length > 0
            Label {
                id: sectionLabel
                anchors.left: parent.left
                anchors.right: parent.right
                anchors.leftMargin: root.rowHorizontalPadding
                anchors.rightMargin: root.rowHorizontalPadding
                anchors.verticalCenter: parent.verticalCenter
                text: parent.section
                textFormat: Text.PlainText
                font.pixelSize: runixControlStyle.resultSectionSize
                font.bold: true
                color: runixControlStyle.secondary
                elide: Text.ElideRight
                maximumLineCount: 1
            }
        }
        delegate: ItemDelegate {
            id: row
            required property int index
            required property string recordID
            required property string title
            required property string subtitle
            required property string type
            required property string iconSource
            required property string homeSection
            required property bool pinned
            required property string userAlias
            required property string titleRanges
            required property string aliasRanges
            readonly property var titleMatches: root.decodedRanges(titleRanges)
            readonly property var aliasMatches: root.decodedRanges(aliasRanges)
            readonly property string renderedTitle: titleMatches.length ? root.highlightedText(title, titleMatches) : title
            readonly property string aliasText: userAlias.replace(/ /g, "␣")
            readonly property string renderedAlias: aliasMatches.length ? root.highlightedText(aliasText, aliasMatches) : ""
            readonly property string accessibleTitle: title
            readonly property real titleWidth: titleLabel.width
            readonly property var badgeGeometry: ({x: aliasBadge.x, width: aliasBadge.width,
                height: aliasBadge.height, text: aliasBadge.item ? aliasBadge.item.text : "",
                styled_text: aliasBadge.item ? aliasBadge.item.styledText : "",
                title_width: titleLabel.width, region_width: textRegion.width})
            readonly property int iconStatus: rowImage.item ? rowImage.item.status : Image.Null
            readonly property int iconWidth: rowImage.item ? rowImage.item.sourceWidth : 0
            readonly property string recordKey: recordID
            readonly property string rowTitle: title
            readonly property int rowIndex: index
            width: list.width
            height: root.rowHeight
            padding: root.rowPadding
            leftPadding: root.rowHorizontalPadding
            rightPadding: root.rowHorizontalPadding
            Accessible.name: title
            Accessible.description: (subtitle ? subtitle + ", " : "") + type
                + (userAlias ? ", Alias: " + userAlias : "") + (pinned ? ", Pinned to Favorites" : "")
            highlighted: root.selectionVisible && recordID === root.presentedSelectedID
            // Pending searches block input, not presentation: disabling the row
            // would flash every label into its disabled color on each keystroke.
            focusPolicy: Qt.NoFocus
            hoverEnabled: true
            background: Item {
                Rectangle {
                    anchors.fill: parent
                    color: row.highlighted ? activeAppearance.surfaces.selected
                        : runixControlStyle.wash(pointer)
                }
            }
            contentItem: Row {
                spacing: root.rowSpacing
                Item {
                    anchors.verticalCenter: parent.verticalCenter
                    width: root.iconSize
                    height: root.iconSize
                    Loader {
                        id: rowImage
                        anchors.centerIn: parent
                        width: row.iconSource.startsWith("runix-icon:") ? root.iconSize * 0.75 : root.iconSize
                        height: width
                        sourceComponent: runixIconComponent
                        onLoaded: {
                            item.source = Qt.binding(function() { return row.iconSource })
                            item.size = Qt.binding(function() { return rowImage.width })
                            item.color = Qt.binding(function() { return runixControlStyle.icon })
                        }
                    }
                }
                Item {
                    id: textRegion
                    readonly property real aliasGap: aliasBadge.visible ? root.textSpacing : 0
                    width: Math.max(0, parent.width - root.iconSize - typeLabel.width
                        - (row.pinned ? pinImage.width + parent.spacing : 0) - 2 * parent.spacing)
                    height: parent.height
                    Label {
                        id: titleLabel
                        width: Math.min(implicitWidth, Math.max(0, parent.width - aliasBadge.width - parent.aliasGap))
                        anchors.verticalCenter: parent.verticalCenter
                        text: row.renderedTitle
                        textFormat: row.titleMatches.length ? Text.StyledText : Text.PlainText
                        font.pixelSize: runixControlStyle.resultTitleSize
                        font.weight: Font.Medium
                        color: row.enabled ? runixControlStyle.text : runixControlStyle.disabled
                        elide: Text.ElideRight
                        maximumLineCount: 1
                    }
                    Loader {
                        id: aliasBadge
                        active: row.userAlias.length > 0
                        visible: active && width > 0
                        x: titleLabel.width + (active ? root.textSpacing : 0)
                        anchors.verticalCenter: parent.verticalCenter
                        width: active ? Math.min(implicitWidth,
                            Math.max(0, (parent.width - root.textSpacing) / 3)) : 0
                        sourceComponent: runixTextBadgeComponent
                        onLoaded: {
                            item.text = Qt.binding(function() { return row.aliasText })
                            item.styledText = Qt.binding(function() { return row.renderedAlias })
                        }
                    }
                    Label {
                        x: aliasBadge.visible ? aliasBadge.x + aliasBadge.width + root.textSpacing
                            : titleLabel.width + root.textSpacing
                        width: Math.max(0, parent.width - x)
                        anchors.verticalCenter: parent.verticalCenter
                        visible: row.subtitle.length > 0 && width > 0
                        text: row.subtitle
                        textFormat: Text.PlainText
                        font.pixelSize: 12
                        color: row.enabled ? runixControlStyle.secondary : runixControlStyle.disabled
                        elide: Text.ElideRight
                        maximumLineCount: 1
                    }
                }
                Loader {
                    id: pinImage
                    visible: row.pinned
                    width: 16
                    height: 16
                    anchors.verticalCenter: parent.verticalCenter
                    sourceComponent: runixIconComponent
                    onLoaded: {
                        item.name = "pin"
                        item.color = Qt.binding(function() { return activeAppearance.foregrounds["secondary-icon"] })
                    }
                    Accessible.ignored: true
                }
                Label {
                    id: typeLabel
                    text: row.type
                    textFormat: Text.PlainText
                    font.pixelSize: 12
                    color: row.enabled ? runixControlStyle.secondary : runixControlStyle.disabled
                    anchors.verticalCenter: parent.verticalCenter
                }
            }
            onClicked: {
                if (root.onPointerSelection) root.onPointerSelection()
                root.activate({id: recordID, generation: root.info.applied_generation})
            }
            MouseArea {
                id: pointer
                anchors.fill: parent
                acceptedButtons: Qt.LeftButton
                enabled: !root.info.loading
                hoverEnabled: true
                property var target: null
                onPressed: target = {id: row.recordID, generation: root.info.applied_generation}
                onClicked: {
                    if (root.onPointerSelection) root.onPointerSelection()
                    root.activate(target)
                }
                // Accept the second press without sending a second activation.
                onDoubleClicked: function(event) { event.accepted = true }
            }
            Component.onCompleted: ++root.delegateCount
            Component.onDestruction: --root.delegateCount
        }
    }
    FontMetrics {
        id: sectionMetrics
        font.pixelSize: runixControlStyle.resultSectionSize
        font.bold: true
    }
    Loader {
        id: emptyState
        anchors.fill: parent
        active: list.count === 0 && !root.additionalResultsVisible
            && (root.presentedEmpty || root.searchProgressVisible || root.providerLoading)
        visible: active
        sourceComponent: runixEmptyStateComponent
        onLoaded: {
            item.kind = Qt.binding(function() {
                return root.searchProgressVisible || root.providerLoading ? "loading"
                    : root.presentedQuery ? "no-results" : "empty"
            })
            item.title = Qt.binding(function() {
                return root.searchProgressVisible ? "Searching…" : root.providerLoading ? "Loading items…"
                    : root.presentedQuery ? "No results" : "No items yet"
            })
            item.description = Qt.binding(function() {
                return root.searchProgressVisible || root.providerLoading ? "Please wait."
                    : root.presentedQuery ? "Try a different search." : "Available items will appear here."
            })
        }
    }
    Label {
        id: providerStatus
        anchors.right: parent.right
        anchors.bottom: parent.bottom
        visible: (list.count > 0 || root.additionalResultsVisible)
            && (root.searchProgressVisible || root.providerLoading)
        text: root.searchProgressVisible ? "Searching…" : "Loading applications…"
        textFormat: Text.PlainText
        color: runixControlStyle.loader
        padding: runixControlStyle.spacing
    }
}
