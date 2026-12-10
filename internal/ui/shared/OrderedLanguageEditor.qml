import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import QtQuick.Window

Item {
    id: editor
    implicitWidth: body.implicitWidth
    implicitHeight: sectionLoader.implicitHeight
    property var languages: []
    property var choiceView: null
    property var operationView: null
    property var editState: null
    property bool busy: false
    property string anchorId: ""
    readonly property bool pickerOpen: !!picker.item && picker.item.opened
    readonly property var filteredChoiceSnapshot: {
        if (!choiceView) return ({generation: "", query: "", rows: []})
        const source = choiceView.snapshot
        const saved = editState ? editState.localValue : []
        return Object.assign({}, source, {rows: (source.rows || []).map(function(row) {
            if (saved.indexOf(row.id) < 0) return row
            return Object.assign({}, row, {available: false, reason: "Already preferred"})
        })})
    }
    property int observedChoiceCommits: 0
    property int observedOperations: 0
    property int commitCount: 0
    property string focusLanguageId: ""
    property var addControl: null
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
            picker_open: !!choice && choice.opened,
            picker_query: choice ? choice.query : "",
            picker_selected_id: choice ? choice.selectedId : "",
            choice_commits: choiceView ? Number(choiceView.snapshot.commits || 0) : 0,
            commit_count: commitCount,
            picker: choice ? choice.inspect() : null
        }
    }
    function requestOperation(action, id, index, focusId) {
        if (!editState || editState.pending || !operationView) return
        focusLanguageId = focusId || id
        operationView.apply(action, id, editState.committedValue.slice(), index)
    }

    Component {
        id: rowsComponent
        Loader {
            Layout.fillWidth: true
            sourceComponent: runixSettingsRowComponent
            onLoaded: {
                item.label = "Preferred languages"
                item.description = "Choose and order target languages for automatic selection."
                item.anchorId = Qt.binding(() => editor.anchorId)
                item.editorComponent = rowEditorComponent
                item.errorText = Qt.binding(() => editor.editState ? editor.editState.errorText : "")
                item.pending = Qt.binding(() => !!editor.editState && editor.editState.pending)
            }
        }
    }
    Component {
        id: rowEditorComponent
        ColumnLayout {
            spacing: runixControlStyle.spacing
            Loader {
                id: addButton
                Layout.fillWidth: true
                sourceComponent: runixButtonComponent
                onLoaded: {
                    item.text = "Add language"
                    item.objectName = "preferred-add"
                    item.editLifecycle = Qt.binding(() => editor.editState)
                    item.showActiveFocus = true
                    item.enabled = Qt.binding(() => !!editor.editState && !editor.editState.pending && !editor.busy)
                    item.Accessible.name = "Add language"
                    editor.addControl = item
                    item.clicked.connect(function() {
                        if (picker.item && picker.item.open()) editor.pickerOpened()
                    })
                }
            }
            ScrollView {
                Layout.fillWidth: true
                Layout.preferredHeight: Math.min(contentHeight, 360)
                Layout.minimumHeight: Math.min(contentHeight, 72)
                clip: true
                contentWidth: availableWidth
                ColumnLayout {
                    width: parent.width
                    spacing: 0
                    Repeater {
                        model: editor.editState ? editor.editState.localValue : []
                        delegate: ColumnLayout {
                            id: row
                            required property string modelData
                            required property int index
                            Layout.fillWidth: true
                            Layout.minimumWidth: 0
                            spacing: 2
                            RowLayout {
                                Layout.fillWidth: true
                                Label {
                                    Layout.maximumWidth: Math.max(0, row.width - codeLabel.implicitWidth - parent.spacing)
                                    Layout.minimumWidth: 0
                                    text: editor.languageName(row.modelData)
                                    color: runixControlStyle.text
                                    textFormat: Text.PlainText
                                    wrapMode: Text.Wrap
                                }
                                Label {
                                    id: codeLabel
                                    Layout.alignment: Qt.AlignLeft
                                    text: row.modelData
                                    color: runixControlStyle.secondary
                                    textFormat: Text.PlainText
                                }
                            }
                            RowLayout {
                                Layout.bottomMargin: runixControlStyle.spacing
                                spacing: runixControlStyle.spacing
                                Loader {
                                    sourceComponent: runixButtonComponent
                                    onLoaded: {
                                        item.text = "Move up"
                                        item.objectName = Qt.binding(() => "preferred-" + row.modelData + "-up")
                                        item.editLifecycle = Qt.binding(() => editor.editState)
                                        item.enabled = Qt.binding(() => row.index > 0 && !editor.editState.pending && !editor.busy)
                                        item.Accessible.name = Qt.binding(() => "Move " + editor.languageName(row.modelData) + " up")
                                        item.Accessible.description = Qt.binding(() => row.index > 0
                                            ? "Move this language earlier" : "This is already first")
                                        item.clicked.connect(function() {
                                            editor.requestOperation("move", row.modelData, row.index - 1)
                                        })
                                    }
                                }
                                Loader {
                                    sourceComponent: runixButtonComponent
                                    onLoaded: {
                                        item.text = "Move down"
                                        item.objectName = Qt.binding(() => "preferred-" + row.modelData + "-down")
                                        item.editLifecycle = Qt.binding(() => editor.editState)
                                        item.enabled = Qt.binding(() => row.index < editor.editState.localValue.length - 1
                                            && !editor.editState.pending && !editor.busy)
                                        item.Accessible.name = Qt.binding(() => "Move " + editor.languageName(row.modelData) + " down")
                                        item.Accessible.description = Qt.binding(() => row.index < editor.editState.localValue.length - 1
                                            ? "Move this language later" : "This is already last")
                                        item.clicked.connect(function() {
                                            editor.requestOperation("move", row.modelData, row.index + 1)
                                        })
                                    }
                                }
                                Loader {
                                    sourceComponent: runixButtonComponent
                                    onLoaded: {
                                        item.text = "Remove"
                                        item.showActiveFocus = true
                                        item.objectName = Qt.binding(() => "preferred-" + row.modelData + "-remove")
                                        item.editLifecycle = Qt.binding(() => editor.editState)
                                        item.enabled = Qt.binding(() => editor.editState.localValue.length > 1
                                            && !editor.editState.pending && !editor.busy)
                                        item.Accessible.name = Qt.binding(() => "Remove " + editor.languageName(row.modelData))
                                        item.Accessible.description = Qt.binding(() => item.enabled
                                            ? "Remove this language" : "At least one preferred language is required")
                                        item.clicked.connect(function() {
                                            editor.requestOperation("remove", row.modelData, undefined,
                                                editor.editState.localValue[row.index + 1]
                                                    || editor.editState.localValue[row.index - 1])
                                        })
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }
    }
    ColumnLayout {
        id: body
        anchors.fill: parent
        Loader {
            id: sectionLoader
            Layout.fillWidth: true
            Layout.fillHeight: true
            sourceComponent: runixSettingsSectionComponent
            onLoaded: {
                item.title = "Automatic target order"
                item.description = "Preferred languages are separate from the app display language."
                item.contentComponent = Qt.binding(() => rowsComponent)
            }
        }
    }
    Loader {
        id: picker
        anchors.fill: parent
        active: !!editor.choiceView
        sourceComponent: runixSearchableChoiceComponent
        onLoaded: {
            item.snapshot = Qt.binding(function() { return editor.filteredChoiceSnapshot })
            item.allowed = Qt.binding(() => !!editor.editState && !editor.busy && !editor.editState.pending)
            item.currentId = ""
            item.contextKey = "preferred-languages"
            item.title = "Add a preferred language"
            item.filterPlaceholder = "Search language names or codes"
            item.objectName = "preferred-language-picker"
            item.filterRequested.connect(query => editor.choiceView.filter(query))
            item.chosen.connect(function(id, generation) {
                editor.choiceView.choose(id, generation)
            })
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
    Connections {
        target: editor.editState
        function onPendingChanged() {
            if (!editor.editState || editor.editState.pending || !editor.focusLanguageId) return
            Qt.callLater(function() {
                const target = editor.focusLanguageId
                editor.focusLanguageId = ""
                let control = editor.findControl(editor, "preferred-" + target + "-remove")
                if (!control || !control.enabled) control = editor.addControl
                if (control && control.enabled) control.forceActiveFocus(Qt.TabFocusReason)
            })
        }
    }
}
