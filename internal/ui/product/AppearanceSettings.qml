import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

ScrollView {
    id: root
    property var appearance: activeAppearance
    property var scaleInfo: ({percent: 100, effective_percent: 100, restart_required: false, error: "", busy: false})
    property bool editorOpen: false
    property string importSource: "json"
    property string jsonDraft: ""
    property string pathDraft: ""
    property string jsonError: ""
    property string pathError: ""
    property string importFeedback: ""
    property string saveError: ""
    property string saveTarget: ""
    property int preferenceOperation: 0
    property int importOperation: 0
    property bool importValid: false
    property bool submitting: false
    property bool returningFromImport: false
    property int actionRevision: 0
    property int draftRevision: 0
    property int screenInstance: 0
	property var trayColorInfo: ({mode: "colored-dark", index: 1, ready: false, busy: false, error: ""})
    property int importInstance: 0
    property bool jsonTouched: false
    property bool pathTouched: false
    signal submitSucceeded(int instance)
    property Item scaleControl: null
    property Item modeControl: null
    property Item lightControl: null
    property Item darkControl: null
    property Item contrastControl: null
    property Item importControl: null
    signal navigate(var route)
    readonly property bool dirty: editorOpen && (jsonDraft.length > 0 || pathDraft.length > 0)
    readonly property var info: ({busy: submitting})
    readonly property Item actionFocusControl: editorOpen ? sourceBox.item : returningFromImport ? importControl : scaleControl
    readonly property var scaleChoices: Array.from({length: 26}, (_, index) => 75 + index * 5)
    readonly property var contextActions: editorOpen ? [
        {id: "appearance-import-submit", label: "Submit", role: "primary", enabled: importValid && !submitting && !appearance.mutationBusy,
            busy: submitting}
    ] : [
        {id: "settings-scale-restart", label: "Restart", enabled: !!scaleInfo.restart_required && !scaleInfo.busy,
            busy: scaleInfo.busy},
        {id: "appearance-import-open", label: "Import theme", enabled: true, busy: false}
    ]
    function inspect() {
		return {scale: scaleInfo, tray_color: trayColorInfo, editor_open: editorOpen, dirty: dirty, source: importSource, submitting: submitting,
            json_error: jsonError, path_error: pathError, feedback: importFeedback,
            preferences: appearance.preferences, active_id: appearance.activeID, scheme: appearance.scheme,
            mutation_busy: appearance.mutationBusy, scroll: contentItem.contentY,
            light_theme_count: appearance.lightThemes.length,
            dark_theme_count: appearance.darkThemes.length,
            light_popup: lightControl ? lightControl.popup.visible : false,
            dark_popup: darkControl ? darkControl.popup.visible : false,
            light_filter: lightControl ? lightControl.filterText : "",
            dark_filter: darkControl ? darkControl.filterText : ""}
    }
    onScaleInfoChanged: actionRevision++
    onEditorOpenChanged: {
        if (editorOpen) {
            importSource = "json"
            returningFromImport = false
        } else {
            returningFromImport = true
            discardDraft()
        }
        actionRevision++
    }
    onImportSourceChanged: { actionRevision++; draftRevision++; validateImport() }
    function discardDraft() {
        jsonDraft = ""
        pathDraft = ""
        jsonError = ""
        pathError = ""
        jsonTouched = false
        pathTouched = false
        if (jsonInput.item) jsonInput.item.clear()
        if (filePath.item) filePath.item.clear()
        importFeedback = ""
        importValid = false
        actionRevision++
        draftRevision++
    }
    function validateImport(showEmptyError) {
        const text = importSource === "json" ? jsonDraft : pathDraft
        if (!text.length && !showEmptyError) {
            importValid = false
            if (importSource === "json") jsonError = ""
            else pathError = ""
            return
        }
        importValid = importSource === "json" ? appearance.validateJSON(text) : appearance.validatePath(text)
        if (importSource === "json") jsonError = importValid || !jsonTouched && !showEmptyError ? "" : appearance.importStatus
        else pathError = importValid || !pathTouched && !showEmptyError ? "" : appearance.importStatus
    }
    function editImport(source, text) {
        if (!editorOpen || submitting) return
        if (source === "json") jsonTouched = true
        else pathTouched = true
        if (source === "json") jsonDraft = text
        else pathDraft = text
        importFeedback = ""
        actionRevision++
        draftRevision++
        validateImport(true)
    }
    function submitImport() {
        if (!editorOpen || submitting || appearance.mutationBusy) return
        validateImport(true)
        const control = importSource === "json" ? jsonInput.item : filePath.item
        if (!importValid) { control.forceActiveFocus(); reveal(control); return }
        importOperation = 0
        submitting = true
        importInstance = screenInstance
        const accepted = importSource === "json" ? appearance.importJSON(jsonDraft) : appearance.importFile(pathDraft)
        if (accepted) importOperation = appearance.operationID
        else {
            submitting = false
            importFeedback = appearance.importStatus || appearance.operationError
            control.forceActiveFocus()
            reveal(control)
        }
        actionRevision++
    }
    function completeMutation() {
        if (preferenceOperation > 0 && appearance.completedOperationID === preferenceOperation) {
            preferenceOperation = 0
            saveError = appearance.operationSuccess ? "" : appearance.operationError
        }
        if (!editorOpen || importInstance !== screenInstance || !submitting || importOperation === 0
                || appearance.completedOperationID !== importOperation) return
        submitting = false
        importOperation = 0
        if (appearance.operationSuccess) {
            submitSucceeded(importInstance)
        } else {
            importFeedback = appearance.importStatus || appearance.operationError
            const control = importSource === "json" ? jsonInput.item : filePath.item
            control.forceActiveFocus()
            reveal(control)
        }
    }
    function dispatchAction(id) {
        const action = contextActions.find(value => value.id === id)
        if (!action || !action.enabled || action.busy) return false
        if (id === "settings-scale-restart") scaleCommands.itemAt(0).send({action: "restart"})
        else if (id === "appearance-import-open") navigate({page: "appearance", object: "import"})
        else if (id === "appearance-import-submit") submitImport()
        else return false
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
    function focusScale() { if (scaleControl) scaleControl.forceActiveFocus() }
    function save(prefs, target) {
        if (appearance.mutationBusy) { refresh(); return }
        saveTarget = target
        saveError = ""
        if (appearance.setPreferences(prefs)) preferenceOperation = appearance.operationID
        else saveError = appearance.operationError || "Could not save appearance settings. Try again."
    }
    function label(theme) {
        return theme ? (theme.name || "Unnamed theme") + " — "
            + (theme.author || theme.author_username || "No author provided") + " — " + theme.id : ""
    }
    function selectedTheme(themes, id) { return themes.find(value => value.id === id) || ({id: id, name: "Unavailable theme"}) }
    function refreshThemes(control, themes, id) {
        if (!control) return
        const labels = themes.map(value => label(value))
        if (JSON.stringify(control.model) !== JSON.stringify(labels)) control.model = labels
        control.currentIndex = themes.findIndex(value => value.id === id)
        control.displayText = control.currentIndex < 0 ? "Unavailable: " + id : labels[control.currentIndex]
    }
    function refresh() {
        if (modeControl) modeControl.currentIndex = ["system", "light", "dark"].indexOf(appearance.preferences.mode)
        refreshThemes(lightControl, appearance.lightThemes, appearance.preferences.light_id)
        refreshThemes(darkControl, appearance.darkThemes, appearance.preferences.dark_id)
        if (contrastControl) contrastControl.checked = !!appearance.preferences.improve_contrast
        actionRevision++
    }
    Connections {
        target: root.appearance
        function onRevisionChanged() { root.refresh(); root.completeMutation() }
    }
    function colorLabel(c) {
        return "rgb(" + Math.round(c.r * 255) + ", " + Math.round(c.g * 255) + ", " + Math.round(c.b * 255) + ")"
    }
    function reveal(control) {
        Qt.callLater(function() {
            if (!control || !control.visible) return
            const view = root.contentItem
            const point = control.mapToItem(view.contentItem, 0, 0)
            let extent = control.height
            const feedback = control === jsonInput.item ? jsonFeedback : control === filePath.item ? pathFeedback : null
            if (feedback && feedback.visible)
                extent = feedback.mapToItem(view.contentItem, 0, feedback.height).y - point.y
            if (feedback && importOperationFeedback.visible)
                extent = importOperationFeedback.mapToItem(view.contentItem, 0, importOperationFeedback.height).y - point.y
            const height = Math.min(extent, Math.max(0, view.height - 8))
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
    component ThemePreview: ColumnLayout {
        id: preview
        required property var theme
        Layout.fillWidth: true
        Rectangle {
            Layout.fillWidth: true
            implicitHeight: 48
            gradient: Gradient {
                GradientStop { position: 0; color: preview.theme.background || "transparent" }
                GradientStop { position: 0.7; color: preview.theme.background_secondary || "transparent" }
                GradientStop { position: 1; color: preview.theme.background_secondary || "transparent" }
            }
            Label { anchors.centerIn: parent; text: "Sample text"; color: preview.theme.text || runixControlStyle.text }
        }
        Label {
            Layout.fillWidth: true
            text: root.label(preview.theme)
            wrapMode: Text.Wrap
            textFormat: Text.PlainText
            color: runixControlStyle.secondary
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
            visible: !root.editorOpen
            Layout.fillWidth: true
            Layout.minimumWidth: 0
            spacing: runixControlStyle.formRowSpacing
            Loader {
                Layout.fillWidth: true
                Layout.maximumWidth: runixControlStyle.settingsGroupMaxWidth
                Layout.minimumWidth: 0
                sourceComponent: runixSettingsSectionComponent
                onLoaded: {
                    item.description = "Choose how runix looks. Light and dark themes are saved separately."
                    item.contentComponent = appearanceRows
                }
            }
            Label {
                Layout.fillWidth: true
                text: root.appearance.fallbackReason || root.appearance.error
                visible: text.length > 0
                wrapMode: Text.Wrap
                textFormat: Text.PlainText
                color: runixControlStyle.text
            }
            ThemePreview { theme: root.selectedTheme(root.appearance.lightThemes, root.appearance.preferences.light_id) }
            ThemePreview { theme: root.selectedTheme(root.appearance.darkThemes, root.appearance.preferences.dark_id) }
            Label {
                Layout.fillWidth: true
                text: "Active theme ID: " + root.appearance.activeID
                wrapMode: Text.Wrap; textFormat: Text.PlainText; color: runixControlStyle.secondary
            }
            Rectangle {
                Layout.fillWidth: true
                implicitHeight: 88
                gradient: Gradient {
                    GradientStop { position: 0; color: root.appearance.surfaces.b0 }
                    GradientStop { position: 0.7; color: root.appearance.surfaces.b1 }
                    GradientStop { position: 1; color: root.appearance.surfaces.b1 }
                }
                RowLayout {
                    anchors.fill: parent
                    anchors.margins: 8
                    ColumnLayout {
                        Layout.fillWidth: true
                        Label { text: "Normal text"; color: root.appearance.originalForegrounds.primary }
                        Label { text: "Supporting text"; color: root.appearance.originalForegrounds.secondary }
                    }
                    ColumnLayout {
                        Layout.fillWidth: true
                        Label { text: "Effective text"; color: root.appearance.foregrounds.primary }
                        Label { text: "Supporting text"; color: root.appearance.foregrounds.secondary }
                    }
                }
            }
            Label {
                Layout.fillWidth: true
                text: "Contrast checks use sampled backgrounds. Text color can change, but theme backgrounds "
                    + "and gradients do not. Some gradients cannot meet every contrast target."
                color: runixControlStyle.secondary; wrapMode: Text.Wrap
            }
            Label { text: "Contrast diagnostics"; font.bold: true; color: runixControlStyle.text }
            Repeater {
                model: root.appearance.diagnostics || []
                delegate: Label {
                    required property var modelData
                    Layout.fillWidth: true
                    readonly property var diagnostic: modelData.diagnostic
                    text: modelData.name + ": " + runixControlStyle.number(diagnostic.minimum, 2)
                        + ":1 / target " + runixControlStyle.number(diagnostic.target, 1)
                        + ":1 · " + (diagnostic.target === 0 ? "Not rated" : diagnostic.passing ? "Pass" : "Below target")
                        + " · " + (diagnostic.changed ? "Adjusted" : "Original")
                        + "\nWorst sample: " + diagnostic.worst.context + " on " + root.colorLabel(diagnostic.worst.color)
                        + " · y=" + runixControlStyle.number(diagnostic.worst.y, 3)
                    textFormat: Text.PlainText; wrapMode: Text.Wrap; color: runixControlStyle.text
                }
            }
        }
        ColumnLayout {
            visible: root.editorOpen
            Layout.fillWidth: true
            Layout.minimumWidth: 0
            spacing: runixControlStyle.formRowSpacing
            Label {
                Layout.fillWidth: true
                text: "Import original theme JSON or a local file. Import does not select the theme."
                color: runixControlStyle.secondary; wrapMode: Text.Wrap
            }
            Label { text: "Source"; color: runixControlStyle.text }
            Loader {
                id: sourceBox
                objectName: "appearance-import-source"
                Layout.fillWidth: true
                sourceComponent: runixComboBoxComponent
                onLoaded: {
                    item.Accessible.name = "Import source"
                    item.model = ["Original JSON", "Local JSON file"]
                    item.currentIndex = Qt.binding(() => root.importSource === "json" ? 0 : 1)
                    item.enabled = Qt.binding(() => !root.submitting)
                    item.activated.connect(index => { root.importSource = index === 0 ? "json" : "path" })
                    item.KeyNavigation.tab = Qt.binding(() => root.importSource === "json" ? jsonInput.item : filePath.item)
                }
            }
            Label { text: "Original JSON"; visible: root.importSource === "json"; color: runixControlStyle.text }
            Loader {
                id: jsonInput
                objectName: "appearance-import-json"
                visible: root.importSource === "json"
                Layout.fillWidth: true
                Layout.preferredHeight: runixControlStyle.textAreaHeight * 2
                sourceComponent: runixTextAreaComponent
                onLoaded: {
                    item.Accessible.name = "Original JSON"
                    item.placeholderText = "Paste original theme JSON"
                    item.readOnly = Qt.binding(() => root.submitting)
                    item.text = Qt.binding(() => root.jsonDraft)
                    item.errorText = Qt.binding(() => root.jsonError)
                    item.textChanged.connect(() => { if (item.text !== root.jsonDraft) root.editImport("json", item.text) })
                    item.KeyNavigation.priority = KeyNavigation.BeforeItem
                    item.KeyNavigation.tab = sourceBox.item
                    item.KeyNavigation.backtab = sourceBox.item
                    item.activeFocusChanged.connect(() => { if (item.activeFocus) root.reveal(item) })
                }
            }
            Loader {
                id: jsonFeedback
                Layout.fillWidth: true
                visible: root.importSource === "json" && root.jsonError.length > 0
                sourceComponent: runixFieldErrorComponent
                onLoaded: item.text = Qt.binding(() => root.jsonError)
                onHeightChanged: { if (jsonInput.item && jsonInput.item.activeFocus) root.reveal(jsonInput.item) }
            }
            Label { text: "Local JSON file path"; visible: root.importSource === "path"; color: runixControlStyle.text }
            Loader {
                id: filePath
                objectName: "appearance-import-file"
                visible: root.importSource === "path"
                Layout.fillWidth: true
                sourceComponent: runixTextFieldComponent
                onLoaded: {
                    item.Accessible.name = "Local JSON file path"
                    item.placeholderText = "Local absolute file path"
                    item.readOnly = Qt.binding(() => root.submitting)
                    item.text = Qt.binding(() => root.pathDraft)
                    item.errorText = Qt.binding(() => root.pathError)
                    item.textChanged.connect(() => { if (item.text !== root.pathDraft) root.editImport("path", item.text) })
                    item.KeyNavigation.tab = sourceBox.item
                    item.KeyNavigation.backtab = sourceBox.item
                    item.activeFocusChanged.connect(() => { if (item.activeFocus) root.reveal(item) })
                }
            }
            Loader {
                id: pathFeedback
                Layout.fillWidth: true
                visible: root.importSource === "path" && root.pathError.length > 0
                sourceComponent: runixFieldErrorComponent
                onLoaded: item.text = Qt.binding(() => root.pathError)
                onHeightChanged: { if (filePath.item && filePath.item.activeFocus) root.reveal(filePath.item) }
            }
            Label {
                id: importOperationFeedback
                Layout.fillWidth: true
                text: root.importFeedback
                visible: text.length > 0
                textFormat: Text.PlainText; wrapMode: Text.Wrap; color: runixControlStyle.text
            }
        }
    }
    Component {
        id: appearanceRows
        ColumnLayout {
            spacing: 0
            SettingRow {
                label: "Interface scale"
                description: "Save the size for the next start. Restart separately to use it."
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
                label: "Tray icon color"
                description: "Choose colored or monochrome artwork for your panel background."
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
                label: "Mode"; anchorId: "appearance-mode"
                pending: root.appearance.mutationBusy && root.saveTarget === anchorId
                errorText: root.saveTarget === anchorId ? root.saveError : ""
                editor: Component {
                    Loader {
                        objectName: "settings-appearance-mode"
                        sourceComponent: runixComboBoxComponent
                        onLoaded: {
                            root.modeControl = item
                            item.Accessible.name = "Mode"
                            item.model = ["System", "Light", "Dark"]
                            item.activated.connect(index => {
                                root.save(Object.assign({}, root.appearance.preferences,
                                    {mode: ["system", "light", "dark"][index]}), "appearance-mode")
                                root.refresh()
                            })
                            root.refresh()
                        }
                    }
                }
            }
            SettingRow {
                label: "Light theme"; anchorId: "light-theme"
                pending: root.appearance.mutationBusy && root.saveTarget === anchorId
                errorText: root.saveTarget === anchorId ? root.saveError : ""
                editor: Component {
                    Loader {
                        objectName: "settings-light-theme"
                        sourceComponent: runixComboBoxComponent
                        onLoaded: {
                            root.lightControl = item
                            item.Accessible.name = "Light theme"
                            item.searchable = true
                            item.activated.connect(index => {
                                const theme = root.appearance.lightThemes[index]
                                if (theme) root.save(Object.assign({}, root.appearance.preferences,
                                    {light_id: theme.id}), "light-theme")
                                root.refresh()
                            })
                            root.refresh()
                        }
                    }
                }
            }
            SettingRow {
                label: "Dark theme"; anchorId: "dark-theme"
                pending: root.appearance.mutationBusy && root.saveTarget === anchorId
                errorText: root.saveTarget === anchorId ? root.saveError : ""
                editor: Component {
                    Loader {
                        objectName: "settings-dark-theme"
                        sourceComponent: runixComboBoxComponent
                        onLoaded: {
                            root.darkControl = item
                            item.Accessible.name = "Dark theme"
                            item.searchable = true
                            item.activated.connect(index => {
                                const theme = root.appearance.darkThemes[index]
                                if (theme) root.save(Object.assign({}, root.appearance.preferences,
                                    {dark_id: theme.id}), "dark-theme")
                                root.refresh()
                            })
                            root.refresh()
                        }
                    }
                }
            }
            SettingRow {
                label: "Improve contrast"; anchorId: "improve-contrast"
                description: "Adjust text and indicators. Keep original backgrounds."
                pending: root.appearance.mutationBusy && root.saveTarget === anchorId
                errorText: root.saveTarget === anchorId ? root.saveError : ""
                editor: Component {
                    Loader {
                        objectName: "settings-improve-contrast"
                        sourceComponent: runixSwitchComponent
                        onLoaded: {
                            root.contrastControl = item
                            item.Accessible.name = "Improve contrast"
                            item.toggled.connect(() => {
                                root.save(Object.assign({}, root.appearance.preferences,
                                    {improve_contrast: item.checked}), "improve-contrast")
                                root.refresh()
                            })
                            root.refresh()
                        }
                    }
                }
            }
            SettingRow {
                label: "Theme library"; anchorId: "import-theme"
                description: "Import a theme without changing the selected theme."
                editor: Component {
                    Loader {
                        objectName: "settings-import-theme"
                        sourceComponent: runixButtonComponent
                        onLoaded: {
                            root.importControl = item
                            item.text = "Import theme"
                            item.clicked.connect(() => root.navigate({page: "appearance", object: "import"}))
                        }
                    }
                }
            }
        }
    }
}
