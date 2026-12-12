import QtQuick
import QtQuick.Controls
import QtQuick.Window
Item {
    id: root
    anchors.fill: parent
    property var actions: []
    property var host: null
    property string contextKey: ""
    property bool allowed: true
    property Item fallbackFocus: null
    property real bottomInset: 0
    property bool opened: false
    readonly property string searchText: searchField.item ? searchField.item.text : ""
    readonly property int selectedIndex: selectedActionId.length ? visibleActions.findIndex(a => a.id === selectedActionId) : -1
    signal triggered(var action, string contextKey)

    property string selectedActionId: ""
    property string capturedContext: ""
    property Item capturedFocus: null
    property var capturedEditor: null
    property var capturedScroll: []
    property var openingIds: []

    function revisionsMatch(captured, current) {
        return (captured.notificationRevision === undefined
                || captured.notificationRevision === current.notificationRevision)
            && (captured.actionRevision === undefined || captured.actionRevision === current.actionRevision)
            && (captured.contextKey === undefined || captured.contextKey === current.contextKey)
    }
    function eligible(action) { return action && action.visible !== false && action.enabled && !action.busy }
    function matches(action) { return String(action.label || "").toLocaleLowerCase().indexOf(searchText.toLocaleLowerCase()) >= 0 }
    readonly property var visibleActions: actions.filter(a => a.visible !== false && matches(a))
    function selectFirst() {
        const found = visibleActions.find(a => eligible(a))
        selectedActionId = found ? found.id : ""
    }
    function open() {
        if (!allowed || opened) return
        capturedContext = contextKey
        capturedFocus = activeWindow && activeWindow.activeFocusItem ? activeWindow.activeFocusItem : null
        const editor = capturedFocus
        capturedEditor = editor && editor.cursorPosition !== undefined ? {
            cursor: editor.cursorPosition, start: editor.selectionStart, end: editor.selectionEnd
        } : null
        const scroll = []
        for (let parent = editor ? editor.parent : null; parent; parent = parent.parent) {
            if (parent.contentY !== undefined && parent.contentX !== undefined)
                scroll.push({item: parent, x: parent.contentX, y: parent.contentY})
        }
        capturedScroll = scroll
        openingIds = actions.filter(a => a.visible !== false).map(a => a.id)
        if (searchField.item) searchField.item.text = ""
        selectFirst()
        opened = true
        if (searchField.item) searchField.item.forceActiveFocus()
    }
    function close(restore) {
        if (restore === undefined) restore = true
        if (!opened) return
        opened = false
        if (restore) {
            const invoking = capturedFocus && capturedFocus.visible && capturedFocus.enabled
                && capturedFocus.Window.window === activeWindow ? capturedFocus : null
            const target = invoking || fallbackFocus
            if (target && target.visible && target.enabled && target.Window.window === activeWindow) {
                target.forceActiveFocus()
                if (invoking && capturedEditor) {
                    if (capturedEditor.start !== undefined && capturedEditor.start !== capturedEditor.end) {
                        if (capturedEditor.cursor === capturedEditor.start)
                            target.select(capturedEditor.end, capturedEditor.start)
                        else target.select(capturedEditor.start, capturedEditor.end)
                    } else target.cursorPosition = capturedEditor.cursor
                }
                if (invoking) for (const scroll of capturedScroll) if (scroll.item) {
                    scroll.item.contentX = scroll.x
                    scroll.item.contentY = scroll.y
                }
            }
            if (!invoking && target) Qt.callLater(function() {
                if (!root.opened && root.allowed && target.visible && target.enabled
                        && target.Window.window === root.activeWindow) target.forceActiveFocus()
            })
        }
        capturedFocus = null
        capturedEditor = null
        capturedScroll = []
        selectedActionId = ""
        openingIds = []
    }
    function toggle() { if (opened) close(); else open() }
    function handleEscape(event) {
        if (event.key !== Qt.Key_Escape || !opened) return false
        if (searchField.item && searchField.item.inputMethodComposing) return false
        close(true)
        event.accepted = true
        return true
    }
    function invoke(action) {
        if (!opened || capturedContext !== contextKey || !allowed || !action || openingIds.indexOf(action.id) < 0) return false
        const current = actions.find(a => a.id === action.id)
        if (!current || !eligible(current) || !revisionsMatch(action, current)) return false
        const context = capturedContext
        close(true)
        if (host) return host.dispatch(action, context)
        triggered(action, context)
        return true
    }
    function inspect() {
        const geometry = activeWindow ? panel.mapToItem(activeWindow.contentItem, 0, 0) : panel
        return { opened: opened, query: searchText, selectedIndex: selectedIndex, context: Qt.md5(capturedContext),
            x: geometry.x, y: geometry.y, width: panel.width, height: panel.height,
            rows: visibleActions.map(a => ({ id: a.id, label: a.label, shortcut: a.shortcut || "",
                group: a.group || "", icon: a.icon || "runix-icon:arrow-right",
                enabled: !!a.enabled, busy: !!a.busy, destructive: !!a.destructive })) }
    }
    onContextKeyChanged: if (opened && contextKey !== capturedContext) close(allowed)
    onAllowedChanged: if (opened && !allowed) close(false)
    onVisibleActionsChanged: if (selectedIndex < 0 || !eligible(visibleActions[selectedIndex])) selectFirst()
    property var activeWindow: root.Window.window

    MouseArea {
        anchors.fill: parent
        visible: root.opened
        z: 10
        onPressed: mouse => { mouse.accepted = true; root.close() }
    }
    Rectangle {
        id: panel
        objectName: "context-actions-panel"
        z: 11
        visible: root.opened
        width: Math.min(360, root.width)
        implicitHeight: 2 * content.anchors.margins + searchField.height + content.spacing
            + Math.max(36, root.visibleActions.reduce(function(total, action, index) {
                const group = String(action.group || "")
                return total + 36 + (group && (index === 0 || root.visibleActions[index - 1].group !== group) ? 24 : 0)
            }, 0))
        height: Math.min(implicitHeight, Math.max(0, root.height - root.bottomInset - 8))
        anchors.right: parent.right
        anchors.bottom: parent.bottom
        anchors.bottomMargin: root.bottomInset
        color: runixControlStyle.popup
        border.color: runixControlStyle.popupBorder
        border.width: 1
        Accessible.role: Accessible.Pane
        MouseArea { anchors.fill: parent; z: 0; onPressed: mouse => { mouse.accepted = true } }
        Column {
            id: content
            anchors.fill: parent
            anchors.margins: 8
            spacing: 6
            Loader {
                id: searchField
                objectName: "actions-search"
                sourceComponent: runixTextFieldComponent
                width: parent.width
                onLoaded: {
                    item.search = true
                    item.objectName = "actions-search"
                    item.placeholderText = "Search actions"
                    item.Accessible.name = "Search actions"
                    item.textChanged.connect(() => root.selectFirst())
                    item.KeyNavigation.tab = listView
                    item.KeyNavigation.backtab = listView
                    item.Keys.pressed.connect(event => {
                        if (searchField.item && searchField.item.inputMethodComposing) return
                        if (root.handleEscape(event)) return
                        if (event.isAutoRepeat && [Qt.Key_Down, Qt.Key_Up, Qt.Key_Return, Qt.Key_Enter].includes(event.key)) {
                            event.accepted = true; return
                        }
                        if (event.key === Qt.Key_Down || event.key === Qt.Key_Up) {
                            const choices = root.visibleActions.filter(a => root.eligible(a))
                            if (choices.length) {
                                let index = choices.findIndex(a => a.id === root.selectedActionId)
                                index = (index + (event.key === Qt.Key_Down ? 1 : choices.length - 1)) % choices.length
                                root.selectedActionId = choices[index].id
                                listView.positionViewAtIndex(root.visibleActions.findIndex(a => a.id === root.selectedActionId), ListView.Contain)
                            }
                            event.accepted = true
                        } else if (event.key === Qt.Key_Return || event.key === Qt.Key_Enter) {
                            const action = root.visibleActions.find(a => a.id === root.selectedActionId)
                            if ((event.modifiers & ~Qt.KeypadModifier) === Qt.NoModifier && root.eligible(action))
                                root.invoke(action)
                            event.accepted = true
                        }
                    })
                }
            }
            ListView {
                id: listView
                objectName: "actions-list"
                model: root.visibleActions
                width: parent.width
                height: Math.max(0, parent.height - searchField.height - parent.spacing)
                interactive: contentHeight > height
                boundsBehavior: Flickable.StopAtBounds
                clip: true
                activeFocusOnTab: true
                Accessible.role: Accessible.List
                Accessible.name: "Actions"
                KeyNavigation.tab: searchField.item
                KeyNavigation.backtab: searchField.item
                Keys.onPressed: event => {
                    if (searchField.item && searchField.item.inputMethodComposing) return
                    if (root.handleEscape(event)) return
                    if (event.isAutoRepeat && [Qt.Key_Down, Qt.Key_Up, Qt.Key_Return, Qt.Key_Enter].includes(event.key)) {
                        event.accepted = true; return
                    }
                    if (event.key === Qt.Key_Down || event.key === Qt.Key_Up) {
                        const choices = root.visibleActions.filter(a => root.eligible(a))
                        if (choices.length) {
                            let index = choices.findIndex(a => a.id === root.selectedActionId)
                            index = (index + (event.key === Qt.Key_Down ? 1 : choices.length - 1)) % choices.length
                            root.selectedActionId = choices[index].id
                            listView.positionViewAtIndex(root.visibleActions.findIndex(a => a.id === root.selectedActionId), ListView.Contain)
                        }
                        event.accepted = true
                    } else if (event.key === Qt.Key_Return || event.key === Qt.Key_Enter) {
                        const action = root.visibleActions.find(a => a.id === root.selectedActionId)
                        if ((event.modifiers & ~Qt.KeypadModifier) === Qt.NoModifier && root.eligible(action))
                            root.invoke(action)
                        event.accepted = true
                    }
                }
                ScrollBar.vertical: runixScrollBarComponent.createObject(listView, { orientation: Qt.Vertical })
                delegate: Item {
                    id: row
                    required property int index
                    required property var modelData
                    property string group: String(modelData.group || "")
                    readonly property bool startsGroup: group.length > 0 && index >= 0
                        && (index === 0 || root.visibleActions[index - 1]?.group !== group)
                    width: listView.width
                    height: 36 + (startsGroup ? 24 : 0)
                    Accessible.role: Accessible.Button
                    enabled: root.eligible(modelData)
                    Accessible.onPressAction: root.invoke(modelData)
                    Accessible.name: String(modelData.label || "") + (modelData.shortcut ? ", " + modelData.shortcut : "")
                    Text {
                        x: 10; y: 0; height: 24
                        visible: row.startsGroup
                        text: row.group
                        verticalAlignment: Text.AlignVCenter
                        color: runixControlStyle.secondary
                        font.pixelSize: 11
                        textFormat: Text.PlainText
                    }
                    Rectangle {
                        x: 0; y: row.startsGroup ? 24 : 0
                        width: parent.width; height: 36
                        color: row.modelData.id === root.selectedActionId ? runixControlStyle.selectedRow
                            : root.eligible(row.modelData) && mouse.containsMouse ? runixControlStyle.hover : "transparent"
                    }
                    Row {
                        anchors.left: parent.left; anchors.right: parent.right
                        anchors.top: parent.top; anchors.bottom: parent.bottom
                        anchors.topMargin: row.startsGroup ? 24 : 0
                        anchors.leftMargin: 10; anchors.rightMargin: 8; spacing: 8
                        Loader {
                            id: actionIcon
                            anchors.verticalCenter: parent.verticalCenter
                            width: 18; height: 18
                            sourceComponent: runixIconComponent
                            onLoaded: {
                                item.source = Qt.binding(() => row.modelData.icon || "runix-icon:arrow-right")
                                item.size = 18
                                item.color = Qt.binding(() => !root.eligible(row.modelData) ? runixControlStyle.disabled
                                    : row.modelData.destructive ? runixControlStyle.errorIcon : runixControlStyle.icon)
                            }
                            Accessible.ignored: true
                        }
                        Text {
                            width: Math.max(0, parent.width - actionIcon.width - parent.spacing
                                - (keycap.visible ? keycap.width + parent.spacing : 0))
                            anchors.verticalCenter: parent.verticalCenter
                            text: String(row.modelData.label || "")
                            textFormat: Text.PlainText; elide: Text.ElideRight
                            color: !root.eligible(row.modelData) ? runixControlStyle.disabled
                                : row.modelData.destructive ? runixControlStyle.error : runixControlStyle.text
                            Accessible.ignored: true
                        }
                        Loader {
                            id: keycap
                            anchors.verticalCenter: parent.verticalCenter
                            sourceComponent: runixKeycapsComponent
                            visible: !!row.modelData.shortcut
                            onLoaded: {
                                item.text = Qt.binding(() => row.modelData.shortcut || "")
                                item.compact = true
                                item.enabled = Qt.binding(() => root.eligible(row.modelData))
                            }
                        }
                    }
                    MouseArea {
                        id: mouse
                        anchors.fill: parent
                        anchors.topMargin: row.startsGroup ? 24 : 0
                        enabled: root.eligible(row.modelData)
                        hoverEnabled: true
                        onClicked: root.invoke(row.modelData)
                        onPressed: root.selectedActionId = row.modelData.id
                        onDoubleClicked: function(event) { event.accepted = true }
                    }
                }
            }
        }
    }
}
