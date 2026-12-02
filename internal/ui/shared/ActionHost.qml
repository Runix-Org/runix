import QtQuick
import QtQuick.Window

Item {
    id: root
    property var host: null
    property var rawContextActions: host ? host.rawContextActions : []
    property string actionInteraction: host ? host.actionInteraction : "list"
    property string actionContextKey: host ? host.actionContextKey : ""
    property bool contextualInputAllowed: host ? host.contextualInputAllowed : true
    property Item actionsPanel: host ? host.actionsPanel : null
    readonly property var actions: compose(rawContextActions)

    function compose(values) {
        if (!Array.isArray(values)) return []
        return values.map(function(value) {
            const descriptor = Object.assign({visible: true, role: ""}, value, {context: actionContextKey})
            if (descriptor.role) descriptor.shortcut = binding(descriptor.role).hint
            return descriptor
        })
    }

    function binding(role) {
        if (role === "actions") return {sequences: ["Alt+A", "Alt+Ф"], hint: "Alt+A"}
        if (role !== "primary" && role !== "secondary" || actionInteraction === "settings")
            return {sequences: [], hint: ""}
        if (actionInteraction === "form") return role === "primary"
            ? {sequences: ["Ctrl+Enter", "Ctrl+Return"], hint: "Ctrl+Enter"}
            : {sequences: ["Ctrl+Shift+Enter", "Ctrl+Shift+Return"], hint: "Ctrl+Shift+Enter"}
        return role === "primary"
            ? {sequences: ["Enter", "Return"], hint: "Enter"}
            : {sequences: ["Ctrl+Enter", "Ctrl+Return"], hint: "Ctrl+Enter"}
    }

    function currentHost() {
        return !!host && host.visible && contextualInputAllowed
    }

    function dispatch(captured, key) {
        if (!captured || !currentHost() || actionsPanel && actionsPanel.opened) return false
        if (key !== undefined && key !== actionContextKey || captured.context !== actionContextKey) return false
        const current = actions.find(function(action) { return action.id === captured.id })
        if (!current || !current.visible || !current.enabled || current.busy) return false
        if (captured.contextKey !== undefined && captured.contextKey !== current.contextKey) return false
        if (captured.actionRevision !== undefined && captured.actionRevision !== current.actionRevision) return false
        if (captured.notificationRevision !== undefined
                && captured.notificationRevision !== current.notificationRevision) return false
        if (!host.executeContextAction) return false
        return !!host.executeContextAction(current, captured)
    }

    function invokeRole(role) {
        const action = actions.find(function(value) { return value.visible && value.role === role })
        return action ? dispatch(action, actionContextKey) : false
    }

    function keyboardHost() {
        return currentHost() && Window.window && Window.window.active
    }

    function handleKey(event) {
        if (!event || !keyboardHost() || actionsPanel && actionsPanel.opened) return false
        const key = event.key
        if (key !== Qt.Key_Return && key !== Qt.Key_Enter) return false
        const modifiers = event.modifiers & ~Qt.KeypadModifier
        let role = ""
        if (actionInteraction === "form") {
            if (modifiers === (Qt.ControlModifier | Qt.ShiftModifier)) role = "secondary"
            else if (modifiers === Qt.ControlModifier) role = "primary"
        } else if (actionInteraction !== "settings") {
            if (modifiers === Qt.NoModifier && (key === Qt.Key_Return || key === Qt.Key_Enter)) role = "primary"
            else if (modifiers === Qt.ControlModifier && (key === Qt.Key_Return || key === Qt.Key_Enter)) role = "secondary"
        }
        if (!role) return false
        event.accepted = true
        if (!event.isAutoRepeat) invokeRole(role)
        return true
    }

    function toggleActions() {
        if (!currentHost() || !actionsPanel) return false
        actionsPanel.toggle()
        return true
    }

    Shortcut {
        sequences: root.binding("primary").sequences.filter(value => value.indexOf("Ctrl+") === 0)
        context: Qt.WindowShortcut
        autoRepeat: false
        enabled: root.keyboardHost() && !(root.actionsPanel && root.actionsPanel.opened)
        onActivated: root.invokeRole("primary")
    }
    Shortcut {
        sequences: root.binding("secondary").sequences.filter(value => value.indexOf("Ctrl+") === 0)
        context: Qt.WindowShortcut
        autoRepeat: false
        enabled: root.keyboardHost() && !(root.actionsPanel && root.actionsPanel.opened)
        onActivated: root.invokeRole("secondary")
    }
    Shortcut {
        sequences: root.binding("actions").sequences
        context: Qt.WindowShortcut
        enabled: root.keyboardHost()
        autoRepeat: false
        onActivated: root.toggleActions()
    }
}
