import QtQuick
import QtQuick.Controls

FocusScope {
    id: root
    property var sourceModel: null
    property var rowKeys: []
    property string selectedKey: ""
    property int selectedIndex: -1
    property bool inputAllowed: true
    property var validityToken: ""
    property bool selectionVisible: true
    property int iconSize: runixControlStyle.resultIconSize
    property string sectionRole: ""
    property var keyRouter: null
    property var sectionLabels: []
    property var mapRow: function(roleObject, index) { return roleObject || ({}) }
    property var captureTarget: function(key) { return key }
    property var activateTarget: function(capture) { return false }
    property var moveTarget: function(delta) { return false }
    signal primaryRequested()
    readonly property alias view: list
    readonly property int rowHeight: Math.max(44, iconSize + 12)
    readonly property int delegateCount: {
        let count = 0
        for (const child of list.contentItem.children)
            if (child.collectionKey !== undefined) count++
        return count
    }
    property var viewportAnchor: null
    property int keyboardContextRows: 2

    function mapped(source, index) { return mapRow ? mapRow(source || ({}), index) || ({}) : ({}) }
    function beginning() { list.cancelFlick(); list.positionViewAtBeginning() }
    function captureViewport() {
        let first = null
        for (const child of list.contentItem.children) {
            if (child.index >= 0 && child.index < list.count && child.collectionKey && child.visible
                    && child.y + child.height > list.contentY && (!first || child.y < first.y)) first = child
        }
        viewportAnchor = first ? {id: first.collectionKey, index: first.index,
            offset: list.contentY - first.y} : null
        return viewportAnchor
    }
    function restoreViewport(keys) {
        keys = keys || rowKeys
        if (!keys.length || !viewportAnchor) { beginning(); return }
        let index = keys.indexOf(viewportAnchor.id)
        if (index < 0) index = Math.max(0, Math.min(viewportAnchor.index, keys.length - 1))
        list.positionViewAtIndex(index, ListView.Beginning)
        list.forceLayout()
        const row = list.itemAtIndex(index)
        if (row) list.contentY = Math.max(list.originY, Math.min(row.y + viewportAnchor.offset,
            list.originY + Math.max(0, list.contentHeight - list.height)))
    }
    function revealSelection(index) {
        if (index === undefined) index = selectedIndex
        if (index < 0 || index >= list.count || list.height <= 0) return
        list.cancelFlick()
        list.forceLayout()
        let selected = list.itemAtIndex(index)
        if (!selected || selected.y < list.contentY || selected.y + selected.height > list.contentY + list.height) {
            list.positionViewAtIndex(index, ListView.Contain)
            list.forceLayout()
            selected = list.itemAtIndex(index)
        }
        if (!selected) return
        let top = selected.y + (selected.height > list.height ? selected.sectionHeight : 0)
        let bottom = selected.y + selected.height
        for (let margin = keyboardContextRows; margin > 0; --margin) {
            const first = list.itemAtIndex(Math.max(0, index - margin))
            const last = list.itemAtIndex(Math.min(list.count - 1, index + margin))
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
    function move(delta) { return moveTarget ? moveTarget(delta) : false }
    function handleKey(event, editor) {
        return keyRouter ? keyRouter(event, editor) : false
    }
    function inspect() {
        const rows = []
        for (const item of list.contentItem.children) {
            if (item.index >= 0 && item.index < list.count && item.collectionKey && item.visible
                    && item.y + item.height > list.contentY && item.y < list.contentY + list.height)
                rows.push(item.inspect())
        }
        rows.sort((a, b) => a.index - b.index)
        return {delegates: delegateCount, viewport_height: list.height, content_y: list.contentY,
            origin_y: list.originY, visible_rows: rows}
    }
    Keys.onPressed: event => handleKey(event)

    ListView {
        id: list
        anchors.fill: parent
        clip: true
        model: root.sourceModel
        currentIndex: -1
        cacheBuffer: 0
        reuseItems: true
        boundsBehavior: Flickable.StopAtBounds
        displayMarginBeginning: root.keyboardContextRows * root.rowHeight
        displayMarginEnd: displayMarginBeginning
        ScrollBar.vertical: runixScrollBarComponent.createObject(null)
        section.property: root.sectionRole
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
                anchors.leftMargin: runixControlStyle.resultHorizontalPadding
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
        delegate: Item {
            id: delegate
            required property int index
            required property var model
            readonly property var roleObject: model
            readonly property var presentationData: root.mapped(roleObject, index)
            readonly property string collectionKey: presentationData.key
                || (index >= 0 && root.rowKeys.length > index ? root.rowKeys[index] : "")
            readonly property string rowTitle: presentationData.title || ""
            readonly property string renderedTitle: presentation.item ? presentation.item.renderedTitle : rowTitle
            readonly property real titleWidth: presentation.item ? presentation.item.titleWidth : 0
            readonly property var badgeGeometry: presentation.item ? presentation.item.badgeGeometry : ({})
            readonly property int iconStatus: presentation.item ? presentation.item.iconStatus : Image.Null
            readonly property int iconWidth: presentation.item ? presentation.item.iconWidth : 0
            readonly property bool hovered: pointer.containsMouse
            readonly property bool pressed: pointer.pressed
            readonly property bool highlighted: root.selectionVisible && collectionKey === root.selectedKey
            onCollectionKeyChanged: pointer.captured = null
            ListView.onPooled: pointer.captured = null
            ListView.onReused: pointer.captured = null
            readonly property string inlineSection: root.sectionLabels.length > index
                ? root.sectionLabels[index] || "" : ""
            readonly property real sectionHeight: inlineSection.length
                ? sectionLabel.implicitHeight + runixControlStyle.resultSectionSpacing : 0
            width: list.width
            height: root.rowHeight + sectionHeight
            Accessible.name: rowTitle
            readonly property var rowPresentation: presentation.item
            Accessible.description: presentation.item ? presentation.item.accessibleDescription : ""
            Label {
                id: sectionLabel
                x: runixControlStyle.resultHorizontalPadding
                width: Math.max(0, parent.width - 2 * x)
                height: implicitHeight + runixControlStyle.resultSectionSpacing
                visible: delegate.inlineSection.length > 0
                text: delegate.inlineSection
                textFormat: Text.PlainText
                font.pixelSize: runixControlStyle.resultSectionSize
                font.bold: true
                color: runixControlStyle.secondary
                elide: Text.ElideRight
                maximumLineCount: 1
            }
            function inspect() {
                return {index: index, key: collectionKey, title: rowTitle,
                    title_ranges: presentationData.titleRanges || [], rendered_title: renderedTitle,
                    accessible_title: rowTitle, icon_status: iconStatus, icon_width: iconWidth,
                    section: inlineSection || presentationData.section || "", badge: badgeGeometry, y: y, height: height,
                    row_y: y + sectionHeight, row_height: root.rowHeight,
                    title_width: titleWidth, selected: highlighted, hovered: hovered, pressed: pressed,
                    presentation: presentation.item ? presentation.item.inspect() : null}
            }
            MouseArea {
                id: pointer
                anchors.topMargin: delegate.sectionHeight
                anchors.fill: parent
                acceptedButtons: Qt.LeftButton
                enabled: root.inputAllowed && root.enabled
                hoverEnabled: true
                property var captured: null
                property var token: null
                onPressed: {
                    captured = root.captureTarget ? root.captureTarget(delegate.collectionKey) : delegate.collectionKey
                    token = root.validityToken
                }
                onClicked: {
                    if (captured === null || token !== root.validityToken || !root.inputAllowed
                            || !delegate.collectionKey) return
                    if (root.activateTarget) root.activateTarget(captured)
                }
                onDoubleClicked: function(event) { event.accepted = true }
            }
            Loader {
                anchors.topMargin: delegate.sectionHeight
                id: presentation
                anchors.fill: parent
                sourceComponent: runixCollectionRowComponent
                onLoaded: {
                    item.title = Qt.binding(() => delegate.presentationData.title || "")
                    item.titleRanges = Qt.binding(() => delegate.presentationData.titleRanges || [])
                    item.secondaryText = Qt.binding(() => delegate.presentationData.secondaryText || "")
                    item.iconSource = Qt.binding(() => delegate.presentationData.iconSource || "")
                    item.iconTone = Qt.binding(() => delegate.presentationData.iconTone || "")
                    item.markerText = Qt.binding(() => delegate.presentationData.markerText || "")
                    item.badges = Qt.binding(() => delegate.presentationData.badges || [])
                    item.accessories = Qt.binding(() => delegate.presentationData.accessories || [])
                    item.reserveAccessorySpace = Qt.binding(() => !!delegate.presentationData.reserveAccessorySpace)
                    item.iconSize = Qt.binding(() => root.iconSize)
                    item.selected = Qt.binding(() => delegate.highlighted)
                    item.hovered = Qt.binding(() => delegate.hovered)
                    item.pressed = Qt.binding(() => delegate.pressed)
                    item.presentationEnabled = Qt.binding(() => delegate.presentationData.presentationEnabled !== false)
                }
            }
            Connections {
                target: root
                function onValidityTokenChanged() { pointer.captured = null }
                function onInputAllowedChanged() { pointer.captured = null }
            }
        }
    }
}
