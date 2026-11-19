import QtQuick
import QtQuick.Controls
import QtQuick.Window

Popup {
    id: control
    property bool modalScrim: false
    property Item invokingFocusItem: null
    property bool restoreFocusOnClose: true
    property bool closing: false
    property int scrimFadeDuration: 0
    readonly property var owningWindow: parent ? parent.Window.window : null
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
    onAboutToShow: { closing = false; invokingFocusItem = owningWindow ? owningWindow.activeFocusItem : null }
    onAboutToHide: closing = true
    onClosed: {
        closing = false
        let target = restoreFocusOnClose && owningWindow && owningWindow.visible ? invokingFocusItem : null
        for (let item = target; item; item = item.parent)
            if (!item.visible || !item.enabled) target = null
        const overlay = owningWindow ? owningWindow.Overlay.overlay : null
        if (overlay) for (const child of overlay.children)
            if (child.visible && child.runixModalGuard) target = null
        if (target) target.forceActiveFocus()
        invokingFocusItem = null
    }
}
