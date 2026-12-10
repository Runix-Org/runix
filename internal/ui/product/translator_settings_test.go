package product

func (s *settingsWindowSuite) TestTranslatorInlineLanguagesSaveAndRollback() {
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
        property var retainedControl: null
        property int revision: 0
        function fail(message) {
            running = false
            console.error("Translator Settings regression at stage " + stage + ": " + message)
            Qt.exit(110 + stage)
        }
        function choose(field, id, query) {
            const control = field === "source" ? panel.sourceLanguageControl
                : field === "preferred" ? panel.preferredLanguageControl : panel.reverseLanguageControl
            if (!control || !control.enabled) return false
            control.clicked()
            const picker = settings.find(
                field === "source" ? "translator-source-choice" : "translator-target-choice", panel)
            if (!picker || !picker.opened) return false
            picker.searchFieldItem.text = query
            return picker.invoke(id, String(picker.snapshot.generation))
        }
        onTriggered: {
            if (++ticks > 300) { fail("timed out"); return }
            switch (stage) {
            case 0:
                if (!window.shortcutStartupResolved || window.searchInfo.loading || !window.visible) return
                window.requestSettingsRoute("translator#translator-languages")
                settings = window.settingsWindow
                stage++
                break
            case 1:
                if (!settings.visible || settings.page !== "translator" || !settings.currentPanel
                        || settings.currentPanel.info.busy
                        || settings.highlightedAnchor !== "translator-languages") return
                panel = settings.currentPanel
                retainedControl = panel.sourceLanguageControl
                revision = panel.info.revision
                if (!choose("preferred", "en", "english")) { fail("preferred picker rejected English"); return }
                if (!panel.info.busy || settings.requestScreenExit(settings.currentScreen.id)) {
                    fail("language save did not block exit"); return
                }
                stage++
                break
            case 2:
                if (panel.info.busy || settings.nativePopupActive) return
                if (panel.info.error || panel.info.revision !== revision + 1
                        || panel.info.languages.targetLanguage !== "en"
                        || panel.info.languages.reverseTargetLanguage !== "ru"
                        || !panel.info.languages.autoReverse) {
                    fail("preferred choice did not atomically exchange destinations"); return
                }
                if (!choose("reverse", "en", "english")) { fail("reverse picker rejected English"); return }
                stage++
                break
            case 3:
                if (panel.info.busy || settings.nativePopupActive) return
                if (panel.info.error || panel.info.languages.targetLanguage !== "ru"
                        || panel.info.languages.reverseTargetLanguage !== "en") {
                    fail("reverse choice did not exchange destinations"); return
                }
                if (!choose("source", "en", "english")) { fail("source picker rejected English"); return }
                stage++
                break
            case 4:
                if (panel.info.busy || settings.nativePopupActive) return
                if (panel.info.error || panel.info.languages.sourceLanguage !== "en"
                        || panel.sourceLanguageControl !== retainedControl
                        || settings.currentScreen.type !== "settings" || settings.screenStack.length !== 1) {
                    fail("inline source save replaced its control or opened a child screen"); return
                }
                revision = panel.info.revision
                panel.info = Object.assign({}, panel.info, {revision: revision - 1})
                if (!choose("source", "auto", "auto")) { fail("source picker did not reopen"); return }
                stage++
                break
            case 5:
                if (panel.info.busy || settings.nativePopupActive) return
                if (!panel.info.error || panel.info.revision !== revision
                        || panel.info.languages.sourceLanguage !== "en" || panel.languages.source !== "en") {
                    fail("rejected save did not restore the committed language"); return
                }
                settings.height = 520
                panel.reverseLanguageControl.forceActiveFocus(Qt.TabFocusReason)
                stage++
                break
            case 6:
                const control = panel.reverseLanguageControl
                const point = control.mapToItem(panel, 0, 0)
                if (point.y < 0 || point.y + control.height > panel.height) {
                    fail("focused reverse language was outside the settings viewport"); return
                }
                settings.actionFooter.backControl.clicked()
                stage++
                break
            case 7:
                if (window.confirmationActive) { fail("immediate language choices left a dirty form"); return }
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
            "translator-auto-translate", "translator-auto-reverse"]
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
                return ["translator-default-provider", "translator-auto-reverse", "translator-auto-translate",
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
                if (control.checked !== expected || panel.openLanguageChoice("source") || panel.openProviderChoice()) {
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
                            || select.count !== 0 || panel.openProviderChoice()) {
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
