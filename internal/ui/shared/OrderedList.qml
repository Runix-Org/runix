import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

Item {
    id: control
    property var items: []
    property var labelFor: id => String(id)
    property string objectNamePrefix: "ordered-list"
    property string addText: "Add"
    property int maximumHeight: 240
    property int minimumItems: 0
    property bool inputPending: false
    property bool available: true
    property bool showActiveFocus: false
    property var editLifecycle: null
    readonly property Item firstControl: addControl.item
    signal moveRequested(string id, int index)
    signal removeRequested(string id, string nextFocusId)
    signal addRequested()

    implicitWidth: body.implicitWidth
    implicitHeight: body.implicitHeight
    property string focusId: ""
    property string focusAction: ""
    property int dropIndex: -1
    property int dragFrom: -1
    function rememberFocus(id, action) {
        focusId = id
        focusAction = action
        Qt.callLater(restoreFocus)
    }
    function restoreFocus() {
        if (inputPending || !focusAction) return
        const row = rows.itemAt(items.indexOf(focusId))
        let target = row ? row.button(focusAction) : null
        if (row && (!target || !target.enabled))
            target = row.button(focusAction === "up" ? "down" : "up")
        if (!target || !target.enabled) target = firstControl
        focusAction = ""
        if (target && target.enabled) target.forceActiveFocus(Qt.TabFocusReason)
    }
    onInputPendingChanged: if (!inputPending) Qt.callLater(restoreFocus)
    function move(row, index) {
        rememberFocus(row.entryId, index < row.index ? "up" : "down")
        moveRequested(row.entryId, index)
    }
    function reveal(row) {
        const view = listView.contentItem
        const y = row.mapToItem(view.contentItem, 0, 0).y
        if (y < view.contentY) view.contentY = y
        else if (y + row.height > view.contentY + view.height) view.contentY = y + row.height - view.height
    }
    component ActionButton: Loader {
        id: action
        required property Item entry
        required property string kind
        required property string label
        required property string icon
        required property bool allowed
        signal activated()
        sourceComponent: runixButtonComponent
        onLoaded: {
            item.objectName = Qt.binding(() => control.objectNamePrefix + "-" + entry.entryId + "-" + kind)
            item.text = label
            item.iconName = icon
            item.iconOnly = true
            item.implicitWidth = runixControlStyle.fieldHeight
            item.implicitHeight = runixControlStyle.fieldHeight
            item.showActiveFocus = Qt.binding(() => control.showActiveFocus)
            item.editLifecycle = Qt.binding(() => control.editLifecycle)
            item.inputPending = Qt.binding(() => control.inputPending)
            item.available = Qt.binding(() => control.available && action.allowed)
            item.Accessible.name = Qt.binding(() => action.label + ": " + entry.name)
            item.clicked.connect(action.activated)
        }
    }
    ColumnLayout {
        id: body
        anchors.fill: parent
        spacing: runixControlStyle.settingsDescriptionGap
        ScrollView {
            id: listView
            Layout.fillWidth: true
            Layout.preferredHeight: Math.min(listColumn.implicitHeight, control.maximumHeight)
            visible: control.items.length > 0
            clip: true
            contentWidth: availableWidth
            contentHeight: listColumn.implicitHeight
            ScrollBar.vertical: runixScrollBarComponent.createObject(null)
            Column {
                id: listColumn
                width: Math.max(0, listView.availableWidth - listView.effectiveScrollBarWidth)
                Repeater {
                    id: rows
                    model: control.items.length
                    delegate: FocusScope {
                        id: row
                        required property int index
                        readonly property string entryId: control.items[index] || ""
                        readonly property string name: control.labelFor(entryId)
                        width: listColumn.width
                        height: actions.implicitHeight
                        onActiveFocusChanged: if (activeFocus) control.reveal(row)
                        function button(kind) { return kind === "up" ? up.item : kind === "down" ? down.item : remove.item }
                        RowLayout {
                            id: actions
                            anchors.fill: parent
                            spacing: runixControlStyle.settingsDescriptionGap
                            Label {
                                Layout.fillWidth: true
                                Layout.fillHeight: true
                                Layout.minimumWidth: 0
                                text: row.name
                                color: runixControlStyle.text
                                textFormat: Text.PlainText
                                verticalAlignment: Text.AlignVCenter
                                elide: Text.ElideRight
                                MouseArea {
                                    anchors.fill: parent
                                    enabled: control.available && !control.inputPending && control.items.length > 1
                                    cursorShape: pressed ? Qt.ClosedHandCursor : Qt.OpenHandCursor
                                    preventStealing: true
                                    property real startY: 0
                                    onPressed: mouse => { startY = mouse.y }
                                    onPositionChanged: mouse => {
                                        if (!pressed || (control.dragFrom < 0 && Math.abs(mouse.y - startY)
                                                < Qt.styleHints.startDragDistance)) return
                                        control.dragFrom = row.index
                                        const p = mapToItem(listView, mouse.x, mouse.y)
                                        const q = mapToItem(listColumn, mouse.x, mouse.y)
                                        const hit = listView.contains(p) ? listColumn.childAt(q.x, q.y) : null
                                        control.dropIndex = hit && hit.index !== undefined ? hit.index : -1
                                    }
                                    onReleased: {
                                        const dest = control.dropIndex
                                        control.dragFrom = control.dropIndex = -1
                                        if (dest >= 0 && dest !== row.index) control.move(row, dest)
                                    }
                                    onCanceled: control.dragFrom = control.dropIndex = -1
                                }
                            }
                            ActionButton {
                                id: up
                                entry: row; kind: "up"; label: "Move up"; icon: "chevron-up"
                                allowed: row.index > 0
                                onActivated: control.move(row, row.index - 1)
                            }
                            ActionButton {
                                id: down
                                entry: row; kind: "down"; label: "Move down"; icon: "chevron-down"
                                allowed: row.index < control.items.length - 1
                                onActivated: control.move(row, row.index + 1)
                            }
                            ActionButton {
                                id: remove
                                entry: row; kind: "remove"; label: "Remove"; icon: "circle-x"
                                allowed: control.items.length > control.minimumItems
                                onActivated: {
                                    const next = control.items[row.index + 1] || control.items[row.index - 1] || ""
                                    control.rememberFocus(next, "remove")
                                    control.removeRequested(row.entryId, next)
                                }
                            }
                        }
                        Rectangle {
                            visible: control.dropIndex === row.index && control.dragFrom !== row.index
                            width: parent.width; height: 2
                            y: control.dragFrom < row.index ? parent.height - height : 0
                            color: runixControlStyle.focus
                        }
                    }
                }
            }
        }
        Loader {
            id: addControl
            Layout.alignment: Qt.AlignLeft
            sourceComponent: runixButtonComponent
            onLoaded: {
                item.iconName = "plus"
                item.text = Qt.binding(() => control.addText)
                item.objectName = Qt.binding(() => control.objectNamePrefix + "-add")
                item.editLifecycle = Qt.binding(() => control.editLifecycle)
                item.available = Qt.binding(() => control.available)
                item.inputPending = Qt.binding(() => control.inputPending)
                item.showActiveFocus = Qt.binding(() => control.showActiveFocus)
                item.Accessible.name = Qt.binding(() => control.addText)
                item.clicked.connect(control.addRequested)
            }
        }
    }
}
