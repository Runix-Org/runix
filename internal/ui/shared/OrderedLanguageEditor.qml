import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import QtQuick.Window

Item {
    id: editor
    implicitWidth: body.implicitWidth
    implicitHeight: body.implicitHeight
    property Item pickerHost: editor
    property var languages: []
    property var choiceView: null
    property var operationView: null
    property var editState: null
    property bool busy: false
    readonly property bool inputLocked: busy || !!editState && editState.pending
    property string anchorId: ""
    readonly property bool pickerOpen: !!picker.item && picker.item.opened
    readonly property var filteredChoiceSnapshot: {
        if (!choiceView) return ({generation: "", query: "", rows: []})
        const source = choiceView.snapshot
        const saved = editState ? editState.localValue : []
        const used = new Set(saved)
        return Object.assign({}, source, {rows: (source.rows || []).filter(row => !used.has(row.id))})
    }
    property int observedChoiceCommits: 0
    property int observedOperations: 0
    property int commitCount: 0

    property bool pickerRequested: false
    property var addControl: null
    property var orderedList: null
    readonly property var filterControl: picker.item ? picker.item.searchFieldItem : null
    signal pickerOpened()

    function languageName(id) {
        const language = languages.find(item => item.id === id)
        if (!language) return id
        return language.nativeName && language.nativeName !== language.name
            ? language.name + " (" + language.nativeName + ")" : language.name
    }
    function findControl(parent, objectName) {
        for (const child of parent.children || []) {
            if (child.objectName === objectName) return child
            const found = findControl(child, objectName)
            if (found) return found
        }
        return null
    }
    function focusedLanguageID() {
        for (let item = editor.Window.activeFocusItem; item; item = item.parent) {
            const match = /^preferred-(.+)-(up|down|remove)$/.exec(item.objectName || "")
            if (match) return match[1]
        }
        return ""
    }
    function focusedLanguageAction() {
        for (let item = editor.Window.activeFocusItem; item; item = item.parent) {
            const match = /^preferred-(.+)-(up|down|remove)$/.exec(item.objectName || "")
            if (match) return match[2]
        }
        return "remove"
    }
    function openPicker() {
        if (!picker.item) {
            pickerRequested = true
            return
        }
        pickerRequested = false
        if (picker.item.open()) pickerOpened()
    }
    function closeChoice() {
        if (!picker.item || !picker.item.opened) return false
        picker.item.close(true)
        return true
    }
    function inspect() {
        const choice = picker.item
        return {
            ids: editState ? editState.localValue.slice() : [],
            committed_ids: editState ? editState.committedValue.slice() : [],
            pending: !!editState && editState.pending,
            error: editState ? editState.errorText : "",
            focused_language_id: focusedLanguageID(),
            focused_language_action: focusedLanguageAction(),
            picker_open: !!choice && choice.opened,
            picker_query: choice ? choice.query : "",
            picker_selected_id: choice ? choice.selectedId : "",
            choice_commits: choiceView ? Number(choiceView.snapshot.commits || 0) : 0,
            commit_count: commitCount,
            picker: choice ? choice.inspect() : null
        }
    }
    function requestOperation(action, id, index) {
        if (!editState || editState.pending || !operationView) return
        if (action === "add") orderedList.rememberFocus(id, "remove")
        operationView.apply(action, id, editState.committedValue.slice(), index)
    }

    Component {
        id: rowEditorComponent
        Loader {
            id: languageList
            sourceComponent: runixOrderedListComponent
            onLoaded: {
                item.items = Qt.binding(() => editor.editState ? editor.editState.localValue : [])
                item.labelFor = Qt.binding(() => id => editor.languageName(id))
                item.objectNamePrefix = "preferred"
                item.addText = "Add language"
                item.maximumHeight = 240
                item.minimumItems = 1
                item.showActiveFocus = true
                item.editLifecycle = Qt.binding(() => editor.editState)
                item.available = Qt.binding(() => !!editor.editState)
                item.inputPending = Qt.binding(() => editor.inputLocked)
                item.moveRequested.connect((id, index) => editor.requestOperation("move", id, index))
                item.removeRequested.connect(id => editor.requestOperation("remove", id))
                item.addRequested.connect(() => editor.openPicker())
                editor.orderedList = item
                editor.addControl = item.firstControl
            }
        }
    }
    Loader {
        id: body
        anchors.fill: parent
        sourceComponent: rowEditorComponent
    }
    Loader {
        id: picker
        parent: editor.pickerHost
        anchors.fill: parent
        z: 1
        active: !!editor.choiceView
        sourceComponent: runixSearchableChoiceComponent
        onLoaded: {
            item.snapshot = Qt.binding(function() { return editor.filteredChoiceSnapshot })
            item.allowed = Qt.binding(() => !!editor.editState && !editor.busy && !editor.editState.pending)
            item.currentId = ""
            item.contextKey = "preferred-languages"
            item.title = "Add a preferred language"
            item.showCodes = false
            item.filterPlaceholder = "Search language names or codes"
            item.objectName = "preferred-language-picker"
            item.filterRequested.connect(query => editor.choiceView.filter(query))
            item.chosen.connect(function(id, generation) {
                editor.choiceView.choose(id, generation)
            })
            if (editor.pickerRequested) editor.openPicker()
        }
    }
    Connections {
        target: editor.choiceView
        function onSnapshotChanged() {
            const snapshot = editor.choiceView.snapshot
            const commits = Number(snapshot.commits || 0)
            if (commits <= editor.observedChoiceCommits) return
            editor.observedChoiceCommits = commits
            const id = snapshot.chosen_id
            if (!id || editor.editState.localValue.indexOf(id) >= 0) return
            editor.requestOperation("add", id)
        }
    }
    Connections {
        target: editor.operationView
        function onSnapshotChanged() {
            const state = editor.operationView.snapshot
            const requests = Number(state.requests || 0)
            if (requests <= editor.observedOperations) return
            editor.observedOperations = requests
            const candidate = state.candidate || []
            if (JSON.stringify(candidate) === JSON.stringify(editor.editState.committedValue)) return
            editor.commitCount++
            editor.editState.activate(candidate)
        }
    }
}
