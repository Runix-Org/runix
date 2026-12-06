import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

Item {
    id: root
    property var owner: null
    property var info: ({id: "", rows: [], selected: "", source: "", state: "clean", busy: false})
    readonly property bool editorMode: !!owner && owner.currentScreen.type === "notes-editor"
    readonly property Item focusControl: editorMode && editor.item
        ? editor.item.preview ? editor.item.previewView : editor.item.sourceEditor : query.item
    readonly property string contextKey: JSON.stringify([info.id, info.selected, info.state,
        info.busy, info.query, info.revision, info.sequence, info.favorite, owner ? owner.aliasInfo.operation : 0])
    property var rows: []
    property string renderedRows: ""
    property string observedID: ""
    property int observedExit: 0
    property string observedDuplicate: ""
    property int leavingInstance: 0
    property string pendingCommand: ""
    property bool applying: false
    readonly property string targetID: editorMode ? String(info.id || "") : String(info.selected || "")
    readonly property string targetKey: editorMode ? String(info.key || "")
        : String((rows.find(row => row.id === targetID) || {}).key || "")
    readonly property bool targetSaved: !!targetID && (!editorMode || Number(info.revision) > 0)
    readonly property bool queryPending: !editorMode && !!query.item && query.item.text !== String(info.query || "")
    readonly property bool targetFavorite: editorMode ? !!info.favorite
        : !!(rows.find(row => row.id === targetID) || {}).favorite
    readonly property bool hasAlias: !!owner && !!((owner.aliasInfo.aliases || {})[targetKey])
    readonly property var actions: {
        const ready = !info.busy && !queryPending
        const values = []
        function action(id, label, enabled, role) {
            return {id: id, label: label, enabled: !!enabled, busy: !!info.busy, role: role || "",
                contextKey: root.contextKey}
        }
        if (!editorMode && targetID) values.push(action("open", "Open Note", ready, "primary"))
        values.push(action("create", "Create Note", ready))
        if (targetSaved) {
            values.push(action("duplicate", "Duplicate Note", ready))
            values.push(action(targetFavorite ? "unpin" : "pin",
                targetFavorite ? "Unpin from Favorites" : "Pin to Favorites", ready))
            values.push(action("alias", hasAlias ? "Edit Alias" : "Assign Alias", ready && owner.aliasInfo.known))
            if (hasAlias) values.push(action("remove-alias", "Remove Alias", ready && owner.aliasInfo.known))
        }
        if (editorMode) {
            values.push(action("mode", editor.item && editor.item.preview ? "Edit" : "Preview", ready))
            values.push(action("retry", info.state === "save_error" ? "Retry Save" : "Save Now", ready))
        }
        if (targetID) {
            values.push(action("copy-markdown", "Copy as Markdown", ready))
            values.push(action("copy-plain", "Copy as Plain Text", ready))
        }
        return values
    }

    Repeater {
        id: bridge
        model: notesState
        delegate: Item {
            readonly property var value: JSON.parse(model.snapshot)
            function send(value) { model.command = JSON.stringify(value) }
            onValueChanged: root.update(value)
            Component.onCompleted: root.update(value)
        }
    }
    function request(action, values) {
        if (!bridge.itemAt(0)) return false
        bridge.itemAt(0).send(Object.assign({action: action, id: targetID,
            instance: owner ? owner.currentScreen.id : 0}, values || ({})))
        return true
    }
    function update(value) {
        applying = true
        const wasBusy = !!info.busy
        info = value
        const encoded = JSON.stringify(value.rows || [])
        if (encoded !== renderedRows) {
            const oldIndex = Math.max(0, list.currentIndex)
            const oldY = list.contentY
            renderedRows = encoded
            rows = value.rows || []
            const index = rows.findIndex(row => row.id === value.selected)
            list.currentIndex = index >= 0 ? index : Math.min(oldIndex, rows.length - 1)
            list.contentY = Math.max(list.originY, Math.min(oldY,
                Math.max(list.originY, list.contentHeight - list.height)))
        } else list.currentIndex = rows.findIndex(row => row.id === value.selected)
        if (editor.item && observedID !== String(value.id || "")) {
            observedID = String(value.id || "")
            editor.item.preview = false
            editor.item.text = String(value.source || "")
        }
        applying = false
        const exit = Number(value.exitSequence || 0)
        if (exit !== observedExit) {
            observedExit = exit
            if (leavingInstance && owner.currentScreen.id === leavingInstance) {
                owner.popScreen(leavingInstance)
                leavingInstance = 0
                const command = pendingCommand
                pendingCommand = ""
                if (command) Qt.callLater(() => owner.requestNotesCommand(command))
            }
        } else if (wasBusy && !value.busy && leavingInstance) {
            leavingInstance = 0
            pendingCommand = ""
        }
        const duplicate = String(value.duplicateID || "")
        if (duplicate && duplicate !== observedDuplicate) {
            observedDuplicate = duplicate
            // Duplicate is committed; opening still goes through acknowledged activation.
            if (editorMode) {
                pendingCommand = "note:" + duplicate
                leave()
            } else owner.requestNoteOpen(duplicate)
        }
    }
    function leave() {
        if (!editorMode || info.busy) return false
        leavingInstance = owner.currentScreen.id
        owner.prepareConfirmation(owner)
        return request("leave")
    }
    function dispatch(id) {
        if (info.busy || queryPending) return false
        if (id === "open") return owner.requestNoteOpen(targetID)
        if (id === "create") {
            if (editorMode) { pendingCommand = "notes-create"; return leave() }
            return owner.requestNotesCommand("notes-create")
        }
        if (id === "mode") {
            if (!editor.item) return false
            editor.item.preview = !editor.item.preview
            return true
        }
        if (id === "alias" || id === "remove-alias") return owner.requestNoteAlias(targetID, id === "remove-alias")
        return request(id)
    }
    function move(delta) {
        if (!rows.length || info.busy) return
        const index = Math.max(0, Math.min(rows.length - 1, list.currentIndex + delta))
        request("select", {id: rows[index].id})
        list.currentIndex = index
        list.positionViewAtIndex(index, ListView.Contain)
    }
    function inspect() {
        const source = editor.item ? editor.item.sourceEditor : null
        return {id: info.id || "", selected: info.selected || "", state: info.state,
            busy: !!info.busy, error: info.error || "", query: info.query || "",
            rows: rows.map(row => ({id: row.id, title: row.title, section: row.section, favorite: row.favorite})),
            revision: info.revision || 0, mode: editor.item && editor.item.preview ? "preview" : "edit",
            cursor: source ? source.cursorPosition : 0, selection_start: source ? source.selectionStart : 0,
            selection_end: source ? source.selectionEnd : 0, can_undo: source ? source.canUndo : false,
            source_length: source ? source.length : 0, list_y: list.contentY,
            focused: owner && owner.activeFocusItem ? owner.activeFocusItem.objectName : ""}
    }
    Timer { id: queryDelay; interval: 150; onTriggered: root.request("query", {query: query.item.text}) }
    Shortcut {
        sequence: "Ctrl+S"; autoRepeat: false
        enabled: root.visible && root.editorMode && owner.actionInputAllowed && !owner.actionsPanel.opened
        onActivated: root.request("retry")
    }
    Shortcut {
        sequence: "Ctrl+N"; autoRepeat: false
        enabled: root.visible && owner.actionInputAllowed && !owner.actionsPanel.opened
        onActivated: root.dispatch("create")
    }
    ColumnLayout {
        anchors.fill: parent
        spacing: runixControlStyle.spacing
        Loader {
            id: query
            visible: !root.editorMode
            Layout.fillWidth: true
            sourceComponent: runixTextFieldComponent
            onLoaded: {
                item.objectName = "notes-query"
                item.placeholderText = "Search note titles, aliases and text"
                item.Accessible.name = "Search Notes"
                item.textEdited.connect(() => queryDelay.restart())
                item.Keys.pressed.connect(function(event) {
                    if (item.inputMethodComposing || event.modifiers !== Qt.NoModifier) return
                    if (event.key === Qt.Key_Down) { root.move(1); event.accepted = true }
                    else if (event.key === Qt.Key_Up) { root.move(-1); event.accepted = true }
                    else if (event.key === Qt.Key_Return || event.key === Qt.Key_Enter) {
                        if (!event.isAutoRepeat) root.dispatch("open")
                        event.accepted = true
                    }
                })
            }
        }
        Label {
            Layout.fillWidth: true
            visible: !!root.info.error
            text: root.info.error || ""
            textFormat: Text.PlainText
            color: runixControlStyle.text
            wrapMode: Text.Wrap
        }
        RowLayout {
            visible: root.editorMode
            Layout.fillWidth: true
            Loader {
                sourceComponent: runixButtonComponent
                onLoaded: {
                    item.objectName = "notes-mode"
                    item.text = Qt.binding(() => editor.item && editor.item.preview ? "Edit (Ctrl+E)" : "Preview (Ctrl+E)")
                    item.clicked.connect(() => root.dispatch("mode"))
                }
            }
            Label {
                Layout.fillWidth: true
                text: ({clean: "Saved", dirty: "Unsaved changes", saving: "Saving…", save_error: "Not saved. Retry or keep editing."})[root.info.state] || ""
                color: runixControlStyle.secondary
                textFormat: Text.PlainText
                wrapMode: Text.Wrap
            }
            Loader {
                visible: root.info.state === "save_error"
                sourceComponent: runixButtonComponent
                onLoaded: { item.objectName = "notes-retry"; item.text = "Retry"; item.clicked.connect(() => root.request("retry")) }
            }
        }
        Loader {
            id: editor
            visible: root.editorMode
            Layout.fillWidth: true
            Layout.fillHeight: true
            sourceComponent: runixMarkdownEditorComponent
            onLoaded: {
                item.sourceEditor.objectName = "notes-source"
                item.sourceEditor.Accessible.name = "Note Markdown"
                item.ownerID = Qt.binding(() => root.info.id || "")
                item.readOnly = Qt.binding(() => !!root.info.busy)
                item.textChanged.connect(function() {
                    if (!root.applying && root.editorMode) root.request("edit", {text: item.text})
                })
                item.linkActivated.connect(url => Qt.openUrlExternally(url))
                root.update(root.info)
            }
        }
        GridLayout {
            visible: !root.editorMode
            Layout.fillWidth: true
            Layout.fillHeight: true
            columns: width >= 760 ? 2 : 1
            rowSpacing: runixControlStyle.spacing
            columnSpacing: runixControlStyle.contentInset
            Item {
                Layout.fillWidth: true
                Layout.fillHeight: true
                Layout.preferredWidth: parent.columns === 2 ? 45 : 1
                Layout.preferredHeight: 1
                ListView {
                    id: list
                    objectName: "notes-results"
                    anchors.fill: parent
                    clip: true
                    model: root.rows
                    reuseItems: true
                    boundsBehavior: Flickable.StopAtBounds
                    ScrollBar.vertical: runixScrollBarComponent.createObject(null, {policy: ScrollBar.AsNeeded})
                    Keys.onPressed: function(event) {
                        if (event.key === Qt.Key_Down) { root.move(1); event.accepted = true }
                        else if (event.key === Qt.Key_Up) { root.move(-1); event.accepted = true }
                        else if (event.key === Qt.Key_Return || event.key === Qt.Key_Enter) {
                            if (!event.isAutoRepeat) root.dispatch("open")
                            event.accepted = true
                        }
                    }
                    delegate: Column {
                        id: noteRow
                        required property var modelData
                        required property int index
                        width: list.width
                        Label {
                            visible: noteRow.index === 0 || root.rows[noteRow.index - 1].section !== noteRow.modelData.section
                            height: visible ? implicitHeight + runixControlStyle.spacing : 0
                            text: noteRow.modelData.section || ""
                            color: runixControlStyle.secondary
                            font.pixelSize: runixControlStyle.resultSectionSize
                            textFormat: Text.PlainText
                        }
                        Loader {
                            width: parent.width
                            sourceComponent: runixResultRowComponent
                            onLoaded: {
                                item.title = Qt.binding(() => noteRow.modelData.title)
                                item.type = "Note"
                                item.iconSource = owner.notesIcon
                                item.pinned = Qt.binding(() => !!noteRow.modelData.favorite)
                                item.userAlias = Qt.binding(() => (owner.aliasInfo.aliases || {})[noteRow.modelData.key] || "")
                                item.selected = Qt.binding(() => root.info.selected === noteRow.modelData.id)
                                item.hovered = Qt.binding(() => pointer.containsMouse)
                            }
                            MouseArea {
                                id: pointer
                                anchors.fill: parent
                                hoverEnabled: true
                                onClicked: {
                                    root.request("select", {id: noteRow.modelData.id})
                                    query.item.forceActiveFocus()
                                }
                                onDoubleClicked: owner.requestNoteOpen(noteRow.modelData.id)
                            }
                        }
                    }
                }
                Loader {
                    anchors.fill: parent
                    visible: !root.rows.length
                    sourceComponent: runixEmptyStateComponent
                    onLoaded: {
                        item.kind = Qt.binding(() => root.info.busy ? "loading" : root.info.query ? "no-results" : "empty")
                        item.title = Qt.binding(() => root.info.busy ? "Loading notes" : root.info.query ? "No matching notes" : "No notes yet")
                        item.description = "Use Create Note in Actions or press Ctrl+N."
                    }
                }
            }
            Loader {
                Layout.fillWidth: true
                Layout.fillHeight: true
                Layout.preferredWidth: parent.columns === 2 ? 55 : 1
                Layout.preferredHeight: 1
                sourceComponent: root.info.selected ? runixMarkdownViewComponent : null
                onLoaded: {
                    item.text = Qt.binding(() => root.info.detail || "")
                    item.ownerID = Qt.binding(() => root.info.selected || "")
                    item.linkActivated.connect(url => Qt.openUrlExternally(url))
                }
            }
        }
        Loader {
            visible: !root.editorMode && !!root.info.hasMore
            sourceComponent: runixButtonComponent
            onLoaded: { item.text = "Load more"; item.clicked.connect(() => root.request("more")) }
        }
    }
}
