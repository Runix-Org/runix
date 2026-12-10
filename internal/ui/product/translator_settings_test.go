package product

func (s *settingsWindowSuite) TestTranslatorPreferredLanguagesEditorSavesWholeOrder() {
	s.T().Setenv("LC_ALL", "C.UTF-8")
	s.runSettingsWindow(translatorSettingsDriver)
}

func (s *settingsWindowSuite) TestTranslatorTogglesRetainPendingValuesAndRollback() {
	s.runSettingsWindow(translatorToggleDriver)
}

const translatorSettingsDriver = `
    Timer {
        interval: 20
        running: true
        repeat: true
        property int stage: 0
        property int ticks: 0
        property var settings: null
        property var panel: null
        property var editor: null
        property var original: []
        property int revision: 0
        property bool originalRestored: false
        function fail(message) {
            running = false
            console.error("Translator Settings regression at stage " + stage + ": " + message)
            Qt.exit(110 + stage)
        }
        function addFrench() {
            editor.addControl.clicked()
            if (!editor.pickerOpen) return false
            editor.choiceView.filter("French")
            const state = editor.choiceView.snapshot
            if (!state.rows.some(row => row.id === "fr" && row.available)) return false
            editor.choiceView.choose("fr", state.generation)
            return true
        }
        function clickControl(id) {
            const control = editor.findControl(editor, id)
            if (!control || !control.enabled) return false
            control.clicked()
            return true
        }
        onTriggered: {
            if (++ticks > 300) { fail("timed out"); return }
            switch (stage) {
            case 0:
                if (!window.shortcutStartupResolved || window.searchInfo.loading || !window.visible) return
                window.requestSettingsRoute("translator#translator-preferred-languages")
                settings = window.settingsWindow
                stage++
                break
            case 1:
                if (!settings.visible || settings.page !== "translator" || !settings.currentPanel
                        || settings.currentPanel.info.busy
                        || settings.highlightedAnchor !== "translator-preferred-languages") return
                panel = settings.currentPanel
                editor = panel.preferredEditor
                if (!editor || !panel.preferredEdit || !editor.choiceView || !editor.operationView) {
                    fail("ordered editor was not wired to the Settings host"); return
                }
                original = panel.info.languages.preferredLanguages.slice()
                if (!panel.inspection.controls.includes("preferred-add")
                        || !panel.inspection.controls.includes("preferred-language-picker")
                        || !panel.inspection.controls.includes("preferred-" + original[0] + "-remove")) {
                    fail("ordered controls were not exposed to native interaction"); return
                }
                revision = panel.info.revision
                panel.info = Object.assign({}, panel.info, {revision: revision - 1})
                if (!addFrench()) { fail("picker did not accept French"); return }
                if (panel.preferredEdit.localValue.indexOf("fr") < 0) { fail("add did not update draft order"); return }
                stage++
                break
            case 2:
                if (panel.info.busy) return
                if (!panel.info.error || JSON.stringify(panel.preferredEdit.localValue) !== JSON.stringify(original)) {
                    fail("failed save did not show feedback and restore the committed list"); return
                }
                panel.info = Object.assign({}, panel.info, {revision: revision, error: ""})
                if (!addFrench()) { fail("picker did not accept French on retry"); return }
                stage++
                break
            case 3:
                if (panel.info.busy) return
                const savedLanguages = panel.info.languages.preferredLanguages
                if (panel.info.error || panel.info.revision !== revision + 1
                        || savedLanguages[savedLanguages.length - 1] !== "fr") {
                    fail("preferred languages were not saved as one complete list"); return
                }
                if (!clickControl("preferred-fr-up")) { fail("Move up control was unavailable"); return }
                stage++
                break
            case 4:
                if (panel.info.busy) return
                const frenchIndex = panel.info.languages.preferredLanguages.indexOf("fr")
                if (frenchIndex > 0) {
                    if (!clickControl("preferred-fr-up")) { fail("Move up control was unavailable"); return }
                    return
                }
                if (frenchIndex !== 0 || !clickControl("preferred-fr-remove")) {
                    fail("reorder or remove control was unavailable"); return
                }
                stage++
                break
            case 5:
                if (panel.info.busy) return
                if (!originalRestored) {
                    if (JSON.stringify(panel.info.languages.preferredLanguages) !== JSON.stringify(original)) {
                        fail("remove did not restore the original ordered list"); return
                    }
                    originalRestored = true
                }
                if (panel.info.languages.preferredLanguages.length > 1) {
                    const remaining = panel.info.languages.preferredLanguages
                    if (!clickControl("preferred-" + remaining[remaining.length - 1] + "-remove")) {
                        fail("Remove control was unavailable"); return
                    }
                    return
                }
                const finalID = panel.info.languages.preferredLanguages[0]
                const lastRemove = editor.findControl(editor, "preferred-" + finalID + "-remove")
                if (!lastRemove || lastRemove.enabled || panel.preferredEdit.localValue.length !== 1) {
                    fail("final-language protection failed"); return
                }
                settings.actionFooter.backControl.clicked()
                stage++
                break
            case 6:
                if (window.confirmationActive) { fail("saved list left a dirty Settings draft"); return }
                if (!settings.visible) Qt.quit()
            }
        }
    }
}
`

