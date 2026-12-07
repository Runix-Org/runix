import QtQuick
import QtQuick.Controls
import QtQuick.Window

FocusScope {
    id: root
    default property alias content: column.data
    readonly property alias contentItem: column
    readonly property alias focusControl: viewport
    readonly property alias scrollView: viewport
    property real contentInset: runixControlStyle.detailInset
    property real contentSpacing: runixControlStyle.formRowSpacing
    function initialFocus() { viewport.forceActiveFocus(Qt.OtherFocusReason) }
    function scrollTo(value) {
        viewport.contentY = Math.max(0, Math.min(value, viewport.contentHeight - viewport.height))
    }
    function revealFocus(target) {
        if (!target || !visible || (target.focusReason !== Qt.TabFocusReason
                && target.focusReason !== Qt.BacktabFocusReason)) return
        let inside = false
        for (let item = target.parent; item; item = item.parent)
            if (item === column) { inside = true; break }
        if (!inside) return
        const top = target.mapToItem(viewport.contentItem, 0, 0).y
        if (top < viewport.contentY) scrollTo(top)
        else if (top + target.height > viewport.contentY + viewport.height)
            scrollTo(top + target.height - viewport.height)
    }
    Connections {
        target: root.Window.window
        function onActiveFocusItemChanged() { root.revealFocus(root.Window.window.activeFocusItem) }
    }
    Flickable {
        id: viewport
        anchors.fill: parent
        clip: true
        focus: true
        activeFocusOnTab: false
        contentWidth: width
        contentHeight: column.height > 0 ? column.height + 2 * root.contentInset : 0
        boundsBehavior: Flickable.StopAtBounds
        flickableDirection: Flickable.VerticalFlick
        ScrollBar.vertical: runixScrollBarComponent.createObject(null, {policy: ScrollBar.AsNeeded})
        Keys.onPressed: function(event) {
            // Non-Tab-stop text and the viewport must not restart traversal at the window root.
            if (root.Window.window && (event.key === Qt.Key_Tab || event.key === Qt.Key_Backtab)
                    && !(event.modifiers & ~Qt.ShiftModifier)) {
                const current = root.Window.window.activeFocusItem
                const forward = event.key === Qt.Key_Tab && !(event.modifiers & Qt.ShiftModifier)
                const next = current ? current.nextItemInFocusChain(forward) : null
                if (next && next !== current) {
                    next.forceActiveFocus(forward ? Qt.TabFocusReason : Qt.BacktabFocusReason)
                    event.accepted = true
                }
                return
            }
            if (!root.Window.window || root.Window.window.activeFocusItem !== viewport
                    || event.modifiers !== Qt.NoModifier) return
            let next = contentY
            if (event.key === Qt.Key_Down) next += runixControlStyle.fieldHeight
            else if (event.key === Qt.Key_Up) next -= runixControlStyle.fieldHeight
            else if (event.key === Qt.Key_PageDown) next += height
            else if (event.key === Qt.Key_PageUp) next -= height
            else if (event.key === Qt.Key_Home) next = 0
            else if (event.key === Qt.Key_End) next = contentHeight
            else return
            root.scrollTo(next)
            event.accepted = true
        }
        Column {
            id: column
            x: root.contentInset
            y: root.contentInset
            width: Math.max(0, viewport.width - 2 * root.contentInset)
            spacing: root.contentSpacing
        }
    }
}
