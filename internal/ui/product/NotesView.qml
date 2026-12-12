import Runix.Input 1.0
import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

Item {
    id: root
    property var owner: null
    property var info: ({id: "", rows: [], selected: "", source: "", state: "clean", busy: false})
    readonly property bool editorMode: !!owner && owner.currentScreen.type === "notes-editor"
    readonly property bool trashMode: !!owner && owner.currentScreen.type === "notes-trash"
    readonly property Item focusControl: editorMode && editor.item
        ? editor.item.preview ? editor.item.previewView : titleFocused ? titleEditor : sourceEditor : queryEditor
    property bool titleFocused: true
    readonly property var titleEditor: titleField.item
    readonly property var sourceEditor: editor.item ? editor.item.sourceEditor : null
    readonly property var sourceViewport: editor.item ? editor.item.sourceViewport : null
    property bool findVisible: false
    property string findQuery: ""
    readonly property string currentTitle: titleEditor ? titleEditor.text : ""
    property int observedTitleErrorSequence: 0
    readonly property string contextKey: JSON.stringify([info.id, info.selected, info.trashSelected,
        selectedTrashRevision, rowsRevision, info.state, info.busy, info.trashBusy,
        info.trashDetailBusy, info.trashError, info.query, info.trashQuery,
        info.revision, info.retentionDays, info.sequence, info.favorite, info.imageBusy,
        editor.item ? editor.item.preview : false, owner ? owner.aliasInfo.operation : 0,
        editorMode ? "" : collectionToken])
    property var rows: []
    property string renderedRows: ""
    property string acceptedQuery: ""
    property int rowsRevision: 0
    property int queryIntentRevision: 0
    readonly property var queryEditor: query.item ? query.item.editor : null
    readonly property var list: collection.item ? collection.item.view : null
    readonly property var trashPreviewDocument: detailPreview.item ? detailPreview.item.document : null
    readonly property var rowKeys: rows.map(row => String(row.id))
    readonly property int selectedTrashRevision: {
        const selected = (info.trashRows || []).find(row => String(row.id) === String(info.trashSelected || ""))
        return selected ? Number(selected.revision) || 0 : 0
    }
    readonly property var sectionLabels: rows.map((row, index) =>
        index === 0 || rows[index - 1].section !== row.section ? String(row.section || "") : "")
    readonly property int selectedIndex: rowKeys.indexOf(String(targetID || ""))
    readonly property bool collectionInputAllowed: !!owner && root.visible && !editorMode
        && owner.active && (owner.currentScreen.type === "notes-list" || trashMode) && owner.actionInputAllowed
        && !owner.actionsPanel.opened && !info.busy && !info.trashBusy && !queryPending
    readonly property string collectionToken: JSON.stringify([owner ? owner.currentScreen.id : 0,
        queryEditor ? queryEditor.text : "", acceptedQuery, rowsRevision, queryIntentRevision])
    property string observedID: ""
    property int observedExit: 0
    property string observedDuplicate: ""
    property int leavingInstance: 0
    property int observedImageOperation: 0
    property int observedDelete: 0
    onVisibleChanged: if (!visible) request("cancel-image")
    onTrashModeChanged: if (!trashMode) request("trash-close")
    property int observedPasteText: 0
    property string pendingCommand: ""
    property bool applying: false
    readonly property string targetID: editorMode ? String(info.id || "")
        : trashMode ? String(info.trashSelected || "") : String(info.selected || "")
    readonly property string targetKey: editorMode ? String(info.key || "")
        : String((rows.find(row => row.id === targetID) || {}).key || "")
    readonly property bool targetSaved: !!targetID && (!editorMode || Number(info.revision) > 0)
    readonly property bool queryPending: !editorMode && !!queryEditor
        && (queryDelay.running || queryEditor.text !== String(trashMode ? info.trashQuery || "" : info.query || "")
            || String(trashMode ? info.trashQuery || "" : info.query || "")
                !== String(trashMode ? info.trashQuery || "" : info.acceptedQuery || ""))
    readonly property bool targetFavorite: !trashMode && (editorMode ? !!info.favorite
        : !!(rows.find(row => row.id === targetID) || {}).favorite)
    readonly property bool hasAlias: !!owner && !!((owner.aliasInfo.aliases || {})[targetKey])
    readonly property var actions: {
        const ready = !info.busy && !info.trashBusy && !queryPending
        const values = []
        function add(id, label, semantic, enabled, group, destructive) {
            values.push({id: id, label: label, enabled: !!enabled, busy: !!info.busy || !!info.trashBusy,
                role: id === "open" || id === "save" ? "primary" : "", destructive: !!destructive, semantic: semantic,
                shortcut: id === "save" ? "Ctrl+S" : id === "create" ? "Ctrl+N" : id === "mode" ? "Ctrl+E" : "",
                group: group || "", contextKey: root.contextKey})
        }
        if (trashMode) {
            if (targetID) {
                add("restore", "Restore Note", "restore", ready)
                add("purge", "Delete Permanently…", "delete", ready, "Maintenance", true)
            }
            add("empty-trash", "Empty Trash…", "delete", ready && (info.trashRows || []).length > 0, "Collection", true)
            add("retry-cleanup", "Retry Search History Cleanup", "refresh", ready, "Maintenance")
            return values
        }
        if (!editorMode && targetID) add("open", "Open Note", "open", ready)
        if (editorMode) {
            const preview = editor.item && editor.item.preview
            add("save", "Save Note", "save", ready && (info.dirty || !info.revision))
            add("mode", preview ? "Edit Note" : "Show Preview", preview ? "edit" : "preview", ready)
            const imageReady = ready && !info.imageBusy && editor.item && !preview
                && !editor.item.sourceEditor.inputMethodComposing
            add("add-image", "Add Image…", "create", imageReady)
            add("paste-image", "Paste Image", "paste", imageReady)
        }
        if (targetID) {
            add("copy-markdown", "Copy Markdown", "copy", ready)
            add("copy-plain", "Copy Plain Text", "copy", ready)
        }
        if (targetSaved) {
            add("duplicate", "Duplicate Note", "copy", ready)
            add(targetFavorite ? "unpin" : "pin", targetFavorite ? "Remove from Favorites" : "Add to Favorites",
                targetFavorite ? "unfavorite" : "favorite", ready, "Quick Access")
            add("alias", hasAlias ? "Edit Alias" : "Assign Alias", "alias", ready && owner.aliasInfo.known, "Quick Access")
            if (hasAlias) add("remove-alias", "Remove Alias", "removeAlias", ready && owner.aliasInfo.known, "Quick Access")
            add("delete", "Delete Note…", "delete", ready, "Maintenance", true)
        }
        add("create", "Create Note", "create", ready, "Collection")
        add("recently-deleted", "Open Recently Deleted", "history", ready, "Collection")
        return values
    }
    function invoke(id) {
        const value = owner.contextActions.find(action => action.id === id)
        return value && owner.dispatchContextAction(value, owner.actionContextKey)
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
            revision: editorMode ? Number(info.revision || 0)
                : Number(((rows.find(row => row.id === targetID) || {}).revision) || 0),
            instance: owner ? owner.currentScreen.id : 0}, values || ({})))
        return true
    }
    function update(value) {
        applying = true
        const wasBusy = !!info.busy || !!info.trashBusy
        const incomingRows = trashMode ? (value.trashRows || []) : (value.rows || [])
        const encoded = JSON.stringify(incomingRows)
        const accepted = trashMode ? String(value.trashQuery || "") : String(value.acceptedQuery || "")
        const queryChanged = !wasBusy && accepted !== acceptedQuery
        const rowsChanged = encoded !== renderedRows
        const previousSelected = rows.find(row => row.id === targetID)
        const selected = trashMode ? String(value.trashSelected || "") : String(value.selected || "")
        const nextSelected = incomingRows.find(row => row.id === selected)
        const revealMoved = previousSelected && nextSelected && previousSelected.id === nextSelected.id
            && previousSelected.favorite !== nextSelected.favorite
        if ((rowsChanged || queryChanged) && collection.item) collection.item.captureViewport()
        info = value
        if (rowsChanged || queryChanged) {
            renderedRows = encoded
            acceptedQuery = accepted
            rowsRevision++
            rows = incomingRows
            if (collection.item) {
                list.forceLayout()
                if (queryChanged) collection.item.beginning()
                else collection.item.restoreViewport()
                if (revealMoved) collection.item.revealSelection()
            }
        }
        if (editor.item && observedID !== String(value.id || "")) {
            observedImageOperation = 0
            observedID = String(value.id || "")
            findVisible = false
            findQuery = ""
            if (findField.item) findField.item.clear()
            editor.item.text = String(value.source || "")
            if (titleEditor) titleEditor.text = String(value.editorTitle || "")
            titleFocused = !value.revision
            editor.item.preview = !!value.id && !titleFocused
            if (value.id) Qt.callLater(root.focusCurrent)
        }
        const imageEdit = value.imageEdit
        if (editorMode && editor.item && imageEdit && observedImageOperation !== Number(imageEdit.operation)) {
            observedImageOperation = Number(imageEdit.operation)
            if (!editor.item.replaceMarkdown(Number(imageEdit.start), Number(imageEdit.end), imageEdit.text))
                request("image-rejected", {operation: imageEdit.operation})
            else request("image-applied", {operation: imageEdit.operation})
        }
        const pasteText = Number(value.pasteTextSequence || 0)
        if (pasteText !== observedPasteText) {
            observedPasteText = pasteText
            if (editorMode && editor.item) {
                applying = false
                editor.item.sourceEditor.paste()
                applying = true
            }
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
        const deleted = Number(value.deleteSequence || 0)
        if (deleted !== observedDelete) {
            observedDelete = deleted
            if (editorMode && owner.currentScreen.type === "notes-editor") owner.popScreen(owner.currentScreen.id)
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
    function focusCurrent() {
        if (editorMode && visible && focusControl && !owner.confirmationActive && !findVisible)
            focusControl.forceActiveFocus()
    }
    function closeFind() {
        if (!findVisible) return false
        findVisible = false
        if (sourceEditor) sourceEditor.forceActiveFocus()
        return true
    }
    function leave() {
        if (!editorMode || info.busy) return false
        leavingInstance = owner.currentScreen.id
        owner.prepareConfirmation(owner)
        return request("leave")
    }
    function dispatch(id) {
        if (info.busy || info.trashBusy || queryPending) return false
        if (id === "save") return request("save")
        if (id === "recently-deleted") return owner.openNotesTrash()
        if (id === "open") return owner.requestNoteOpen(targetID)
        if (id === "create") {
            if (editorMode) { pendingCommand = "notes-create"; return leave() }
            return owner.requestNotesCommand("notes-create")
        }
        if (id === "mode") {
            if (!editor.item) return false
            findVisible = false
            const restoreTitle = titleFocused && editor.item.preview
            editor.item.preview = !editor.item.preview
            if (restoreTitle) Qt.callLater(() => { if (root.editorMode && !editor.item.preview) titleEditor.forceActiveFocus() })
            return true
        }
        if (id === "add-image" || id === "paste-image") {
            if (!editor.item || editor.item.preview || info.imageBusy) return false
            const source = editor.item.sourceEditor
            return request(id, {start: source.selectionStart, end: source.selectionEnd})
        }
        if (id === "alias" || id === "remove-alias") return owner.requestNoteAlias(targetID, id === "remove-alias")
        if (id === "delete" || id === "purge" || id === "empty-trash") owner.prepareConfirmation(owner)
        return request(id)
    }
    function move(delta) {
        if (!collectionInputAllowed || !rows.length) return false
        const index = Math.max(0, Math.min(rows.length - 1, selectedIndex + delta))
        request(trashMode ? "trash-select" : "select", {id: rows[index].id})
        if (collection.item) collection.item.revealSelection(index)
        return true
    }
    function captureTarget(key) {
        return {id: String(key), token: collectionToken}
    }
    function openCaptured(captured) {
        if (!captured || !collectionInputAllowed || captured.token !== collectionToken
                || !rowKeys.includes(captured.id) || owner.launchInfo.busy) return false
        if (trashMode) return request("trash-select", {id: captured.id})
        request("select-open", {id: captured.id})
        return owner.requestNoteOpen(captured.id)
    }
    function primaryRequested() {
        return collectionInputAllowed && owner.actionHost.invokeRole("primary")
    }
    function presentation(model, index) {
        const value = model.modelData
        const accessories = []
        if (root.trashMode) {
            accessories.push({kind: "text", text: value.deleted_ms
                ? "Deleted " + new Date(Number(value.deleted_ms)).toLocaleString() : "Deleted"})
            return {key: String(value.id), title: value.title, section: "",
                iconSource: owner.notesIcon, badges: [], accessories: accessories}
        }
        const alias = (owner.aliasInfo.aliases || {})[value.key] || ""
        if (value.favorite) accessories.push({kind: "icon", name: "pin", accessibleText: "Pinned to Favorites"})
        return {key: String(value.id), title: value.title, section: value.section,
            iconSource: owner.notesIcon,
            badges: alias ? [{text: alias.replace(/ /g, "␣"), accessibleText: "Alias: " + alias}] : [],
            accessories: accessories}
    }
    function captureViewState() {
        return {query: queryEditor ? queryEditor.text : "", selected: String(info.selected || ""),
            index: selectedIndex, anchor: collection.item ? collection.item.captureViewport() : null}
    }
    function restoreViewState(saved) {
        if (!saved || editorMode || !collection.item) return
        const index = rowKeys.indexOf(saved.selected)
        const nearest = index >= 0 ? index : Math.min(Math.max(0, saved.index), rows.length - 1)
        if (nearest >= 0 && rows[nearest].id !== info.selected) request("select", {id: rows[nearest].id})
        collection.item.viewportAnchor = saved.anchor
        collection.item.restoreViewport()
    }
    function inspect() {
        const source = editor.item ? editor.item.sourceEditor : null
        const trashDocument = trashPreviewDocument
        const trashHTML = detailPreview.item ? detailPreview.item.renderedHTML : ""
        return {id: info.id || "", selected: info.selected || "", state: info.state,
            busy: !!info.busy, error: info.error || "", query: info.query || "",
            row_count: rows.length, trash: trashMode, trash_query: info.trashQuery || "",
            trash_selected: info.trashSelected || "", trash_busy: !!info.trashBusy,
            trash_purge_pending: !!info.purgePending, trash_cleanup_pending: !!info.cleanupPending,
            trash_detail_busy: !!info.trashDetailBusy, trash_error: info.trashError || "",
            trash_rows: trashMode ? rows.slice(0, 100).map(row => ({id: row.id, title: row.title,
                deleted_ms: row.deleted_ms || 0, revision: row.revision || 0})) : [],
            retention_days: info.retentionDays || 0, retention_ready: !!info.retentionReady,
            retention_busy: !!info.retentionBusy, retention_error: info.retentionError || "",
            trash_document_object: trashDocument ? trashDocument.objectName : "",
            trash_document_read_only: trashDocument ? trashDocument.readOnly : false,
            trash_selection_start: trashDocument ? trashDocument.selectionStart : 0,
            trash_selection_end: trashDocument ? trashDocument.selectionEnd : 0,
            trash_preview_images: (trashHTML.match(/<img /g) || []).length,
            image_input: info.imageInput || "", image_busy: !!info.imageBusy, image_error: info.imageError || "",
            preview_images: editor.item && editor.item.preview && editor.item.previewView
                ? (editor.item.previewView.renderedHTML.match(/<img /g) || []).length : 0,
            revision: info.revision || 0, dirty: !!info.dirty,
            title_error: info.titleError || "", find_visible: findVisible,
            mode: editor.item && editor.item.preview ? "preview" : "edit",
            cursor: source ? source.cursorPosition : 0, selection_start: source ? source.selectionStart : 0,
            selection_end: source ? source.selectionEnd : 0, can_undo: source ? source.canUndo : false,
            can_redo: source ? source.canRedo : false,
            source_length: source ? source.length : 0, list_y: list ? list.contentY : 0,
            collection: collection.item ? collection.item.inspect() : null,
            focused: owner && owner.activeFocusItem ? owner.activeFocusItem.objectName : ""}
    }
    Timer { id: queryDelay; interval: 150; onTriggered: root.request(trashMode ? "trash-query" : "query", {query: queryEditor.text}) }
    function openFind() {
        if (editor.item && editor.item.preview) editor.item.preview = false
        findVisible = true
        Qt.callLater(() => { if (findField.item) findField.item.forceActiveFocus() })
    }
    function findNext() {
        if (!sourceEditor || !findQuery.length) return false
        if (editor.item.preview) editor.item.preview = false
        const source = sourceEditor.text
        const start = sourceEditor.selectionEnd > sourceEditor.selectionStart
            ? sourceEditor.selectionEnd : sourceEditor.cursorPosition
        let index = source.indexOf(findQuery, start)
        if (index < 0) index = source.indexOf(findQuery, 0)
        if (index < 0) return false
        sourceEditor.select(index, index + findQuery.length)
        sourceEditor.forceActiveFocus()
        return true
    }
    function focusTitle() {
        if (!titleEditor) return
        Qt.callLater(function() {
            if (!root.editorMode || !root.titleEditor || !root.info.titleError) return
            if (editor.item && editor.item.preview) {
                editor.item.preview = false
                Qt.callLater(root.focusTitle)
                return
            }
            if (owner.confirmationActive) { titleFocusDelay.restart(); return }
            root.titleEditor.forceActiveFocus()
            root.titleEditor.selectAll()
        })
    }
    onEditorModeChanged: {
        if (!editorMode) {
            findVisible = false
            titleFocusDelay.stop()
            request("cancel-image")
        }
        else Qt.callLater(root.focusCurrent)
    }
    onInfoChanged: {
        const sequence = Number(info.titleErrorSequence || 0)
        if (sequence !== observedTitleErrorSequence) {
            observedTitleErrorSequence = sequence
            focusTitle()
        }
    }
    Timer { id: titleFocusDelay; interval: 50; repeat: true; onTriggered: {
        if (!owner.confirmationActive) {
            stop()
            root.focusTitle()
        }
    } }
    PhysicalShortcut {
        sequence: "Ctrl+E"
        enabled: root.visible && root.editorMode && owner.actionInputAllowed && !owner.actionsPanel.opened
            && !owner.dataEditingPaused
        onActivated: root.invoke("mode")
    }
    PhysicalShortcut {
        sequence: "Ctrl+F"
        enabled: root.visible && root.editorMode && owner.actionInputAllowed && !owner.actionsPanel.opened
            && !owner.dataEditingPaused
        onActivated: root.openFind()
    }
    PhysicalShortcut {
        sequence: "Ctrl+S"
        enabled: root.visible && root.editorMode && owner.actionInputAllowed && !owner.actionsPanel.opened
            && !owner.dataEditingPaused
        onActivated: root.invoke("save")
    }
    PhysicalShortcut {
        sequence: "Ctrl+N"
        enabled: root.visible && !root.trashMode && owner.actionInputAllowed && !owner.actionsPanel.opened
            && !owner.dataEditingPaused
        onActivated: root.invoke("create")
    }
    ColumnLayout {
        anchors.fill: parent
        spacing: runixControlStyle.spacing
        Loader {
            id: query
            visible: !root.editorMode
            Layout.fillWidth: true
            Layout.leftMargin: -runixControlStyle.contentInset
            Layout.rightMargin: -runixControlStyle.contentInset
            sourceComponent: runixCollectionQueryComponent
            onLoaded: {
                item.editor.objectName = Qt.binding(() => root.trashMode ? "notes-trash-query" : "notes-query")
                item.placeholderText = Qt.binding(() => root.trashMode
                    ? "Search recently deleted notes" : "Search note titles, aliases and text")
                item.editor.Accessible.name = Qt.binding(() => root.trashMode ? "Search recently deleted notes" : "Search Notes")
                item.text = Qt.binding(() => String(root.trashMode ? root.info.trashQuery || "" : root.info.query || ""))
                item.inputAllowed = Qt.binding(() => !!owner && root.visible && !root.editorMode
                    && owner.active && owner.actionInputAllowed && !owner.actionsPanel.opened)
                item.queryEdited.connect(() => queryDelay.restart())
                item.editor.textChanged.connect(() => root.queryIntentRevision++)
                item.moveRequested.connect(delta => root.move(delta))
                item.pageRequested.connect(delta => root.move(delta * 6))
                item.primaryRequested.connect(() => root.primaryRequested())
            }
        }
        Label {
            Layout.fillWidth: true
            visible: !!(root.trashMode ? root.info.trashError : root.info.error)
            text: root.trashMode ? root.info.trashError || "" : root.info.error || ""
            textFormat: Text.PlainText
            color: runixControlStyle.text
            wrapMode: Text.Wrap
        }
        Label {
            objectName: "notes-retention-disclosure"
            Layout.fillWidth: true
            visible: root.trashMode
            text: !root.info.retentionReady
                ? root.info.retentionError || "Notes retention is unavailable."
                : Number(root.info.retentionDays) === 0 ? "Notes retention: Never"
                : "Notes retention: " + Number(root.info.retentionDays) + " days"
            textFormat: Text.PlainText
            color: runixControlStyle.secondary
            wrapMode: Text.Wrap
        }
        Loader {
            id: imageProgressDelay
            visible: false
            active: !!root.info.imageBusy
            sourceComponent: runixControlStyle.progressDelay
        }
        Label {
            Layout.fillWidth: true
            visible: root.editorMode && (!!root.info.imageError
                || !!imageProgressDelay.item && imageProgressDelay.item.elapsed)
            text: root.info.imageError || (imageProgressDelay.item && imageProgressDelay.item.elapsed
                ? "Preparing images…" : "")
            textFormat: Text.PlainText
            color: runixControlStyle.secondary
            wrapMode: Text.Wrap
        }
        RowLayout {
            visible: root.editorMode
            Layout.fillWidth: true
            Layout.topMargin: runixControlStyle.spacing
            Loader {
                id: titleField
                Layout.fillWidth: true
                visible: !editor.item || !editor.item.preview
                Layout.minimumWidth: 0
                sourceComponent: runixTextFieldComponent
                onLoaded: {
                    item.objectName = "notes-title"
                    item.placeholderText = "Note title"
                    item.background = null
                    item.leftPadding = 0
                    item.rightPadding = 0
                    item.font.pixelSize = runixControlStyle.headingSize
                    item.font.bold = true
                    item.Accessible.name = "Note title"
                    item.errorText = Qt.binding(() => String(root.info.titleError || ""))
                    item.activeFocusChanged.connect(() => { if (item.activeFocus) root.titleFocused = true })
                    item.readOnly = Qt.binding(() => !!root.info.busy || !!owner && owner.dataEditingPaused)
                    item.text = String(root.info.editorTitle || "")
                    item.KeyNavigation.tab = Qt.binding(() => root.sourceEditor)
                    item.accepted.connect(() => root.sourceEditor && root.sourceEditor.forceActiveFocus())
                    item.textChanged.connect(() => {
                        if (root.editorMode && !root.applying) root.request("title", {text: item.text})
                    })
                }
            }
            Label {
                Layout.fillWidth: true
                id: previewTitle
                visible: !!editor.item && editor.item.preview
                Layout.minimumWidth: 0
                Layout.preferredHeight: titleField.implicitHeight
                verticalAlignment: Text.AlignVCenter
                elide: Text.ElideRight
                text: root.currentTitle
                textFormat: Text.PlainText
                font.pixelSize: runixControlStyle.headingSize
                font.bold: true
                color: runixControlStyle.text
                HoverHandler { id: titleHover }
                Loader {
                    active: titleHover.hovered && previewTitle.truncated
                    sourceComponent: runixToolTipComponent
                    onLoaded: {
                        item.parent = previewTitle
                        item.text = root.currentTitle
                        item.width = Math.min(item.implicitWidth, root.width)
                        item.open()
                    }
                }
            }
            Loader {
                sourceComponent: runixButtonComponent
                onLoaded: {
                    item.objectName = "notes-mode"
                    item.iconOnly = true
                    item.iconName = Qt.binding(() => editor.item && editor.item.preview ? "pencil" : "eye")
                    item.Accessible.name = Qt.binding(() => editor.item && editor.item.preview ? "Edit Note" : "Show Preview")
                    item.clicked.connect(() => root.invoke("mode"))
                    item.showActiveFocus = true
                }
                id: modeButton
                Loader {
                    active: !!modeButton.item && modeButton.item.hovered
                    sourceComponent: runixToolTipComponent
                    onLoaded: {
                        item.parent = modeButton.item
                        item.text = Qt.binding(() => modeButton.item.Accessible.name + " (Ctrl+E)")
                        item.open()
                    }
                }
            }
        }
        Loader {
            visible: root.editorMode && (!editor.item || !editor.item.preview) && !!root.info.titleError
            Layout.fillWidth: true
            sourceComponent: runixFieldErrorComponent
            onLoaded: {
                item.objectName = "notes-title-error"
                item.text = Qt.binding(() => String(root.info.titleError || ""))
            }
        }
        RowLayout {
            visible: root.editorMode && root.findVisible
            Layout.fillWidth: true
            Loader {
                id: findField
                Layout.fillWidth: true
                sourceComponent: runixTextFieldComponent
                onLoaded: {
                    item.objectName = "notes-find"
                    item.placeholderText = "Find in Markdown"
                    item.Accessible.name = "Find in Markdown"
                    item.text = root.findQuery
                    item.textChanged.connect(() => root.findQuery = item.text)
                    item.accepted.connect(() => root.findNext())
                }
            }
            Loader {
                sourceComponent: runixButtonComponent
                onLoaded: {
                    item.text = "Next"
                    item.clicked.connect(() => root.findNext())
                }
            }
            Loader {
                sourceComponent: runixButtonComponent
                onLoaded: {
                    item.text = "Close"
                    item.clicked.connect(() => {
                        root.findVisible = false
                        if (root.sourceEditor) root.sourceEditor.forceActiveFocus()
                    })
                }
            }
        }
        Rectangle {
            visible: root.editorMode
            Layout.fillWidth: true
            Layout.leftMargin: -runixControlStyle.contentInset
            Layout.rightMargin: -runixControlStyle.contentInset
            implicitHeight: 1
            color: runixControlStyle.separator
        }
        Loader {
            id: editor
            visible: root.editorMode
            Layout.topMargin: -runixControlStyle.spacing
            Layout.leftMargin: -runixControlStyle.contentInset
            Layout.rightMargin: -runixControlStyle.contentInset
            Layout.fillWidth: true
            Layout.fillHeight: true
            sourceComponent: runixMarkdownEditorComponent
            onLoaded: {
                item.sourceEditor.objectName = "notes-source"
                item.borderless = true
                item.sourceEditor.activeFocusChanged.connect(() => {
                    if (item.sourceEditor.activeFocus) root.titleFocused = false
                })
                item.sourceEditor.Accessible.name = "Note Markdown"
                item.previewShortcutEnabled = false
                item.previewView.modeShortcutEnabled = false
                item.ownerID = Qt.binding(() => root.info.id || "")
                item.readOnly = Qt.binding(() => !!root.info.busy || !!owner && owner.dataEditingPaused)
                item.insertionEnabled = true
                item.imagePasteRequested.connect((start, end) => root.request("paste", {start: start, end: end}))
                item.sourceEditor.inputMethodComposingChanged.connect(function() {
                    if (item.sourceEditor.inputMethodComposing) root.request("cancel-image")
                })
                item.textChanged.connect(function() {
                    if (!root.applying && root.editorMode) root.request("edit", {text: item.text})
                })
                item.linkActivated.connect(url => defaultBrowserState.setData(
                    defaultBrowserState.index(0, 0),
                    JSON.stringify({action: "open-url", url: url}), Qt.UserRole + 2))
                root.update(root.info)
            }
        }
        GridLayout {
            visible: !root.editorMode
            Layout.leftMargin: -runixControlStyle.contentInset
            Layout.rightMargin: -runixControlStyle.contentInset
            Layout.fillWidth: true
            Layout.fillHeight: true
            columns: width >= 480 ? 2 : 1
            rowSpacing: runixControlStyle.spacing
            columnSpacing: runixControlStyle.contentInset
            Item {
                Layout.fillWidth: true
                Layout.fillHeight: true
                Layout.preferredWidth: parent.columns === 2 ? 45 : 1
                Layout.preferredHeight: 1
                Loader {
                    id: collection
                    anchors.fill: parent
                    sourceComponent: runixCollectionListComponent
                    onLoaded: {
                        item.view.objectName = Qt.binding(() => root.trashMode ? "notes-trash-results" : "notes-results")
                        item.sourceModel = Qt.binding(() => root.rows)
                        item.rowKeys = Qt.binding(() => root.rowKeys)
                        item.sectionLabels = Qt.binding(() => root.sectionLabels)
                        item.selectedKey = Qt.binding(() => String(root.trashMode
                            ? root.info.trashSelected || "" : root.info.selected || ""))
                        item.selectedIndex = Qt.binding(() => root.selectedIndex)
                        item.inputAllowed = Qt.binding(() => root.collectionInputAllowed)
                        item.validityToken = Qt.binding(() => root.collectionToken)
                        item.mapRow = root.presentation
                        item.captureTarget = root.captureTarget
                        item.activateTarget = root.openCaptured
                        item.moveTarget = root.move
                        item.primaryRequested.connect(root.primaryRequested)
                        item.keyRouter = function(event, editor) {
                            return query.item ? query.item.routeKey(event, editor) : false
                        }
                    }
                }
                Loader {
                    anchors.fill: parent
                    visible: !root.rows.length
                    sourceComponent: runixEmptyStateComponent
                    onLoaded: {
                        item.kind = Qt.binding(() => (root.trashMode ? root.info.trashBusy : root.info.busy)
                            ? "loading" : (root.trashMode ? root.info.trashQuery : root.info.query) ? "no-results" : "empty")
                        item.title = Qt.binding(() => (root.trashMode ? root.info.trashBusy : root.info.busy)
                            ? "Loading notes"
                            : (root.trashMode ? root.info.trashQuery : root.info.query)
                                ? "No matching notes" : root.trashMode ? "Trash is empty" : "No notes yet")
                        item.description = Qt.binding(() => root.trashMode
                            ? "Deleted notes are kept according to your Notes retention setting."
                            : "Use Create Note in Actions or press Ctrl+N.")
                    }
                }
            }
            Loader {
                id: detailPreview
                visible: !!(root.trashMode ? root.info.trashSelected : root.info.selected)
                Layout.fillWidth: true
                Layout.fillHeight: true
                Layout.preferredWidth: parent.columns === 2 ? 55 : 1
                Layout.preferredHeight: 1
                sourceComponent: root.trashMode ? (root.info.trashSelected ? runixMarkdownViewComponent : null)
                    : root.info.selected ? runixMarkdownViewComponent : null
                onLoaded: {
                    item.objectName = root.trashMode ? "notes-trash-preview" : "notes-preview"
                    item.document.objectName = root.trashMode ? "notes-trash-document" : "notes-document"
                    item.text = Qt.binding(() => root.trashMode ? root.info.trashDetail || "" : root.info.detail || "")
                    item.ownerID = Qt.binding(() => root.trashMode
                        ? root.info.trashSelected || "" : root.info.selected || "")
                    item.linkActivated.connect(url => defaultBrowserState.setData(
                        defaultBrowserState.index(0, 0),
                        JSON.stringify({action: "open-url", url: url}), Qt.UserRole + 2))
                }
            }
        }
        Loader {
			visible: !root.editorMode && (root.trashMode ? !!root.info.trashMore : !!root.info.hasMore)
            sourceComponent: runixButtonComponent
            onLoaded: {
                item.objectName = "notes-load-more"
                item.text = "Load more"
                item.enabled = Qt.binding(() => root.collectionInputAllowed)
                item.clicked.connect(() => root.request("more"))
            }
        }
    }
}
