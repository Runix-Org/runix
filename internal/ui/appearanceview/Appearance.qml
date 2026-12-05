import QtQuick

QtObject {
    id: root
    property var appearanceState: appearanceStateModel
    property int revision: 0
    function rowIndex() { return appearanceState.index(0, 0) }
    function command(value) {
        return appearanceState.setData(rowIndex(), JSON.stringify(value), 258)
    }
    readonly property var snapshot: {
        revision
        return JSON.parse(appearanceState.data(rowIndex(), 257))
    }
    readonly property var preferences: snapshot.preferences || ({})
    readonly property real rootOpacity: preferences.background_mode === "desktop"
        ? preferences.background_opacity / 100 : 1
    readonly property string activeID: snapshot.active_id || ""
    readonly property string name: snapshot.name || ""
    readonly property string scheme: snapshot.scheme || "unknown"
    readonly property string effectiveAppearance: snapshot.appearance || "dark"
    readonly property string fallbackReason: snapshot.fallback_reason || ""
    readonly property string error: snapshot.error || ""
    readonly property var roles: snapshot.roles || ({})
    readonly property bool mutationBusy: !!snapshot.mutation_busy
    readonly property int operationID: snapshot.operation_id || 0
    readonly property int completedOperationID: snapshot.completed_operation_id || 0
    readonly property bool operationSuccess: !!snapshot.operation_success
    readonly property string operationError: snapshot.operation_error || ""
    readonly property string directory: snapshot.directory || ""
    readonly property bool exportDialogVisible: !!snapshot.export_dialog_visible
    readonly property string exportAppearance: snapshot.export_appearance || ""
    readonly property string exportID: snapshot.export_id || ""
    readonly property string exportDirectory: snapshot.export_directory || ""
    readonly property string exportFile: snapshot.export_file || ""
    readonly property var problems: snapshot.problems || []
    readonly property var lightSelected: snapshot.light_selected || null
    readonly property var darkSelected: snapshot.dark_selected || null
    readonly property string lightStatus: snapshot.light_status || ""
    readonly property string darkStatus: snapshot.dark_status || ""
    function foregroundColors(value, original) {
        const result = ({}), list = value.foregrounds || []
        for (const item of list) {
            const c = original ? item.original : item.effective
            result[item.name] = Qt.rgba(c.r, c.g, c.b, c.a)
        }
        return result
    }
    function surfaceColors(value) {
        const result = ({}), source = value.surfaces || ({})
        for (const key in source) {
            const c = source[key]
            if (c && c.r !== undefined) result[key] = Qt.rgba(c.r, c.g, c.b, c.a)
        }
        return result
    }
    readonly property var foregrounds: foregroundColors(roles, false)
    readonly property var originalForegrounds: foregroundColors(roles, true)
    readonly property var surfaces: surfaceColors(roles)
    readonly property var diagnostics: roles.foregrounds || []
    readonly property var lightThemes: snapshot.light_themes || []
    readonly property var darkThemes: snapshot.dark_themes || []
    readonly property var preview: {
        const raw = snapshot.preview
        if (!raw) return null
        return {preferences: raw.preferences, activeID: raw.active_id, name: raw.name,
            rootOpacity: raw.preferences.background_mode === "desktop" ? raw.preferences.background_opacity / 100 : 1,
            effectiveAppearance: raw.appearance, fallbackReason: raw.fallback_reason, error: raw.error,
            roles: raw.roles, foregrounds: foregroundColors(raw.roles, false),
            originalForegrounds: foregroundColors(raw.roles, true), surfaces: surfaceColors(raw.roles),
            diagnostics: raw.roles.foregrounds || [], lightSelected: raw.light_selected,
            darkSelected: raw.dark_selected, lightStatus: raw.light_status, darkStatus: raw.dark_status}
    }
    function setPreferences(value) { return command({op: "preferences", preferences: value}) }
    function previewPreferences(value) { return command({op: "preview_preferences", preferences: value}) }
    function clearPreview() { return command({op: "clear_preview"}) }
    function setScheme(value) { return command({op: "scheme", scheme: value}) }
    function exportTheme(appearance, id) {
        return command({op: "export", appearance: appearance, theme_id: id || ""})
    }
    function copyDirectory() { return command({op: "copy_directory"}) }
    function openHelp() { return command({op: "help"}) }
    function observeScheme(scheme) {
        if (scheme === Qt.ColorScheme.Light)
            setScheme("light")
        else if (scheme === Qt.ColorScheme.Dark)
            setScheme("dark")
        else
            setScheme("unknown")
    }
    function refresh() { revision++ }
    property Connections modelChanges: Connections {
        target: appearanceState
        function onDataChanged() { root.refresh() }
    }
    property Connections schemeChanges: Connections {
        target: Qt.styleHints
        function onColorSchemeChanged(colorScheme) { root.observeScheme(colorScheme) }
    }
    Component.onCompleted: observeScheme(Qt.styleHints.colorScheme)
}
