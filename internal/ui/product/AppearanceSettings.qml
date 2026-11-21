import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

ScrollView {
    id: root
    property var appearance: activeAppearance
    property var scaleInfo: ({percent: 100, error: "", busy: false})
    property real selectedScale: scaleInfo.percent
    property string jsonError: ""
    property string pathError: ""
    property string importFeedback: ""
    property bool applyingImport: false
    property string importedPath: ""
    readonly property bool dirty: selectedScale !== scaleInfo.percent
        || !!jsonInput.item && jsonInput.item.text.length > 0
        || !!filePath.item && filePath.item.text.length > 0 && filePath.item.text !== importedPath
    function discardDraft() {
        applyingImport = true
        selectedScale = scaleInfo.percent
        jsonInput.item.clear()
        filePath.item.clear()
        jsonError = ""
        pathError = ""
        applyingImport = false
        actionRevision++
    }
    function validateImport(field) {
        if (field === "json") {
            const ok = appearance.validateJSON(jsonInput.item.text)
            jsonError = ok ? "" : appearance.importStatus
        } else {
            const ok = appearance.validatePath(filePath.item.text)
            pathError = ok ? "" : appearance.importStatus
        }
    }
    function submitImport(field) {
        importFeedback = ""
        const control = field === "json" ? jsonInput.item : filePath.item
        const ok = field === "json" ? appearance.importJSON(control.text) : appearance.importFile(control.text)
        if (!ok && appearance.importValidation) {
            if (field === "json") jsonError = appearance.importStatus
            else pathError = appearance.importStatus
            control.forceActiveFocus()
            reveal(control)
        } else {
            const feedback = appearance.importStatus
            if (ok && field === "json") {
                applyingImport = true
                control.clear()
                applyingImport = false
                jsonError = ""
            }
            importFeedback = feedback
            if (ok && field === "path") importedPath = control.text
        }
    }
    readonly property var scaleChoices: Array.from({length: 26}, function(_, index) { return 75 + index * 5 })
    readonly property var contextActions: [
        ({id: "settings-scale-apply", label: "Apply and restart", enabled: !scaleInfo.busy
            && scaleChoices.includes(selectedScale) && selectedScale !== scaleInfo.percent,
            busy: scaleInfo.busy, destructive: false}),
        ({id: "appearance-import-json", label: "Import JSON", enabled: !!jsonInput.item && jsonInput.item.text.length > 0,
            busy: false, destructive: false}),
        ({id: "appearance-import-file", label: "Import file", enabled: !!filePath.item && filePath.item.text.length > 0,
            busy: false, destructive: false})
    ]
    property int actionRevision: 0
    onSelectedScaleChanged: actionRevision++
    onScaleInfoChanged: actionRevision++
    Connections {
        target: root.appearance
        function onRevisionChanged() { root.actionRevision++ }
    }
    readonly property Item actionFocusControl: scaleBox.item
    property Item footerControl: null
    function dispatchAction(id) {
        const action = contextActions.find(function(candidate) { return candidate.id === id })
        if (!action || !action.enabled || action.busy) return false
        if (id === "settings-scale-apply") scaleCommands.itemAt(0).apply(selectedScale)
        else if (id === "appearance-import-json") submitImport("json")
        else if (id === "appearance-import-file") submitImport("path")
        else return false
        return true
    }
    Repeater {
        id: scaleCommands
        model: interfaceScaleState
        delegate: Item {
            readonly property var info: JSON.parse(model.snapshot)
            onInfoChanged: root.scaleInfo = info
            function apply(percent) { model.command = percent }
        }
    }
    function focusScale() { if (scaleBox.item) scaleBox.item.forceActiveFocus() }
    component FieldRow: GridLayout {
        id: row
        property string label: ""
        default property alias fields: fieldColumn.data
        Layout.fillWidth: true
        Layout.minimumWidth: 0
        columns: width >= runixControlStyle.formLabelWidth + runixControlStyle.formColumnGap
            + runixControlStyle.formControlMinWidth ? 2 : 1
        columnSpacing: runixControlStyle.formColumnGap
        rowSpacing: runixControlStyle.spacing
        Label {
            text: row.label
            textFormat: Text.PlainText
            color: runixControlStyle.secondary
            wrapMode: Text.Wrap
            Layout.preferredWidth: row.columns === 2 ? runixControlStyle.formLabelWidth : -1
            Layout.fillWidth: row.columns === 1
            Layout.alignment: Qt.AlignTop
            Layout.topMargin: row.columns === 2 ? runixControlStyle.spacing : 0
        }
        ColumnLayout {
            id: fieldColumn
            Layout.fillWidth: true
            Layout.minimumWidth: 0
            spacing: runixControlStyle.spacing
        }
    }
    component ThemePreview: Pane {
        id: themePreview
        required property var theme
        Layout.fillWidth: true
        padding: 10
        background: Item {}
        ColumnLayout {
            anchors.fill: parent
            Rectangle {
                Layout.fillWidth: true
                height: 48
                gradient: Gradient {
                    GradientStop { position: 0; color: themePreview.theme.background || "transparent" }
                    GradientStop { position: 0.7; color: themePreview.theme.background_secondary || "transparent" }
                    GradientStop { position: 1; color: themePreview.theme.background_secondary || "transparent" }
                }
                Label {
                    anchors.centerIn: parent
                    text: "Sample text"
                    color: themePreview.theme.text || runixControlStyle.text
                }
            }
            Label {
                Layout.fillWidth: true
                text: (themePreview.theme.name || "Unnamed theme") + " · "
                    + (themePreview.theme.author || themePreview.theme.author_username || "No author provided")
                    + " · " + (themePreview.theme.id || "Unavailable")
                    + " · " + (themePreview.theme.appearance || "")
                wrapMode: Text.Wrap; textFormat: Text.PlainText; color: runixControlStyle.secondary
            }
        }
    }
    ScrollBar.vertical: runixScrollBarComponent.createObject(null)
    background: Item {}
    clip: true
    contentWidth: availableWidth
    contentHeight: content.implicitHeight + 8

    function label(theme) {
        return theme ? (theme.name || "Unnamed theme") + " — "
            + (theme.author || theme.author_username || "No author provided") + " — " + theme.id : ""
    }
    function save(prefs) {
        status.text = appearance.setPreferences(prefs) ? ""
            : "Could not save appearance settings. Your previous choice is still active."
    }
    function selected(themes, id) {
        for (let i = 0; i < themes.length; ++i) if (themes[i].id === id) return i
        return -1
    }
    function selectedTheme(themes, id) {
        const index = selected(themes, id)
        return index >= 0 ? themes[index] : null
    }
    function colorLabel(c) {
        return "rgb(" + Math.round(c.r * 255) + ", " + Math.round(c.g * 255)
            + ", " + Math.round(c.b * 255) + ")"
    }
    function reveal(control) {
        Qt.callLater(function() {
            const view = root.contentItem
            let target = control
            while (target.parent && target.parent !== content) target = target.parent
            if (target.parent !== content || target.height > view.height) target = control
            const point = target.mapToItem(view.contentItem, 0, 0)
            let y = view.contentY
            if (point.y - 4 < y) y = point.y - 4
            else if (point.y + target.height + 4 > y + view.height)
                y = point.y + target.height + 4 - view.height
            view.contentY = Math.max(0, Math.min(y, Math.max(0, view.contentHeight - view.height)))
        })
    }
    function prepare(control, dropdown) {
        control.activeFocusChanged.connect(function() {
            if (!control.activeFocus) return
            reveal(control)
        })
        if (dropdown) control.popup.height = Qt.binding(function() {
            return Math.min(240, Math.max(100, root.height - 24), control.popup.contentItem.implicitHeight + 8)
        })
    }
    Component.onCompleted: {
        const order = [scaleBox.item, modeBox.item, lightBox.item, darkBox.item, improveBox.item,
            jsonInput.item, filePath.item]
        for (let i = 0; i < order.length; ++i) {
            const control = order[i]
            prepare(control, [scaleBox.item, modeBox.item, lightBox.item, darkBox.item].includes(control))
            control.KeyNavigation.priority = KeyNavigation.BeforeItem
            if (i + 1 < order.length) control.KeyNavigation.tab = order[i + 1]
            else control.KeyNavigation.tab = Qt.binding(function() { return root.footerControl })
            if (i > 0) control.KeyNavigation.backtab = order[i - 1]
        }
    }

    ColumnLayout {
        id: content
        x: 4; y: 4
        width: Math.max(0, root.availableWidth - 8)
        spacing: runixControlStyle.formRowSpacing
        Label { text: "Appearance"; font.pixelSize: runixControlStyle.headingSize; font.bold: true }
        Label {
            text: "Choose how runix looks. Light and dark themes are saved separately."
            color: runixControlStyle.secondary
            wrapMode: Text.Wrap
            Layout.fillWidth: true
        }
        FieldRow {
            label: "Interface scale"
        Loader {
            id: scaleBox
            objectName: "settings-interface-scale"
            Layout.fillWidth: true
            Layout.minimumWidth: 0
            sourceComponent: runixComboBoxComponent
            onLoaded: {
                item.model = root.scaleChoices.map(function(percent) { return percent + "%" })
                item.currentIndex = Qt.binding(function() { return root.scaleChoices.indexOf(root.selectedScale) })
                item.displayText = Qt.binding(function() { return Number(root.selectedScale.toFixed(2)) + "%" })
                item.enabled = Qt.binding(function() { return !root.scaleInfo.busy })
                item.Accessible.name = "Interface scale"
                item.activated.connect(function(index) { root.selectedScale = root.scaleChoices[index] })
            }
        }
        Label {
            Layout.fillWidth: true
            text: "Changes the window and interface size. Apply restarts runix and returns to Appearance."
            color: runixControlStyle.secondary
            wrapMode: Text.Wrap
        }
        Label {
            Layout.fillWidth: true
            text: root.scaleInfo.error
            visible: text.length > 0
            color: runixControlStyle.text
            textFormat: Text.PlainText
            wrapMode: Text.Wrap
        }
        }
        FieldRow {
            label: "Mode"
        Loader {
            id: modeBox
            Layout.fillWidth: true
            sourceComponent: runixComboBoxComponent
            onLoaded: {
                item.Accessible.name = "Mode"
                item.model = ["System", "Light", "Dark"]
                item.currentIndex = ({system: 0, light: 1, dark: 2})[root.appearance.preferences.mode || "system"] ?? 0
                item.activated.connect(function(index) {
                    const p = Object.assign({}, root.appearance.preferences, {mode: ["system", "light", "dark"][index]})
                    root.save(p)
                    item.currentIndex = ({system: 0, light: 1, dark: 2})[
                        root.appearance.preferences.mode || "system"] ?? 0
                })
            }
        }
        }
        FieldRow {
            label: "Light theme"
        Loader {
            id: lightBox; Layout.fillWidth: true; sourceComponent: runixComboBoxComponent
            onLoaded: {
                item.Accessible.name = "Light theme"
                refresh()
                item.activated.connect(function(index) {
                    const themes = root.appearance.lightThemes
                    const p = Object.assign({}, root.appearance.preferences, {light_id: themes[index].id})
                    root.save(p); refresh()
                })
            }
            function refresh() {
                if (!item) return
                item.model = root.appearance.lightThemes.map(function(theme) { return root.label(theme) })
                item.currentIndex = root.selected(root.appearance.lightThemes, root.appearance.preferences.light_id)
            }
            Connections {
                target: root.appearance
                function onRevisionChanged() { lightBox.refresh(); darkBox.refresh() }
            }
        }
        }
        FieldRow {
            label: "Dark theme"
        Loader {
            id: darkBox; Layout.fillWidth: true; sourceComponent: runixComboBoxComponent
            onLoaded: {
                item.Accessible.name = "Dark theme"
                refresh()
                item.activated.connect(function(index) {
                    const themes = root.appearance.darkThemes
                    const p = Object.assign({}, root.appearance.preferences, {dark_id: themes[index].id})
                    root.save(p); refresh()
                })
            }
            function refresh() {
                if (!item) return
                item.model = root.appearance.darkThemes.map(function(theme) { return root.label(theme) })
                item.currentIndex = root.selected(root.appearance.darkThemes, root.appearance.preferences.dark_id)
            }
        }
        }
        ThemePreview {
            theme: root.selectedTheme(root.appearance.lightThemes, root.appearance.preferences.light_id)
                || ({id: "", name: "No saved light theme"})
        }
        ThemePreview {
            theme: root.selectedTheme(root.appearance.darkThemes, root.appearance.preferences.dark_id)
                || ({id: "", name: "No saved dark theme"})
        }
        Label {
            Layout.fillWidth: true
            text: "Saved light ID: " + (root.appearance.preferences.light_id || "not set")
            color: runixControlStyle.secondary; wrapMode: Text.Wrap; textFormat: Text.PlainText
        }
        Label {
            Layout.fillWidth: true
            text: "Saved dark ID: " + (root.appearance.preferences.dark_id || "not set")
            color: runixControlStyle.secondary; wrapMode: Text.Wrap; textFormat: Text.PlainText
        }
        Label {
            Layout.fillWidth: true
            text: "Active theme ID: " + (root.appearance.activeID || "unknown")
            color: runixControlStyle.secondary; wrapMode: Text.Wrap; textFormat: Text.PlainText
        }
        Loader {
            id: improveBox; sourceComponent: runixCheckBoxComponent
            property bool restoring: false
            onLoaded: {
                item.text = "Improve contrast"
                item.checked = !!root.appearance.preferences.improve_contrast
                item.checkedChanged.connect(function() {
                    if (improveBox.restoring) return
                    const p = Object.assign({}, root.appearance.preferences, {improve_contrast: item.checked})
                    root.save(p)
                    improveBox.restoring = true
                    item.checked = !!root.appearance.preferences.improve_contrast
                    improveBox.restoring = false
                })
            }
        }
        Rectangle {
            Layout.fillWidth: true
            height: 88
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
        Label {
            id: status; Layout.fillWidth: true; visible: text.length > 0
            color: runixControlStyle.error; textFormat: Text.PlainText; wrapMode: Text.Wrap
        }
        Rectangle { Layout.fillWidth: true; implicitHeight: 1; color: runixControlStyle.separator }
        Label { text: "Theme import editor"; font.bold: true }
        Label {
            Layout.fillWidth: true
            text: "Paste original Theme Studio JSON, or enter a local absolute file path. Import does not select "
                + "the theme. After import, choose it in the matching light or dark slot."
            color: runixControlStyle.secondary
            wrapMode: Text.Wrap
        }
        FieldRow {
            label: "Original JSON"
        Loader {
            id: jsonInput
            objectName: "appearance-import-json"
            Layout.fillWidth: true
            Layout.preferredHeight: runixControlStyle.textAreaHeight
            sourceComponent: runixTextAreaComponent
            onLoaded: {
                item.Accessible.name = "Original JSON"
                item.placeholderText = "Paste original theme JSON"
                item.errorText = Qt.binding(function() { return root.jsonError })
                item.textChanged.connect(function() {
                    if (root.applyingImport) return
                    root.actionRevision++
                    root.importFeedback = ""
                    root.validateImport("json")
                })
            }
        }
        Loader {
            Layout.fillWidth: true
            visible: root.jsonError.length > 0
            sourceComponent: runixFieldErrorComponent
            onLoaded: item.text = Qt.binding(function() { return root.jsonError })
            onHeightChanged: { if (jsonInput.item && jsonInput.item.activeFocus) root.reveal(jsonInput.item) }
        }
        }
        FieldRow {
            label: "Local JSON file path"
        Loader {
            id: filePath
            objectName: "appearance-import-file"
            Layout.fillWidth: true
            sourceComponent: runixTextFieldComponent
            onLoaded: {
                item.Accessible.name = "Local JSON file path"
                item.placeholderText = "Local absolute file path"
                item.errorText = Qt.binding(function() { return root.pathError })
                item.textChanged.connect(function() {
                    root.actionRevision++
                    root.importFeedback = ""
                    root.validateImport("path")
                })
            }
        }
        Loader {
            Layout.fillWidth: true
            visible: root.pathError.length > 0
            sourceComponent: runixFieldErrorComponent
            onLoaded: item.text = Qt.binding(function() { return root.pathError })
            onHeightChanged: { if (filePath.item && filePath.item.activeFocus) root.reveal(filePath.item) }
        }
        }
        Label {
            Layout.fillWidth: true
            text: root.importFeedback
            visible: text.length > 0; textFormat: Text.PlainText; wrapMode: Text.Wrap
            color: runixControlStyle.text
        }
        Label { text: "Contrast diagnostics"; font.bold: true }
        Repeater {
            model: root.appearance.diagnostics || []
            delegate: Label {
                required property var modelData
                Layout.fillWidth: true
                readonly property var diagnostic: modelData.diagnostic
                text: modelData.name + ": " + Number(diagnostic.minimum).toFixed(2)
                    + ":1 / target " + Number(diagnostic.target).toFixed(1)
                    + ":1 · " + (diagnostic.target === 0 ? "Not rated" : diagnostic.passing ? "Pass" : "Below target")
                    + " · " + (diagnostic.changed ? "Adjusted" : "Original")
                    + "\nWorst sample: " + diagnostic.worst.context + " on " + root.colorLabel(diagnostic.worst.color)
                    + " · y=" + Number(diagnostic.worst.y).toFixed(3)
                textFormat: Text.PlainText
                wrapMode: Text.Wrap
                color: runixControlStyle.text
            }
        }
    }
}
