import Runix.Input 1.0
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

    readonly property var icons: ({
        open: "external-link", details: "info", preview: "eye", edit: "pencil", copy: "copy", create: "plus",
        favorite: "star", unfavorite: "star-off", alias: "tag", removeAlias: "minus",
        hotkey: "keyboard", removeHotkey: "keyboard-off", reset: "rotate-ccw", configure: "settings",
        refresh: "refresh-cw", delete: "trash-2", move: "folder", read: "check", dismiss: "x",
        history: "history", save: "save", pin: "pin", unpin: "pin-off", swap: "arrow-left-right",
        search: "search", disable: "ban", folder: "folder", play: "play", back: "chevron-left",
        clear: "eraser", check: "check", language: "languages", export: "upload", import: "download",
        link: "link", use: "arrow-right", restore: "rotate-ccw", restart: "refresh-cw",
        paste: "clipboard-paste", compare: "table-2", suggest: "wrench"
    })
    readonly property var groups: ["", "Quick Access", "Configuration", "Maintenance", "Collection", "Runix", "Notifications"]
    readonly property var chords: ({details: "Alt+Enter", edit: "Alt+E", copy: "Ctrl+C", extended: "Ctrl+Shift+C"})
    // Only the owning search field may yield native Copy, never an arbitrary editor.
    property Item copyQuery: null

    function compose(values) {
        if (!Array.isArray(values)) return []
        const order = groups.slice()
        const sections = new Map()
        const result = []
        for (const value of values) {
            const descriptor = Object.assign({visible: true, role: "", group: ""}, value, {context: actionContextKey})
            if (descriptor.role === "primary") descriptor.group = ""
            if (!descriptor.icon) descriptor.icon = "runix-icon:" + (icons[descriptor.semantic] || "arrow-right")
            if (descriptor.role) descriptor.shortcut = descriptor.shortcut || binding(descriptor.role).hint
            else if (descriptor.chord) descriptor.shortcut = chords[descriptor.chord]
            if (descriptor.role === "primary") {
                result.push(descriptor)
                continue
            }
            const group = descriptor.group || ""
            if (!sections.has(group)) {
                if (!order.includes(group)) order.splice(order.indexOf("Maintenance"), 0, group)
                sections.set(group, [])
            }
            sections.get(group).push(descriptor)
        }
        for (const group of order) {
            if (sections.has(group)) result.push(...sections.get(group))
        }
        return result
    }

    function binding(role) {
        if (role === "actions") return {sequences: ["Alt+A"], hint: "Alt+A"}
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

    function boundAction(chord) {
        if (!keyboardHost() || actionsPanel && actionsPanel.opened) return null
        if (chord === "copy" && (!copyQuery || !copyQuery.activeFocus
                || copyQuery.selectionStart !== copyQuery.selectionEnd)) return null
        return actions.find(value => value.chord === chord && value.visible && value.enabled && !value.busy)
    }
    function invokeChord(chord) {
        const value = boundAction(chord)
        return value ? dispatch(value, actionContextKey) : false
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
        sequences: [root.chords.details, "Alt+Return"]
        autoRepeat: false
        enabled: !!root.boundAction("details")
        onActivated: root.invokeChord("details")
    }
    PhysicalShortcut {
        sequence: root.chords.edit
        enabled: !!root.boundAction("edit")
        onActivated: root.invokeChord("edit")
    }
    PhysicalShortcut {
        sequence: root.chords.copy
        readonly property Item unselectedQuery: root.copyQuery
        enabled: !!root.boundAction("copy")
        onActivated: root.invokeChord("copy")
    }
    PhysicalShortcut {
        sequence: root.chords.extended
        enabled: !!root.boundAction("extended")
        onActivated: root.invokeChord("extended")
    }
    PhysicalShortcut {
        sequence: root.binding("actions").sequences[0]
        enabled: root.keyboardHost()
        onActivated: root.toggleActions()
    }
}
