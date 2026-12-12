import QtQuick
import QtQuick.Controls
import QtQuick.Window

Item {
    id: root
    anchors.fill: parent
    property var snapshot: ({generation: "", query: "", rows: []})
    property bool allowed: true
    property bool preserveOpenOnCatalogChange: false
    property string contextKey: ""
    property Item fallbackFocus: null
    property real bottomInset: 0
    property bool embedded: false
    readonly property real preferredHeight: 12 + heading.implicitHeight + 8 + filterField.height + 16
        + Math.max(36, list.contentHeight)
    property string title: "Choose an option"
    property string filterPlaceholder: "Search names or codes"
    property string emptyText: "No choices found"
    property bool showCodes: true
    property string currentId: ""
    property bool opened: false
    readonly property var searchFieldItem: filterField.item
    readonly property string query: filterField.item ? filterField.item.text : ""
    readonly property bool filterPending: query !== String(snapshot.query || "")
    readonly property var rows: snapshot.rows || []
    property string selectedId: ""
    property string capturedContext: ""
    property string capturedGeneration: ""
    property Item capturedFocus: null
    property var capturedEditor: null
    property var capturedScroll: []
    property int projection: 0
    signal filterRequested(string query)
    signal chosen(string id, string generation)

    function captureFocus() {
        capturedFocus = root.Window.activeFocusItem
        const item = capturedFocus
        capturedEditor = item && item.cursorPosition !== undefined ? {
            cursor: item.cursorPosition, start: item.selectionStart, end: item.selectionEnd
        } : null
        const scroll = []
        for (let parent = item ? item.parent : null; parent; parent = parent.parent) {
            if (parent.contentY !== undefined && parent.contentX !== undefined)
                scroll.push({item: parent, x: parent.contentX, y: parent.contentY})
        }
        capturedScroll = scroll
    }
    function open() {
        if (opened || !allowed || !visible || !root.Window.window || !root.Window.window.visible) return false
        projection++
        captureFocus()
        capturedContext = contextKey
        capturedGeneration = String(snapshot.generation)
        if (filterField.item) filterField.item.text = ""
        filterRequested("")
        selectedId = rows.some(row => row.id === currentId) ? currentId : rows.length ? rows[0].id : ""
        opened = true
        if (filterField.item) filterField.item.forceActiveFocus(Qt.OtherFocusReason)
        list.positionViewAtBeginning()
        if (selectedId) Qt.callLater(function() {
            if (root.opened) list.positionViewAtIndex(root.rows.findIndex(row => row.id === root.selectedId), ListView.Contain)
        })
        return true
    }
    function close(restore) {
        if (!opened) return
        projection++
        if (restore === undefined) restore = true
        opened = false
        if (restore) {
            const item = capturedFocus && capturedFocus.visible && capturedFocus.enabled
                && capturedFocus.Window.window === root.Window.window ? capturedFocus : fallbackFocus
            if (item && item.visible && item.enabled && item.Window.window === root.Window.window) {
                item.forceActiveFocus(Qt.OtherFocusReason)
                if (item === capturedFocus && capturedEditor) {
                    if (capturedEditor.start !== undefined && capturedEditor.start !== capturedEditor.end) {
                        if (capturedEditor.cursor === capturedEditor.start)
                            item.select(capturedEditor.end, capturedEditor.start)
                        else item.select(capturedEditor.start, capturedEditor.end)
                    } else item.cursorPosition = capturedEditor.cursor
                }
                for (const scroll of capturedScroll) {
                    if (scroll.item) {
                        scroll.item.contentX = scroll.x
                        scroll.item.contentY = scroll.y
                    }
                }
            }
        }
        capturedFocus = null
        capturedEditor = null
        capturedScroll = []
        selectedId = ""
    }
    function invoke(id, generation, pressedProjection) {
        if (!opened || !allowed || filterPending || capturedContext !== contextKey
                || generation !== capturedGeneration || generation !== String(snapshot.generation)
                || (pressedProjection !== undefined && pressedProjection !== projection)) return false
        const current = rows.find(row => row.id === id)
        if (!current || !current.available) return false
        close(true)
        chosen(id, generation)
        return true
    }
    function move(delta) {
        if (!rows.length || filterPending) return
        const current = rows.findIndex(row => row.id === selectedId)
        const index = Math.max(0, Math.min(rows.length - 1, current + delta))
        selectedId = rows[index].id
        list.positionViewAtIndex(index, ListView.Contain)
    }
    function handleKey(event) {
        if (!opened || (filterField.item && filterField.item.inputMethodComposing)) return
        if (event.key === Qt.Key_Escape) {
            close(true)
            event.accepted = true
        } else if (event.key === Qt.Key_Down || event.key === Qt.Key_Up) {
            move(event.key === Qt.Key_Down ? 1 : -1)
            event.accepted = true
        } else if (event.key === Qt.Key_Return || event.key === Qt.Key_Enter) {
            if (event.modifiers === Qt.NoModifier && !event.isAutoRepeat)
                invoke(selectedId, String(snapshot.generation))
            event.accepted = true
        }
    }
    function inspect() {
        const window = root.Window.window
        const bounds = window ? panel.mapToItem(window.contentItem, 0, 0) : panel
        const visibleRows = []
        for (let index = 0; opened && index < list.count; ++index) {
            const item = list.itemAtIndex(index)
            if (!item || item.y + item.height < list.contentY || item.y > list.contentY + list.height) continue
            const top = Math.max(item.y + item.headerHeight, list.contentY)
            const bottom = Math.min(item.y + item.height, list.contentY + list.height)
            if (bottom <= top) continue
            const point = item.mapToItem(window.contentItem, 0, top - item.y)
            visibleRows.push({id: item.modelData.id, icon: item.semanticIcon, x: point.x, y: point.y,
                width: item.width, height: bottom - top})
        }
        return {opened: opened, query: query, selectedId: selectedId, generation: String(snapshot.generation),
            filter_pending: filterPending, focused: !!filterField.item && filterField.item.activeFocus,
            x: bounds.x, y: bounds.y, width: panel.width, height: panel.height,
            row_count: rows.length, rows: opened ? rows.slice(0, 4) : [], visible_rows: visibleRows}
    }
    onSnapshotChanged: {
        projection++
        if (opened && String(snapshot.generation) !== capturedGeneration) {
            if (!preserveOpenOnCatalogChange) {
                close(true)
            } else {
                capturedGeneration = String(snapshot.generation)
                if (!rows.some(row => row.id === selectedId))
                    selectedId = rows.some(row => row.id === currentId) ? currentId : rows.length ? rows[0].id : ""
                filterRequested(query)
            }
        }
    }
    onRowsChanged: {
        if (!rows.some(row => row.id === selectedId)) selectedId = rows.length ? rows[0].id : ""
        if (opened) Qt.callLater(function() {
            if (root.opened && !root.filterPending)
                list.positionViewAtIndex(Math.max(0, root.rows.findIndex(row => row.id === root.selectedId)), ListView.Contain)
        })
    }
    onContextKeyChanged: if (opened && contextKey !== capturedContext) close(allowed)
    onAllowedChanged: if (!allowed) close(false)
    onVisibleChanged: if (!visible) close(false)
    Connections {
        target: root.Window.window
        function onVisibleChanged() { if (!root.Window.window.visible) root.close(false) }
    }

    MouseArea {
        anchors.fill: parent
        visible: root.opened
        onPressed: mouse => { mouse.accepted = true; root.close(true) }
    }
    Rectangle {
        id: panel
        objectName: "searchable-choice-panel"
        visible: root.opened
        width: root.embedded ? root.width : Math.max(0, Math.min(440, root.width - 16))
        height: root.embedded ? root.height : Math.max(0, Math.min(360, root.height - root.bottomInset - 16, root.preferredHeight))
        x: (root.width - width) / 2
        y: root.embedded ? 0 : root.height - height - root.bottomInset - 8
        color: runixControlStyle.popup
        border.width: 1
        border.color: runixControlStyle.popupBorder
        radius: runixControlStyle.radius
        Accessible.role: Accessible.Pane
        Accessible.name: root.title
        MouseArea { anchors.fill: parent; onPressed: mouse => { mouse.accepted = true } }
        Text {
            id: heading
            anchors.left: parent.left
            anchors.right: parent.right
            anchors.top: parent.top
            anchors.margins: 12
            text: root.embedded ? "" : root.title
            visible: !root.embedded
            textFormat: Text.PlainText
            color: runixControlStyle.text
            font.bold: true
            wrapMode: Text.Wrap
        }
        Loader {
            id: filterField
            anchors.top: heading.bottom
            anchors.topMargin: root.embedded ? 0 : 8
            anchors.left: parent.left
            anchors.right: parent.right
            anchors.margins: 12
            sourceComponent: runixTextFieldComponent
            onLoaded: {
                item.objectName = "choice-search"
                item.search = true
                item.placeholderText = Qt.binding(() => root.filterPlaceholder)
                item.Accessible.name = Qt.binding(() => "Search " + root.title)
                item.textChanged.connect(() => {
                    if (!root.opened) return
                    root.projection++
                    root.filterRequested(filterField.item.text)
                })
                item.Keys.pressed.connect(event => root.handleKey(event))
                item.KeyNavigation.tab = list
                item.KeyNavigation.backtab = list
            }
        }
        ListView {
            id: list
            objectName: "choice-results"
            anchors.top: filterField.bottom
            anchors.topMargin: 8
            anchors.left: parent.left
            anchors.right: parent.right
            anchors.bottom: parent.bottom
            anchors.margins: 8
            clip: true
            model: root.rows
            activeFocusOnTab: true
            Accessible.role: Accessible.List
            Accessible.name: root.title
            KeyNavigation.tab: filterField.item
            KeyNavigation.backtab: filterField.item
            Keys.onPressed: event => root.handleKey(event)
            ScrollBar.vertical: runixScrollBarComponent.createObject(list, {orientation: Qt.Vertical})
            delegate: Item {
                id: row
                required property int index
                required property var modelData
                readonly property bool startsGroup: !!modelData.group
                    && (index === 0 || root.rows[index - 1].group !== modelData.group)
                readonly property real headerHeight: startsGroup ? groupLabel.implicitHeight + 12 : 0
                readonly property string semanticIcon: choiceIcon.item ? choiceIcon.item.name : ""
                property string pressedId: ""
                property string pressedGeneration: ""
                property int pressedProjection: -1
                width: list.width
                height: headerHeight + Math.max(36, label.implicitHeight
                    + (description.visible ? description.implicitHeight + 4 : 0)
                    + (reason.visible ? reason.implicitHeight + 4 : 0) + 16)
                Accessible.role: Accessible.ListItem
                Accessible.name: modelData.name + (root.showCodes && modelData.code ? ", " + modelData.code : "")
                Accessible.description: [modelData.description || "", modelData.reason || ""]
                    .filter(value => !!value).join(" ")
                Accessible.selected: root.selectedId === modelData.id
                enabled: modelData.available
                Accessible.onPressAction: root.invoke(modelData.id, String(root.snapshot.generation))
                Text {
                    id: groupLabel
                    x: 8
                    y: 4
                    visible: row.startsGroup
                    text: row.modelData.group || ""
                    textFormat: Text.PlainText
                    color: runixControlStyle.secondary
                    font.pixelSize: 12
                }
                Rectangle {
                    y: row.headerHeight
                    width: parent.width
                    height: parent.height - y
                    color: root.selectedId === row.modelData.id ? runixControlStyle.selectedRow
                        : row.modelData.available && mouse.pressed ? runixControlStyle.press
                        : row.modelData.available && mouse.containsMouse ? runixControlStyle.hover : "transparent"
                }
                Loader {
                    id: choiceIcon
                    x: 24
                    y: row.headerHeight + 8
                    width: 16
                    height: 16
                    active: !!row.modelData.icon
                    sourceComponent: runixIconComponent
                    onLoaded: {
                        item.name = Qt.binding(() => row.modelData.icon)
                        item.size = 16
                        item.color = Qt.binding(() => row.modelData.available
                            ? runixControlStyle.text : runixControlStyle.disabled)
                    }
                    Accessible.ignored: true
                }
                Text {
                    id: label
                    x: row.modelData.icon ? 48 : 24
                    y: row.headerHeight + 8
                    width: Math.max(0, parent.width - x - 16)
                    text: row.modelData.name + (root.showCodes && row.modelData.code ? " (" + row.modelData.code + ")" : "")
                    textFormat: Text.PlainText
                    wrapMode: Text.Wrap
                    color: row.modelData.available ? runixControlStyle.text : runixControlStyle.disabled
                    Accessible.ignored: true
                }
                Text {
                    id: description
                    x: label.x
                    y: label.y + label.implicitHeight + 4
                    width: label.width
                    visible: !root.embedded && !!row.modelData.description
                    text: row.modelData.description || ""
                    textFormat: Text.PlainText
                    wrapMode: Text.Wrap
                    color: runixControlStyle.secondary
                    Accessible.ignored: true
                }
                Text {
                    id: reason
                    x: label.x
                    y: description.visible ? description.y + description.implicitHeight + 4
                        : label.y + label.implicitHeight + 4
                    width: label.width
                    visible: !!row.modelData.reason
                    text: row.modelData.reason || ""
                    textFormat: Text.PlainText
                    wrapMode: Text.Wrap
                    color: runixControlStyle.text
                    Accessible.ignored: true
                }
                Loader {
                    x: 6
                    y: row.headerHeight + 8
                    width: 16; height: 16
                    active: root.currentId === row.modelData.id
                    sourceComponent: runixIconComponent
                    onLoaded: { item.name = "check"; item.size = 16; item.color = Qt.binding(() => row.modelData.available ? runixControlStyle.focus : runixControlStyle.disabled) }
                    Accessible.ignored: true
                }
                MouseArea {
                    id: mouse
                    y: row.headerHeight
                    width: parent.width
                    height: parent.height - y
                    hoverEnabled: true
                    onPressed: {
                        row.pressedId = row.modelData.id
                        row.pressedGeneration = String(root.snapshot.generation)
                        row.pressedProjection = root.projection
                    }
                    onReleased: {
                        if (containsMouse && row.pressedId === row.modelData.id)
                            root.invoke(row.pressedId, row.pressedGeneration, row.pressedProjection)
                        row.pressedId = ""
                    }
                    onCanceled: row.pressedId = ""
                    onDoubleClicked: mouse => { mouse.accepted = true }
                }
            }
            Text {
                anchors.centerIn: parent
                width: Math.max(0, parent.width - 16)
                visible: !root.rows.length
                text: root.emptyText
                textFormat: Text.PlainText
                wrapMode: Text.Wrap
                horizontalAlignment: Text.AlignHCenter
                color: runixControlStyle.secondary
            }
        }
    }
}
