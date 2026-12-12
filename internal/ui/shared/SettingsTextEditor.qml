import QtQuick

Loader {
    id: editor
    property var editState: null
    property string label: ""
    readonly property var field: item
    signal revealRequested(var target)
    sourceComponent: runixTextFieldComponent
    onLoaded: {
        item.editLifecycle = Qt.binding(function() { return editor.editState })
        item.Accessible.name = Qt.binding(function() { return editor.label })
        item.text = Qt.binding(function() { return editor.editState ? String(editor.editState.localValue) : "" })
        item.errorText = Qt.binding(function() { return editor.editState ? editor.editState.visibleError : "" })
        item.available = Qt.binding(() => !!editor.editState)
        item.inputPending = Qt.binding(function() { return !!editor.editState && editor.editState.pending })
    }
    Connections {
        target: editor.item
        function onTextEdited() { if (editor.editState) editor.editState.edit(editor.item.text) }
        function onEditingFinished() {
            if (editor.editState && !editor.item.inputMethodComposing) editor.editState.finish()
        }
        function onActiveFocusChanged() {
            if (editor.item.activeFocus && (editor.item.focusReason === Qt.TabFocusReason
                    || editor.item.focusReason === Qt.BacktabFocusReason)) editor.revealRequested(editor.item)
        }
    }
}
