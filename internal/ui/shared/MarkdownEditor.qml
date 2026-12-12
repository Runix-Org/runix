import Runix.Input 1.0
import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

ColumnLayout {
    id: root

    property alias text: sourceEditor.text
    property string ownerID: ""
    property bool preview: false
    property bool borderless: false
    property bool readOnly: false
    property bool formattingEnabled: true
    property bool insertionEnabled: false
    property bool previewShortcutEnabled: true
    readonly property alias sourceEditor: sourceEditor
    readonly property alias sourceViewport: sourceFlick
    signal linkActivated(string url)
    signal imagePasteRequested(int start, int end)
    readonly property alias previewView: previewLoader.item
    Component.onCompleted: runixMarkdownBridge.setData(
        runixMarkdownBridge.index(0, 0), sourceEditor, Qt.UserRole + 1)

    property int savedCursorPosition: 0
    property int savedSelectionStart: 0
    property int savedSelectionEnd: 0
    property real savedSourceScroll: 0
    property bool savedSelectionBackward: false

    function nativeEdit(start, end, before, after, active) {
        const index = runixMarkdownBridge.index(0, 0)
        if (!runixMarkdownBridge.setData(index,
                [sourceEditor, start, end, before, after, active], Qt.UserRole + 6)) return false
        return true
    }

    function insertMarkdown(value) {
        if (!insertionEnabled || readOnly || preview || sourceEditor.inputMethodComposing) return false
        const position = sourceEditor.cursorPosition
        if (!nativeEdit(position, position, value, "", position)) return false
        sourceEditor.cursorPosition = runixMarkdownBridge.data(
            runixMarkdownBridge.index(0, 0), Qt.UserRole + 7)
        return true
    }

    function replaceMarkdown(start, end, value) {
        if (!insertionEnabled || readOnly || sourceEditor.inputMethodComposing) return false
        const index = runixMarkdownBridge.index(0, 0)
        if (!runixMarkdownBridge.setData(index,
                [sourceEditor, start, end, value, "", start, true], Qt.UserRole + 6)) return false
        sourceEditor.cursorPosition = start + value.length
        return true
    }

    function insertLink() {
        if (!formattingEnabled || readOnly || preview || sourceEditor.inputMethodComposing) return
        const start = sourceEditor.selectionStart
        const end = sourceEditor.selectionEnd
        const active = sourceEditor.cursorPosition
        const hasSelection = start !== end
        const prefix = hasSelection ? "[" : "[text](url"
        const suffix = hasSelection ? "](url)" : ")"
        const urlStart = hasSelection ? end + 3 : start + 7
        if (!nativeEdit(start, end, prefix, suffix, active)) return
        sourceEditor.select(urlStart, urlStart + 3)
    }

    function continueList(event) {
        if (readOnly || preview || sourceEditor.inputMethodComposing
                || event.modifiers !== Qt.NoModifier
                || sourceEditor.selectionStart !== sourceEditor.selectionEnd) return false
        const cursor = sourceEditor.cursorPosition
        const text = sourceEditor.text
        if (cursor < text.length && text[cursor] !== "\n") return false
        const lineStart = text.lastIndexOf("\n", cursor - 1) + 1
        const lineEnd = cursor
        const line = text.slice(lineStart, lineEnd)
        const match = /^(\s*)([-+*]|\d{1,9}[.)])\s+(\[[ xX]\]\s+)?(.*)$/.exec(line)
        if (!match) return false
        const fenceOpen = /^ {0,3}(`{3,}|~{3,})/
        const fenceClose = /^ {0,3}(`{3,}|~{3,})\s*$/
        let fenceMarker = ""
        let fenceLength = 0
        let scan = 0
        while (scan < lineStart) {
            let end = text.indexOf("\n", scan)
            if (end < 0 || end > lineStart) end = lineStart
            const previousLine = text.slice(scan, end)
            const fence = fenceOpen.exec(previousLine)
            if (fence) {
                const marker = fence[1][0]
                const length = fence[1].length
                if (!fenceMarker) {
                    fenceMarker = marker
                    fenceLength = length
                } else if (marker === fenceMarker && length >= fenceLength
                        && fenceClose.test(previousLine)) {
                    fenceMarker = ""
                    fenceLength = 0
                }
            }
            scan = end + 1
        }
        if (fenceMarker) return false
        if (match[4].length === 0) {
            if (!nativeEdit(lineStart, lineEnd, "", "", cursor)) return false
            sourceEditor.cursorPosition = lineStart
            return true
        }
        const marker = /^\d/.test(match[2])
            ? (Number.parseInt(match[2], 10) + 1) + match[2].slice(-1) : match[2]
        const prefix = match[1] + marker + (match[3] ? " [ ] " : " ")
        if (!nativeEdit(cursor, cursor, "\n" + prefix, "", cursor)) return false
        sourceEditor.cursorPosition = runixMarkdownBridge.data(
            runixMarkdownBridge.index(0, 0), Qt.UserRole + 7)
        return true
    }

    function wrapSelection(before, after) {
        if (!formattingEnabled || readOnly || preview || sourceEditor.inputMethodComposing) return
        const start = sourceEditor.selectionStart
        const end = sourceEditor.selectionEnd
        const active = sourceEditor.cursorPosition
        if (!nativeEdit(start, end, before, after, active)) return
        const index = runixMarkdownBridge.index(0, 0)
        const innerStart = runixMarkdownBridge.data(index, Qt.UserRole + 7)
        const innerEnd = runixMarkdownBridge.data(index, Qt.UserRole + 8)
        const backwards = runixMarkdownBridge.data(index, Qt.UserRole + 9)
        sourceEditor.select(backwards ? innerEnd : innerStart, backwards ? innerStart : innerEnd)
    }

    onPreviewChanged: {
        if (preview) {
            savedCursorPosition = sourceEditor.cursorPosition
            savedSelectionStart = sourceEditor.selectionStart
            savedSelectionEnd = sourceEditor.selectionEnd
            savedSelectionBackward = savedCursorPosition === savedSelectionStart
                && savedSelectionStart !== savedSelectionEnd
            savedSourceScroll = sourceFlick.contentY
            previewView.forceActiveFocus()
        } else {
            const owner = ownerID
            Qt.callLater(function() {
                if (!root.visible || root.preview || owner !== root.ownerID) return
                if (savedSelectionStart !== savedSelectionEnd) {
                    sourceEditor.select(savedSelectionBackward ? savedSelectionEnd : savedSelectionStart,
                        savedSelectionBackward ? savedSelectionStart : savedSelectionEnd)
                } else sourceEditor.cursorPosition = savedCursorPosition
                sourceFlick.contentY = savedSourceScroll
                sourceEditor.forceActiveFocus()
            })
        }
    }

    Flickable {
        id: sourceFlick
        Layout.fillWidth: true
        Layout.fillHeight: true
        clip: true
        boundsBehavior: Flickable.StopAtBounds
        visible: !root.preview
        ScrollBar.vertical: runixScrollBarComponent.createObject(null,
            {policy: ScrollBar.AsNeeded})
        PhysicalShortcut {
            sequence: "Ctrl+E"
            enabled: root.previewShortcutEnabled && sourceEditor.activeFocus
                && !sourceEditor.inputMethodComposing
            onActivated: root.preview = true
        }
        PhysicalShortcut {
            sequence: "Ctrl+B"
            enabled: sourceEditor.activeFocus && root.formattingEnabled && !root.readOnly
                && !sourceEditor.inputMethodComposing
            onActivated: root.wrapSelection("**", "**")
        }
        PhysicalShortcut {
            sequence: "Ctrl+I"
            enabled: sourceEditor.activeFocus && root.formattingEnabled && !root.readOnly
                && !sourceEditor.inputMethodComposing
            onActivated: root.wrapSelection("*", "*")
        }
        PhysicalShortcut {
            sequence: "Ctrl+K"
            enabled: sourceEditor.activeFocus && root.formattingEnabled && !root.readOnly
                && !sourceEditor.inputMethodComposing
            onActivated: root.insertLink()
        }
        TextArea.flickable: TextArea {
            id: sourceEditor
            property color markdownForeground: runixControlStyle.foreground(sourceEditor)
            property color markdownAccent: activeAppearance.foregrounds["blue-text"]
            property color markdownSecondary: runixControlStyle.secondary
            property color markdownSurface: runixControlStyle.surface
            function refreshHighlighting() {
                runixMarkdownBridge.setData(runixMarkdownBridge.index(0, 0), sourceEditor, Qt.UserRole + 1)
            }
            onMarkdownForegroundChanged: refreshHighlighting()
            onMarkdownAccentChanged: refreshHighlighting()
            onMarkdownSecondaryChanged: refreshHighlighting()
            onMarkdownSurfaceChanged: refreshHighlighting()
            text: ""
            readOnly: root.readOnly
            visible: !root.preview
            wrapMode: TextEdit.Wrap
            selectByMouse: true
            persistentSelection: true
            textFormat: TextEdit.PlainText
            color: runixControlStyle.foreground(sourceEditor)
            selectionColor: activeAppearance.surfaces.selection
            selectedTextColor: runixControlStyle.selectedText
            palette.highlight: activeAppearance.surfaces.selection
            palette.highlightedText: runixControlStyle.selectedText
            placeholderTextColor: runixControlStyle.placeholder
            cursorDelegate: Rectangle {
                width: 1
                height: sourceEditor.cursorRectangle.height
                color: runixControlStyle.caret
                visible: sourceEditor.cursorVisible && sourceEditor.enabled && !sourceEditor.readOnly
            }
            padding: root.borderless ? runixControlStyle.contentInset : 14
            background: Rectangle {
                visible: !root.borderless
                radius: runixControlStyle.radius
                color: sourceEditor.readOnly ? "transparent" : runixControlStyle.surface
                border.width: 1
                border.color: !sourceEditor.enabled ? runixControlStyle.disabledBorder
                    : sourceEditor.activeFocus ? runixControlStyle.focus
                        : sourceEditor.hovered && !sourceEditor.readOnly
                            ? runixControlStyle.hoverBorder : runixControlStyle.fieldBorder
            }
            Keys.onShortcutOverride: event => {
                if (inputMethodComposing) event.accepted = true
            }
            Keys.onPressed: event => {
                if (root.insertionEnabled && !root.readOnly && !sourceEditor.inputMethodComposing
                        && event.matches(StandardKey.Paste)) {
                    root.imagePasteRequested(sourceEditor.selectionStart, sourceEditor.selectionEnd)
                    event.accepted = true
                    return
                }
                if (event.key === Qt.Key_Return || event.key === Qt.Key_Enter) {
                    if (root.continueList(event)) event.accepted = true
                    return
                }
            }
        }
    }

    Loader {
        id: previewLoader
        Layout.fillWidth: true
        Layout.fillHeight: true
        visible: root.preview
        sourceComponent: runixMarkdownViewComponent
        onLoaded: {
            item.insetDocument = Qt.binding(() => root.borderless)
            item.text = Qt.binding(function() { return root.text })
            item.ownerID = Qt.binding(function() { return root.ownerID })
            item.linkActivated.connect(url => root.linkActivated(url))
            item.modeToggleRequested.connect(() => {
                root.preview = false
                sourceEditor.forceActiveFocus()
            })
        }
    }
}
