import QtQuick
import QtQuick.Controls
import QtQuick.Window

Popup {
    id: control
    property bool modalScrim: false
    property Item invokingFocusItem: null
    property bool restoreFocusOnClose: true
    property bool closing: false
    property var invokingEditor: null
    property var invokingScroll: []
    property int scrimFadeDuration: 0
    readonly property var owningWindow: parent ? parent.Window.window : null
    property Item fallbackFocus: owningWindow && owningWindow.transientFallbackFocus !== undefined
        ? owningWindow.transientFallbackFocus : null
    focus: true
    padding: 12
    Overlay.modal: Rectangle {
        property bool runixModalGuard: true
        color: runixControlStyle.scrim
        opacity: control.scrimFadeDuration > 0 ? (control.opened ? 1 : 0) : 1
        Behavior on opacity { NumberAnimation { duration: control.scrimFadeDuration } }
    }
    modal: modalScrim
    background: Rectangle {
        color: runixControlStyle.popup
        border.color: runixControlStyle.popupBorder
        border.width: 1
        radius: runixControlStyle.radius
    }
    onAboutToShow: {
        closing = false
        invokingFocusItem = owningWindow ? owningWindow.activeFocusItem : null
        const editor = invokingFocusItem
        invokingEditor = editor && editor.cursorPosition !== undefined ? {
            cursor: editor.cursorPosition, start: editor.selectionStart, end: editor.selectionEnd
        } : null
        const scroll = []
        for (let parent = editor ? editor.parent : null; parent; parent = parent.parent) {
            if (parent.contentY !== undefined && parent.contentX !== undefined)
                scroll.push({item: parent, x: parent.contentX, y: parent.contentY})
        }
        invokingScroll = scroll
    }
    onAboutToHide: closing = true
    function overlayFocusBlocked(target) {
        const overlay = owningWindow ? owningWindow.Overlay.overlay : null
        if (!overlay) return false
        let targetLayer = null
        for (let item = target; item; item = item.parent) {
            if (item.parent === overlay) {
                targetLayer = item
                break
            }
        }
        for (const child of overlay.children) {
            if (!child.visible || child === targetLayer) continue
            const tooltipContent = child.children.some(item => item.runixTooltipContent)
            if (tooltipContent) continue
            if (child.runixModalGuard) {
                if (!targetLayer) return true
            } else return true
        }
        return false
    }
    onClosed: {
        closing = false
        let target = restoreFocusOnClose && owningWindow && owningWindow.visible ? invokingFocusItem : null
        for (let item = target; item; item = item.parent)
            if (!item.visible || !item.enabled || item.Window.window !== owningWindow) target = null
        let restoreBlocked = overlayFocusBlocked(target)
        if (restoreBlocked) target = null
        if (!target && !restoreBlocked && restoreFocusOnClose && owningWindow && owningWindow.visible) {
            const fallback = fallbackFocus
            if (fallback && fallback.visible && fallback.enabled && fallback.Window.window === owningWindow)
                target = fallback
        }
        if (target) {
            target.forceActiveFocus()
            if (target === invokingFocusItem && invokingEditor) {
                if (invokingEditor.start !== invokingEditor.end) {
                    if (invokingEditor.cursor === invokingEditor.start)
                        target.select(invokingEditor.end, invokingEditor.start)
                    else target.select(invokingEditor.start, invokingEditor.end)
                } else target.cursorPosition = invokingEditor.cursor
                for (const scroll of invokingScroll) {
                    if (scroll.item) {
                        scroll.item.contentX = scroll.x
                        scroll.item.contentY = scroll.y
                    }
                }
            }
        }
        invokingFocusItem = null
        invokingEditor = null
        invokingScroll = []
    }
}
