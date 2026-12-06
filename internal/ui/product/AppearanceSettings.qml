import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

ScrollView {
    id: root
    property var appearance: activeAppearance
    property var scaleInfo: ({percent: 100, effective_percent: 100, restart_required: false, error: "", busy: false})
    property bool problemsOpen: false
    property bool themesOpen: false
    property bool editorOpen: false
    property var draftPreferences: null
    property var baselinePreferences: null
    property int draftRevision: 0
    property string saveError: ""
    property int preferenceOperation: 0
    property int transparencyOperation: 0
    property int actionRevision: 0
	property var trayColorInfo: ({mode: "colored-dark", index: 1, ready: false, busy: false, error: ""})
    property Item scaleControl: null
    property Item modeControl: null
    property Item lightControl: null
    property Item darkControl: null
    property Item contrastControl: null
    property Item backgroundControl: null
    property Item transparencyControl: null
    readonly property bool dirty: editorOpen && draftPreferences !== null
        && !samePreferences(draftPreferences, appearance.preferences)
    readonly property var editorPreferences: draftPreferences || appearance.preferences
    readonly property var editorAppearance: editorOpen && appearance.preview ? appearance.preview : appearance
    signal navigate(var route)
    signal saved()
    readonly property bool nativeDialogActive: appearance.exportDialogVisible
    readonly property var info: ({busy: appearance.mutationBusy})
	readonly property Item actionFocusControl: themesOpen ? modeControl : scaleControl
    readonly property string themeSummary: appearance.name + " · "
        + (appearance.effectiveAppearance === "dark" ? "Dark" : "Light") + " · "
        + (appearance.preferences.mode === "system" ? "System mode" : "Explicit mode")
    readonly property var scaleChoices: Array.from({length: 26}, (_, index) => 75 + index * 5)
    readonly property var contextActions: themesOpen ? [
        {id: "settings-theme-save", label: "Save", role: "primary",
            enabled: dirty && !appearance.mutationBusy, busy: preferenceOperation > 0}
    ] : problemsOpen ? [] : [
        {id: "settings-scale-restart", label: "Restart", enabled: !!scaleInfo.restart_required && !scaleInfo.busy,
            busy: scaleInfo.busy}
    ]
    function inspect() {
        return {scale: scaleInfo, tray_color: trayColorInfo, problems: appearance.problems,
        directory: appearance.directory, light_id: editorPreferences.light_id,
        dark_id: editorPreferences.dark_id, active_background: appearance.surfaces.b0.toString(),
        background_mode: appearance.preferences.background_mode, background_transparency: 100 - appearance.preferences.background_opacity,
		export_dialog_visible: appearance.exportDialogVisible, export_directory: appearance.exportDirectory,
		export_file: appearance.exportFile, export_appearance: appearance.exportAppearance,
		export_id: appearance.exportID, active_id: appearance.activeID, active_name: appearance.name,
        scheme: appearance.scheme, mode: editorPreferences.mode, themes_open: themesOpen,
        dirty: dirty, draft: draftPreferences, save_error: saveError,
        preview_id: editorAppearance.activeID, preview_name: editorAppearance.name,
        preview_background: editorAppearance.surfaces.b0.toString(),
        effective_appearance: appearance.effectiveAppearance, theme_summary: themeSummary,
		mutation_busy: appearance.mutationBusy, scroll: contentItem.contentY,
        light_status: editorAppearance.lightStatus, dark_status: editorAppearance.darkStatus,
        light_selected: editorAppearance.lightSelected ? editorAppearance.lightSelected.id : "",
        dark_selected: editorAppearance.darkSelected ? editorAppearance.darkSelected.id : "",
		light_theme_count: appearance.lightThemes.length,
		dark_theme_count: appearance.darkThemes.length,
		light_popup: lightControl ? lightControl.popup.visible : false,
		dark_popup: darkControl ? darkControl.popup.visible : false}
    }
    onScaleInfoChanged: actionRevision++
    function completeMutation() {
        if (transparencyOperation > 0 && appearance.completedOperationID === transparencyOperation) {
            transparencyOperation = 0
            saveError = appearance.operationSuccess ? "" : appearance.operationError
            refresh()
            if (saveError.length) reveal(statusLabel)
        }
        if (preferenceOperation > 0 && appearance.completedOperationID === preferenceOperation) {
            preferenceOperation = 0
            saveError = appearance.operationSuccess ? "" : appearance.operationError
            if (!appearance.operationSuccess) reveal(statusLabel)
            if (appearance.operationSuccess) saved()
        }
    }
    function dispatchAction(id) {
        const action = contextActions.find(value => value.id === id)
        if (!action || !action.enabled || action.busy) return false
        if (id === "settings-theme-save") return submitDraft()
        if (id !== "settings-scale-restart") return false
        scaleCommands.itemAt(0).send({action: "restart"})
        return true
    }
    Repeater {
        id: scaleCommands
        model: interfaceScaleState
        delegate: Item {
            readonly property var info: JSON.parse(model.snapshot)
            onInfoChanged: root.scaleInfo = info
            function send(value) { model.command = JSON.stringify(value) }
        }
    }
	Repeater {
		id: trayCommands
		model: trayColorState
		delegate: Item {
			readonly property var info: JSON.parse(model.snapshot)
			onInfoChanged: root.trayColorInfo = info
			function send(mode) { model.command = mode }
		}
	}
    function saveTransparency() {
        if (!transparencyControl || transparencyControl.pressed || appearance.mutationBusy) return
        const opacity = 100 - Math.round(transparencyControl.value)
        if (opacity === appearance.preferences.background_opacity) return
        saveError = ""
        if (appearance.setPreferences(Object.assign({}, appearance.preferences, {background_opacity: opacity})))
            transparencyOperation = appearance.operationID
        else {
            saveError = appearance.operationError || "Could not save window transparency. Try again."
            refresh()
            reveal(statusLabel)
        }
    }
    function focusScale() { if (scaleControl) scaleControl.forceActiveFocus() }
    function samePreferences(left, right) {
        return !!left && !!right && left.mode === right.mode && left.light_id === right.light_id
            && left.dark_id === right.dark_id && !!left.improve_contrast === !!right.improve_contrast
            && left.background_mode === right.background_mode
    }
    function beginDraft() {
        baselinePreferences = Object.assign({}, appearance.preferences)
        draftPreferences = Object.assign({}, baselinePreferences)
        saveError = ""
        draftRevision++
        appearance.previewPreferences(draftPreferences)
        refresh()
    }
    function discardDraft() {
        if (appearance.mutationBusy) return false
        draftPreferences = Object.assign({}, appearance.preferences)
        baselinePreferences = Object.assign({}, appearance.preferences)
        saveError = ""
        draftRevision++
        appearance.previewPreferences(draftPreferences)
        refresh()
        return true
    }
    function updateDraft(patch) {
        if (!editorOpen || appearance.mutationBusy) { refresh(); return }
        draftPreferences = Object.assign({}, editorPreferences, patch)
        saveError = ""
        draftRevision++
        appearance.previewPreferences(draftPreferences)
        refresh()
    }
    function syncCommittedPreferences() {
        if (!editorOpen) return
        if (draftPreferences.background_opacity !== appearance.preferences.background_opacity) {
            draftPreferences = Object.assign({}, draftPreferences,
                {background_opacity: appearance.preferences.background_opacity})
            appearance.previewPreferences(draftPreferences)
        }
        if (samePreferences(baselinePreferences, appearance.preferences)) return
        const wasClean = samePreferences(draftPreferences, baselinePreferences)
        baselinePreferences = Object.assign({}, appearance.preferences)
        if (wasClean) {
            draftPreferences = Object.assign({}, baselinePreferences)
            appearance.previewPreferences(draftPreferences)
        }
    }
    function submitDraft() {
        if (!dirty || appearance.mutationBusy) return false
        saveError = ""
        const preferences = Object.assign({}, draftPreferences,
            {background_opacity: appearance.preferences.background_opacity})
        if (appearance.setPreferences(preferences)) {
            preferenceOperation = appearance.operationID
            return true
        }
        saveError = appearance.operationError || "Could not save appearance settings. Try again."
        return false
    }
    onEditorOpenChanged: {
        if (editorOpen) beginDraft()
        else {
            draftPreferences = null
            baselinePreferences = null
            saveError = ""
            appearance.clearPreview()
        }
    }
    function label(theme) {
        return theme ? (theme.name || "Unnamed theme") + " — "
            + (theme.author || theme.author_username || "No author provided") + " — " + theme.id : ""
    }
    function openExport(appearanceName) {
        root.appearance.exportTheme(appearanceName,
            appearanceName === "light" ? editorPreferences.light_id : editorPreferences.dark_id)
    }
    function refreshThemes(control, themes, id) {
        if (!control) return
        const labels = themes.map(value => label(value))
        if (JSON.stringify(control.model) !== JSON.stringify(labels)) control.model = labels
        control.currentIndex = themes.findIndex(value => value.id === id)
        control.displayText = control.currentIndex < 0 ? "Unavailable: " + id : labels[control.currentIndex]
    }
    function refresh() {
        if (backgroundControl) backgroundControl.checked = editorPreferences.background_mode === "simulated"
        if (transparencyControl && !transparencyControl.pressed
                && !appearance.mutationBusy && transparencyOperation === 0)
            transparencyControl.value = 100 - appearance.preferences.background_opacity
        if (modeControl) modeControl.currentIndex = ["system", "light", "dark"].indexOf(editorPreferences.mode)
        refreshThemes(lightControl, appearance.lightThemes, editorPreferences.light_id)
        refreshThemes(darkControl, appearance.darkThemes, editorPreferences.dark_id)
        if (contrastControl) contrastControl.checked = !!editorPreferences.improve_contrast
        actionRevision++
    }
    Connections {
        target: root.appearance
        function onRevisionChanged() {
            root.syncCommittedPreferences()
            root.refresh()
            root.completeMutation()
        }
    }
    function reveal(control) {
        Qt.callLater(function() {
            if (!control || !control.visible) return
            const view = root.contentItem
            const point = control.mapToItem(view.contentItem, 0, 0)
            const height = Math.min(control.height, Math.max(0, view.height - 8))
            let y = view.contentY
            if (point.y - 4 < y) y = point.y - 4
            else if (point.y + height + 4 > y + view.height) y = point.y + height + 4 - view.height
            view.contentY = Math.max(0, Math.min(y, Math.max(0, view.contentHeight - view.height)))
        })
    }
    component SettingRow: Loader {
        id: row
        property string label: ""
        property string description: ""
        property string statusText: ""
        property string errorText: ""
        property string anchorId: ""
        property bool pending: false
        property bool separator: true
        property Component editor: null
        Layout.fillWidth: true
        Layout.minimumWidth: 0
        sourceComponent: runixSettingsRowComponent
        onLoaded: {
            item.label = Qt.binding(() => row.label)
            item.description = Qt.binding(() => row.description)
            item.status = Qt.binding(() => row.statusText)
            item.errorText = Qt.binding(() => row.errorText)
            item.anchorId = row.anchorId
            item.pending = Qt.binding(() => row.pending)
            item.separator = row.separator
            item.editorComponent = row.editor
            item.revealRequested.connect(root.reveal)
        }
    }
    ScrollBar.vertical: runixScrollBarComponent.createObject(null)
    background: Item {}
    clip: true
    contentWidth: availableWidth
    contentHeight: content.implicitHeight + 8
    ColumnLayout {
        id: content
        x: 4; y: 4
        width: Math.max(0, root.availableWidth - 8)
        spacing: runixControlStyle.formRowSpacing
        ColumnLayout {
            visible: root.themesOpen && !root.problemsOpen
            Layout.fillWidth: true
            Layout.minimumWidth: 0
            spacing: runixControlStyle.formRowSpacing
            Loader {
                Layout.fillWidth: true
                sourceComponent: runixThemePreviewComponent
                onLoaded: item.appearance = Qt.binding(() => root.editorAppearance)
            }
            Label {
                Layout.fillWidth: true
                opacity: root.editorPreferences.background_mode === "desktop" ? 1 : 0
                Accessible.ignored: root.editorPreferences.background_mode !== "desktop"
                text: "Preview uses a sample backdrop, not your desktop. Background blur depends on your compositor settings."
                textFormat: Text.PlainText
                wrapMode: Text.Wrap
                color: runixControlStyle.secondary
            }
        }
        ColumnLayout {
			visible: !root.problemsOpen
            Layout.fillWidth: true
            Layout.minimumWidth: 0
            spacing: runixControlStyle.formRowSpacing
            Loader {
                Layout.fillWidth: true
                Layout.maximumWidth: runixControlStyle.settingsGroupMaxWidth
                Layout.minimumWidth: 0
                sourceComponent: runixSettingsSectionComponent
                onLoaded: {
                    item.contentComponent = appearanceRows
                }
            }
            Label {
                id: statusLabel
                Layout.fillWidth: true
                text: root.saveError || root.editorAppearance.fallbackReason || root.editorAppearance.error
                visible: text.length > 0
                wrapMode: Text.Wrap
                textFormat: Text.PlainText
                color: root.saveError.length ? runixControlStyle.error : runixControlStyle.text
            }
        }
        ColumnLayout {
            visible: !root.themesOpen && !root.problemsOpen
            Layout.fillWidth: true
            Layout.maximumWidth: runixControlStyle.settingsGroupMaxWidth
            Label {
                Layout.fillWidth: true
                text: "Active theme: " + root.themeSummary
                wrapMode: Text.Wrap
                textFormat: Text.PlainText
                color: runixControlStyle.secondary
            }
			Loader {
				objectName: "settings-theme-choose"
                sourceComponent: runixButtonComponent
                onLoaded: {
                    item.text = "Choose theme…"
                    item.clicked.connect(() => root.navigate({page: "appearance", object: "themes"}))
                }
            }
        }
        ColumnLayout {
            visible: root.problemsOpen
            Layout.fillWidth: true
            Layout.minimumWidth: 0
            spacing: runixControlStyle.formRowSpacing
            Label {
                Layout.fillWidth: true
                text: "Theme files that runix could not load"
                color: runixControlStyle.text
            }
            Repeater {
                model: root.appearance.problems || []
                delegate: ColumnLayout {
                    required property var modelData
                    Layout.fillWidth: true
                    Label {
                        Layout.fillWidth: true
                        text: modelData.path
                        color: runixControlStyle.text
                        wrapMode: Text.Wrap
                        textFormat: Text.PlainText
                    }
                    Label {
                        Layout.fillWidth: true
                        text: modelData.message
                        color: runixControlStyle.secondary
                        wrapMode: Text.Wrap
                        textFormat: Text.PlainText
                    }
                }
            }
        }
        }
    Component {
        id: appearanceRows
        ColumnLayout {
            spacing: 0
            SettingRow {
				visible: !root.themesOpen
                label: "Interface scale"
                anchorId: "interface-scale"
                separator: false
                pending: root.scaleInfo.busy
                errorText: root.scaleInfo.error
                statusText: (root.scaleInfo.restart_required ? "Restart required. Running scale: " : "Running scale: ")
                    + runixControlStyle.percent(root.scaleInfo.effective_percent / 100, 0)
                editor: Component {
                    Loader {
                        objectName: "settings-interface-scale"
                        sourceComponent: runixComboBoxComponent
                        onLoaded: {
                            root.scaleControl = item
                            item.model = root.scaleChoices.map(percent => runixControlStyle.percent(percent / 100, 0))
                            item.currentIndex = Qt.binding(() => root.scaleChoices.indexOf(root.scaleInfo.percent))
                            item.displayText = Qt.binding(() => runixControlStyle.percent(root.scaleInfo.percent / 100,
                                Number.isInteger(root.scaleInfo.percent) ? 0 : 2))
                            item.enabled = Qt.binding(() => !root.scaleInfo.busy)
                            item.Accessible.name = "Interface scale"
                            item.activated.connect(index => scaleCommands.itemAt(0).send({action: "save", percent: root.scaleChoices[index]}))
                        }
                    }
                }
            }
            SettingRow {
				visible: !root.themesOpen
                label: "Tray icon color"
                anchorId: "tray-icon-color"
				pending: root.trayColorInfo.busy
				errorText: root.trayColorInfo.error
                editor: Component {
                    Loader {
                        objectName: "settings-tray-icon-color"
                        sourceComponent: runixComboBoxComponent
                        onLoaded: {
                            item.Accessible.name = "Tray icon color"
                            item.model = ["Universal colored", "Colored for dark backgrounds",
                                "Colored for light backgrounds", "Monochrome for dark backgrounds",
                                "Monochrome for light backgrounds"]
							item.currentIndex = Qt.binding(() => root.trayColorInfo.index)
							item.enabled = Qt.binding(() => root.trayColorInfo.ready && !root.trayColorInfo.busy)
                            item.activated.connect(index => trayCommands.itemAt(0).send([
                                "universal-colored", "colored-dark", "colored-light",
                                "monochrome-dark", "monochrome-light"][index]))
                        }
                    }
                }
            }
            SettingRow {
				visible: root.themesOpen
                label: "Theme mode"; anchorId: "appearance-mode"
                pending: root.appearance.mutationBusy
                editor: Component {
                    Loader {
                        objectName: "settings-appearance-mode"
                        sourceComponent: runixComboBoxComponent
                        onLoaded: {
                            root.modeControl = item
                            item.Accessible.name = "Theme mode"
                            item.model = ["System", "Light", "Dark"]
                            item.enabled = Qt.binding(() => !root.appearance.mutationBusy)
                            item.activated.connect(index => {
                                root.updateDraft({mode: ["system", "light", "dark"][index]})
                            })
                            root.refresh()
                        }
                    }
                }
            }
            SettingRow {
                label: "Light theme"; anchorId: "light-theme"
				visible: root.themesOpen
                statusText: root.editorAppearance.lightStatus
                pending: root.appearance.mutationBusy
                editor: Component {
                    RowLayout {
                        spacing: runixControlStyle.spacing
                        Loader {
                            Layout.fillWidth: true
                            Layout.minimumWidth: 0
                            objectName: "settings-light-theme"
                            sourceComponent: runixComboBoxComponent
                            onLoaded: {
                                root.lightControl = item
                                item.Accessible.name = "Light theme"
                                item.searchable = true
                                item.enabled = Qt.binding(() => !root.appearance.mutationBusy)
                                item.activated.connect(index => {
                                    const theme = root.appearance.lightThemes[index]
                                    if (theme) root.updateDraft({light_id: theme.id})
                                })
                                root.refresh()
                            }
                        }
                        Loader {
                            objectName: "settings-light-theme-export"
                            sourceComponent: runixButtonComponent
                            onLoaded: {
                                item.enabled = Qt.binding(() => !root.appearance.mutationBusy
                                    && root.editorAppearance.lightSelected
                                    && root.editorAppearance.lightSelected.id === root.editorPreferences.light_id)
                                item.iconName = "download"
                                item.iconOnly = true
                                item.Accessible.name = "Export selected light theme"
                                item.clicked.connect(() => root.openExport("light"))
                            }
                        }
                    }
                }
            }
            SettingRow {
                label: "Dark theme"; anchorId: "dark-theme"
				visible: root.themesOpen
                statusText: root.editorAppearance.darkStatus
                pending: root.appearance.mutationBusy
                editor: Component {
                    RowLayout {
                        spacing: runixControlStyle.spacing
                        Loader {
                            Layout.fillWidth: true
                            Layout.minimumWidth: 0
                            objectName: "settings-dark-theme"
                            sourceComponent: runixComboBoxComponent
                            onLoaded: {
                                root.darkControl = item
                                item.Accessible.name = "Dark theme"
                                item.searchable = true
                                item.enabled = Qt.binding(() => !root.appearance.mutationBusy)
                                item.activated.connect(index => {
                                    const theme = root.appearance.darkThemes[index]
                                    if (theme) root.updateDraft({dark_id: theme.id})
                                })
                                root.refresh()
                            }
                        }
                        Loader {
                            objectName: "settings-dark-theme-export"
                            sourceComponent: runixButtonComponent
                            onLoaded: {
                                item.enabled = Qt.binding(() => !root.appearance.mutationBusy
                                    && root.editorAppearance.darkSelected
                                    && root.editorAppearance.darkSelected.id === root.editorPreferences.dark_id)
                                item.iconName = "download"
                                item.iconOnly = true
                                item.Accessible.name = "Export selected dark theme"
                                item.clicked.connect(() => root.openExport("dark"))
                            }
                        }
                    }
                }
            }
            SettingRow {
                label: "Background"; anchorId: "background-mode"
                visible: root.themesOpen
                editor: Component {
                    ColumnLayout {
                        spacing: runixControlStyle.settingsDescriptionGap
                        Loader {
                            Layout.fillWidth: true
                            Layout.minimumWidth: 0
                            objectName: "settings-background-mode"
                            sourceComponent: runixCheckBoxComponent
                            onLoaded: {
                                root.backgroundControl = item
                                item.text = "Use simulated background"
                                item.Accessible.name = "Use simulated background"
                                item.Accessible.description = "Use a simulated background instead of the real desktop "
                                    + "for better readability"
                                item.enabled = Qt.binding(() => !root.appearance.mutationBusy)
                                item.toggled.connect(() => {
                                    root.updateDraft({background_mode: item.checked ? "simulated" : "desktop"})
                                })
                                root.refresh()
                            }
                        }
                        Label {
                            Layout.fillWidth: true
                            Layout.minimumWidth: 0
                            text: "Use a simulated background instead of the real desktop for better readability"
                            textFormat: Text.PlainText
                            wrapMode: Text.Wrap
                            color: runixControlStyle.secondary
                        }
                    }
                }
            }
            SettingRow {
                label: "Improve contrast"; anchorId: "improve-contrast"
				visible: root.themesOpen
                statusText: root.editorPreferences.background_mode === "desktop"
                    ? "Contrast checks use the opaque background. Readability over your desktop may differ."
                    : root.editorPreferences.improve_contrast
                        && (root.editorAppearance.diagnostics || []).some(value => value.diagnostic.target > 0
                            && !value.diagnostic.passing)
                        ? "Some text or indicators may still be hard to see. Try another theme." : ""
                pending: root.appearance.mutationBusy
                editor: Component {
                    ColumnLayout {
                        spacing: runixControlStyle.settingsDescriptionGap
                        Loader {
                            Layout.fillWidth: true
                            Layout.minimumWidth: 0
                            objectName: "settings-improve-contrast"
                            sourceComponent: runixCheckBoxComponent
                            onLoaded: {
                                root.contrastControl = item
                                item.text = "Improve contrast"
                                item.Accessible.name = "Improve contrast"
                                item.Accessible.description = "Make text and indicators easier to see. "
                                    + "Keep theme backgrounds unchanged."
                                item.enabled = Qt.binding(() => !root.appearance.mutationBusy)
                                item.toggled.connect(() => {
                                    root.updateDraft({improve_contrast: item.checked})
                                })
                                root.refresh()
                            }
                        }
                        Label {
                            objectName: "settings-contrast-description"
                            Layout.fillWidth: true
                            Layout.minimumWidth: 0
                            text: "Make text and indicators easier to see. Keep theme backgrounds unchanged."
                            textFormat: Text.PlainText
                            wrapMode: Text.Wrap
                            color: runixControlStyle.secondary
                        }
                    }
                }
            }
            SettingRow {
                label: "Window transparency"; anchorId: "background-transparency"
                visible: !root.themesOpen
                pending: root.transparencyOperation > 0
                editor: Component {
                    RowLayout {
                        spacing: runixControlStyle.spacing
                        Loader {
                            Layout.fillWidth: true
                            Layout.minimumWidth: 0
                            objectName: "settings-background-transparency"
                            sourceComponent: runixSliderComponent
                            onLoaded: {
                                root.transparencyControl = item
                                item.Accessible.name = "Window transparency"
                                item.from = 0
                                item.to = 100
                                item.live = false
                                item.stepSize = 1
                                item.enabled = Qt.binding(() => !root.appearance.mutationBusy)
                                item.moved.connect(() => root.saveTransparency())
                                item.pressedChanged.connect(() => root.saveTransparency())
                                root.refresh()
                            }
                        }
                        Label {
                            text: runixControlStyle.percent(root.transparencyControl
                                ? root.transparencyControl.value / 100
                                : (100 - root.appearance.preferences.background_opacity) / 100, 0)
                            color: runixControlStyle.secondary
                        }
                    }
                }
            }
            SettingRow {
                label: "Theme files"; anchorId: "theme-directory"
                visible: !root.themesOpen
                separator: false
                editor: Component {
                    ColumnLayout {
                        spacing: runixControlStyle.settingsDescriptionGap
                        RowLayout {
                            Layout.fillWidth: true
                            Loader {
                                Layout.fillWidth: true
                                Layout.minimumWidth: 0
                                sourceComponent: runixTextFieldComponent
                                objectName: "settings-theme-folder"
                                onLoaded: {
                                    item.text = Qt.binding(() => root.appearance.directory)
                                    item.readOnly = true
                                    item.Accessible.name = "Theme folder path"
                                }
                            }
                            Loader {
                                sourceComponent: runixButtonComponent
                                objectName: "settings-theme-directory-copy"
                                onLoaded: {
                                    item.iconName = "copy"
                                    item.iconOnly = true
                                    item.Accessible.name = "Copy theme folder path"
                                    item.clicked.connect(() => root.appearance.copyDirectory())
                                }
                            }
                            Loader {
                                sourceComponent: runixButtonComponent
                                objectName: "settings-theme-help"
                                onLoaded: {
                                    item.iconName = "circle-help"
                                    item.iconOnly = true
                                    item.Accessible.name = "Theme help"
                                    item.clicked.connect(() => root.appearance.openHelp())
                                }
                            }
                        }
                        Label {
                            Layout.fillWidth: true
                            Layout.minimumWidth: 0
                            text: "Add original theme JSON files to this folder. runix watches it for changes."
                            textFormat: Text.PlainText
                            wrapMode: Text.Wrap
                            color: runixControlStyle.secondary
                        }
                    }
                }
            }
            SettingRow {
                visible: !root.themesOpen && (root.appearance.problems || []).length > 0
                label: "Theme problems"; anchorId: "theme-problems"
                description: "Show the files that could not be loaded."
                errorText: (root.appearance.problems || []).length + " theme files could not be loaded."
                editor: Component {
                    Loader {
                        objectName: "settings-theme-problems"
                        sourceComponent: runixButtonComponent
                        onLoaded: {
                            item.text = "Show problems"
                            item.clicked.connect(() => root.navigate({page: "appearance", object: "problems"}))
                        }
                    }
                }
            }
        }
    }
    Component.onCompleted: root.refresh()
    Component.onDestruction: if (editorOpen) appearance.clearPreview()
}