const translatorToggleDriver = `
    Timer {
        interval: 20
        running: true
        repeat: true
        property int stage: 0
        property int ticks: 0
        property int index: 0
        property var settings: null
        property var panel: null
        property var control: null
        property var changes: []
        property bool expected: false
        property int revision: 0
        property string backColor: ""
        property var backChanges: []
        readonly property var ids: ["translator-provider-yandex", "translator-provider-route-yandex",
            "translator-auto-translate"]
        function fail(message) {
            running = false
            console.error("Translator toggle regression: " + ids[index] + ": " + message)
            Qt.exit(118)
        }
        function record() { changes = changes.concat([control.checked]) }
        function recordBack() {
            backChanges = backChanges.concat([String(settings.actionFooter.backControl.contentItem.item.color)])
        }
        function toggle(value) {
            control.checked = value
            control.toggled()
        }
        function stableControls() {
                return ["translator-default-provider", "translator-auto-translate",
                    "translator-provider-yandex", "translator-provider-route-yandex",
                    "translator-provider-google", "translator-provider-route-google"].every(function(id) {
                    const item = settings.find(id, panel)
                    return item && (id === "translator-default-provider"
                        ? item.enabled === !!panel.info.default_provider : item.enabled)
                }) && String(settings.actionFooter.backControl.contentItem.item.color) === backColor
        }
        onTriggered: {
            if (++ticks > 200) { fail("timed out"); return }
            switch (stage) {
            case 0:
                if (!window.shortcutStartupResolved || window.searchInfo.loading || !window.visible) return
                window.requestSettingsRoute("translator#translator-providers")
                settings = window.settingsWindow
                stage++
                break
            case 1:
                if (!settings.visible || settings.page !== "translator" || !settings.currentPanel
                        || settings.currentPanel.info.busy) return
                panel = settings.currentPanel
                control = settings.find(ids[index], panel)
                if (!control || !control.enabled) { fail("control is unavailable"); return }
                expected = !control.checked
                revision = panel.info.revision
                changes = []
                backColor = String(settings.actionFooter.backControl.contentItem.item.color)
                backChanges = []
                settings.actionFooter.backControl.contentItem.item.colorChanged.connect(recordBack)
                control.checkedChanged.connect(record)
                toggle(expected)
                if (!panel.info.busy || control.checked !== expected
                        || JSON.stringify(changes) !== JSON.stringify([expected]) || !stableControls()) {
                    fail("pending publication reverted the choice or dimmed the page"); return
                }
                control.checkedChanged.disconnect(record)
                settings.actionFooter.backControl.clicked()
                if (settings.actionFooter.backControl.enabled || settings.requestScreenExit(settings.currentScreen.id)
                        || !settings.visible || backChanges.length) {
                    fail("pending Back changed color or admitted exit"); return
                }
                toggle(!expected)
                if (control.checked !== expected || panel.preferredEditor.addControl.enabled
                        || panel.preferredEditor.pickerOpen) {
                    fail("pending input changed the choice or opened another editor"); return
                }
                stage++
                break
            case 2:
                if (panel.info.busy) return
                if (panel.info.error || panel.info.revision !== revision + 1
                        || settings.find(ids[index], panel) !== control || control.checked !== expected
                        || !settings.actionFooter.backControl.enabled || backChanges.length) {
                    fail("completion duplicated the write, replaced the control or lost its value"); return
                }
                if (ids[index] === "translator-provider-yandex") {
                    const select = settings.find("translator-default-provider", panel)
                    if (panel.info.default_provider || select.displayText !== "None" || select.enabled
                            || select.count !== 0) {
                        fail("last provider Off did not expose a disabled None selector"); return
                    }
                }
                revision = panel.info.revision
                panel.info = Object.assign({}, panel.info, {revision: revision - 1})
                changes = []
                control.checkedChanged.connect(record)
                toggle(!expected)
                if (!panel.info.busy || control.checked !== !expected || !stableControls()) {
                    fail("failed-save attempt did not retain its pending choice"); return
                }
                stage++
                break
            case 3:
                if (panel.info.busy) return
                control.checkedChanged.disconnect(record)
                settings.actionFooter.backControl.contentItem.item.colorChanged.disconnect(recordBack)
                if (!panel.info.error || panel.info.revision !== revision || control.checked !== expected
                        || !settings.actionFooter.backControl.enabled || backChanges.length
                        || JSON.stringify(changes) !== JSON.stringify([!expected, expected])) {
                    fail("rejected save did not roll back once to the committed value"); return
                }
                if (++index === ids.length) { stage = 4; return }
                stage = 1
                break
            case 4:
                control = settings.find("translator-provider-google", panel)
                if (!control || !control.enabled || control.checked) {
                    fail("Google enable control is unavailable"); return
                }
                toggle(true)
                stage++
                break
            case 5:
                if (panel.info.busy) return
                const defaultSelect = settings.find("translator-default-provider", panel)
                if (panel.info.error || panel.info.default_provider !== "google"
                        || !defaultSelect.enabled || defaultSelect.displayText !== "Google"
                        || defaultSelect.count !== 1) {
                    fail("first enabled provider did not restore the default selector"); return
                }
                Qt.quit()
                break
            }
        }
    }
}
`
