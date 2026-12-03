package product

func (s *settingsWindowSuite) TestTranslatorLanguageEditorValidationAndConflicts() {
	s.runSettingsWindow(translatorSettingsDriver)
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
        property var retainedLink: null
        property int savedRevision: 0
        property bool expectedAutoTranslate: false
        function fail(message) {
            running = false
            console.error("Translator Settings regression at stage " + stage + ": " + message)
            Qt.exit(110 + stage)
        }
        function choose(field, id, query) {
            const control = field === "source" ? panel.sourceLanguageControl
                : field === "preferred" ? panel.preferredLanguageControl : panel.reverseLanguageControl
            if (!control || !control.enabled || control.objectName !== "translator-" + field + "-language") return false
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
                window.requestSettingsRoute("translator#translator-integration")
                settings = window.settingsWindow
                stage++
                break
            case 1:
                if (!settings.visible || settings.page !== "translator" || !settings.currentPanel
                        || settings.currentPanel.info.busy
                        || settings.highlightedAnchor !== "translator-integration") return
                window.requestSettingsRoute("translator#translator-providers")
                stage = 102
                break
            case 102:
                if (settings.highlightedAnchor !== "translator-providers") return
                panel = settings.currentPanel
                if (!panel.openEditor()) { fail("language editor did not open"); return }
                if (panel.dirty || panel.inspect().language_error) {
                    fail("opening languages revealed an error or changed the baseline"); return
                }
                if (!panel.closeEditor() || !panel.openEditor()) {
                    fail("unchanged languages did not return and reopen"); return
                }
                stage = 2
                break
            case 2:
                if (!choose("preferred", "en", "english")) { fail("preferred picker rejected English"); return }
                if (!choose("preferred", panel.draftBase.preferred, "") || panel.dirty) {
                    fail("reverted language tuple remained dirty"); return
                }
                if (!choose("preferred", "en", "english")) { fail("preferred picker did not reopen"); return }
                if (!panel.dirty || !panel.languageError || panel.dispatchAction("save")) {
                    fail("equal preferred/reverse languages could be submitted with Auto Reverse"); return
                }
                if (!choose("reverse", "ru", "russian") || panel.languageError || !panel.canSubmitLanguages) {
                    fail("reverse search hid the retained preferred language or rejected a valid tuple"); return
                }
                if (!choose("source", "en", "english") || panel.languageError || !panel.canSubmitLanguages) {
                    fail("an explicit same-language source default was rejected: " + JSON.stringify({
                        error: panel.languageError, draft: panel.draft, choices: panel.choiceSnapshot("source"),
                        popup: settings.find("translator-source-choice", panel).inspect()})); return
                }
                settings.height = 520
                stage = 100
                break
            case 100:
                panel.reverseLanguageControl.forceActiveFocus(Qt.TabFocusReason)
                stage = 101
                break
            case 101:
                const control = panel.reverseLanguageControl
                const point = control.mapToItem(panel, 0, 0)
                if (point.y < 0 || point.y + control.height > panel.height) {
                    fail("focused reverse language control was outside the settings viewport"); return
                }
                if (!panel.dispatchAction("save")) { fail("valid tuple was not submitted"); return }
                if (!panel.info.busy || settings.requestScreenExit(settings.currentScreen.id)
                        || panel.dispatchAction("save")) {
                    fail("pending language Submit admitted another write or exit"); return
                }
                stage = 3
                break
            case 3:
                if (panel.info.busy || panel.editorOpen) return
                if (panel.info.error || panel.info.languages.sourceLanguage !== "en"
                        || panel.info.languages.targetLanguage !== "en"
                        || panel.info.languages.reverseTargetLanguage !== "ru" || !panel.info.languages.autoReverse) {
                    fail("Submit did not commit the complete language tuple"); return
                }
                if (!panel.openEditor() || !choose("source", "auto", "auto")) {
                    fail("second language draft did not open"); return
                }
                savedRevision = panel.draftBaseRevision
                stage = 30
                break
            case 30:
                if (settings.nativePopupActive) return
                if (!choose("source", "en", "english") || panel.dirty) {
                    fail("reverted source remained dirty"); return
                }
                retainedLink = panel.sourceLanguageControl
                retainedLink.forceActiveFocus()
                expectedAutoTranslate = !panel.info.auto_translate
                panel.send({action: "set_auto_translate", autoTranslate: expectedAutoTranslate})
                stage = 4
                break
            case 4:
                if (panel.info.busy || panel.info.revision === savedRevision) return
                if (panel.info.auto_translate !== expectedAutoTranslate) {
                    fail("Auto Translate did not commit the explicit choice"); return
                }
                if (panel.sourceLanguageControl !== retainedLink || !retainedLink.activeFocus) {
                    fail("a committed publication replaced the language control or lost focus"); return
                }
                if (!panel.editorOpen || panel.dirty || panel.draft.source !== "en"
                        || panel.draftBaseRevision !== savedRevision) {
                    fail("another committed setting moved the reverted language baseline"); return
                }
                if (!choose("source", "auto", "auto") || !panel.dirty) {
                    fail("conflicting language draft was not retained"); return
                }
                if (!panel.dispatchAction("save")) { fail("stale draft did not reach conflict validation"); return }
                stage++
                break
            case 5:
                if (panel.info.busy || !panel.info.error) return
                if (!panel.editorOpen || !panel.dirty || panel.draft.source !== "auto"
                        || panel.info.languages.sourceLanguage !== "en") {
                    fail("stale Submit overwrote the committed tuple or discarded the retryable draft"); return
                }
                settings.actionFooter.backControl.clicked()
                stage++
                break
            case 6:
                if (!window.confirmationActive) return
                confirmationDialog.item.cancelControl.clicked()
                stage++
                break
            case 7:
                if (window.confirmationActive || window.confirmationRestorePending) return
                if (!panel.editorOpen || !panel.dirty || panel.draft.source !== "auto") {
                    fail("Keep editing discarded the language draft"); return
                }
                settings.actionFooter.backControl.clicked()
                stage++
                break
            case 8:
                if (!window.confirmationActive) return
                confirmationDialog.item.confirmControl.clicked()
                stage++
                break
            case 9:
                if (window.confirmationActive || window.confirmationRestorePending || settings.nativePopupActive) return
                if (panel.editorOpen || panel.dirty || panel.info.languages.sourceLanguage !== "en") {
                    fail("Discard did not preserve the committed language defaults"); return
                }
                settings.requestNavigation({action: "close"})
                stage++
                break
            case 10:
                if (!settings.visible) Qt.quit()
            }
        }
    }
}
`
