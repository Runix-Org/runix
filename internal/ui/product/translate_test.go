package product

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/suite"
	"runix/internal/datadb"
	"runix/internal/launchable"
	"runix/internal/preferences"
	"runix/internal/usage"
)

type translateSuite struct{ suite.Suite }

func TestTranslateSuite(t *testing.T) { suite.Run(t, new(translateSuite)) }

func (s *translateSuite) TestCommandEditorDisabledProviderTranslationAndSessionLifetime() {
	if runQtTestSubprocess(s.T()) {
		return
	}
	root, err := os.MkdirTemp("", "runix-translate-test-")
	s.Require().NoError(err)
	s.T().Cleanup(func() { s.NoError(os.RemoveAll(root)) })
	for _, name := range []string{"CONFIG", "DATA", "STATE", "CACHE"} {
		s.T().Setenv("XDG_"+name+"_HOME", filepath.Join(root, name))
	}
	s.T().Setenv("XDG_DATA_DIRS", root)
	s.T().Setenv("XDG_CONFIG_DIRS", root)
	s.T().Setenv("QT_QUICK_BACKEND", "software")
	s.T().Setenv("QT_QUICK_CONTROLS_STYLE", "Basic")
	data, err := datadb.Open(context.Background(), datadb.Environment{DataHome: filepath.Join(root, "DATA")})
	s.Require().NoError(err)
	values := preferences.NewDatabase(data)
	s.Require().NoError(values.Update(func(settings map[string]json.RawMessage) error {
		settings["shortcut_onboarding_dismissed"] = json.RawMessage("true")
		return nil
	}))
	s.NoError(data.Close(context.Background()))
	s.Require().NoError(preferences.New(filepath.Join(root, "CONFIG")).Update(
		func(settings map[string]json.RawMessage) error {
			settings["translation"] = json.RawMessage(
				`{"defaultProvider":"","autoTranslate":false,"enabledProviders":[]}`,
			)
			return nil
		},
	))
	original := document
	defer func() { document = original }()
	body := bytes.TrimSpace(original)
	document = append(append([]byte(nil), body[:len(body)-1]...), []byte(translateDriver)...)
	s.Require().NoError(Run([]string{"translate-test", "-platform", "offscreen"}, Options{
		ActivationSocket: filepath.Join(root, "activation.sock"), InitialOperation: "show",
	}))
	store, err := usage.Open(context.Background(), usage.Environment{StateHome: filepath.Join(root, "STATE")})
	s.Require().NoError(err)
	defer func() { s.NoError(store.Close(context.Background())) }()
	counts, err := store.Load(context.Background())
	s.Require().NoError(err)
	s.Equal(int64(3), counts[launchable.Identity{ProviderID: "runix", ItemID: "translate"}].Count)
	data, openErr := datadb.Open(context.Background(), datadb.Environment{DataHome: filepath.Join(root, "DATA")})
	s.Require().NoError(openErr)
	defer func() { s.NoError(data.Close(context.Background())) }()
	settings, readErr := preferences.NewDatabase(data).Read()
	s.Require().NoError(readErr)
	for _, value := range settings {
		s.NotContains(string(value), "private editor text")
	}
}

const translateDriver = `
    Timer {
        interval: 20
        running: true
        repeat: true
        property int stage: 0
        property int ticks: 0
        property var events: null
        property var captured: null
        property string selectedID: ""
        property bool dispatching: false
        property string beforePaste: ""
        property var comparisonOriginal: null
        property real comparisonScrollY: 0
        property var sourceViewState: null
        property var removedComparisonID: null
        function fail(message) {
            running = false
            console.error("Translate regression at stage " + stage + ": " + message)
            Qt.exit(80 + stage)
        }
        function source() { return translatePanel.item ? translatePanel.item.focusControl : null }
        function findChoice(item, name) {
            if (!item) return null
            if (item.objectName === name) return item
            for (const child of item.children || []) {
                const found = findChoice(child, name)
                if (found) return found
            }
            return null
        }
        function choose(name, id) {
            const picker = findChoice(translatePanel.item, name)
            return picker && picker.open() && picker.invoke(id, String(picker.snapshot.generation))
        }
        onTriggered: {
            if (dispatching) return
            dispatching = true
            try {
            if (++ticks > 300) { fail("timed out"); return }
            switch (stage) {
            case 0:
                if (!window.shortcutStartupResolved || window.searchInfo.loading || !window.searchContext) return
                events = Qt.createQmlObject('import QtTest; TestEvent {}', window.searchContext.queryControl)
                window.searchContext.submitQuery("Translate")
                stage++
                break
            case 1:
                if (window.searchInfo.loading || !window.searchInfo.activation_enabled) return
                if (window.searchInfo.selected_provider !== "runix") { fail("command not selected"); return }
                selectedID = window.searchInfo.selected_id
                window.searchContext.activatePrimary()
                stage++
                break
            case 2:
                if (!window.translateOpen || !source() || !source().activeFocus) return
                if (source().text || window.translateInfo.source || window.openTranslateFromCommand()) {
                    fail("ordinary activation imported text or reopened the active session"); return
                }
                source().insert(0, "private editor text")
                source().cursorPosition = source().length
                events.keyClick(Qt.Key_Return, Qt.NoModifier, 0)
                stage++
                break
            case 3:
                if (window.translateInfo.source !== "private editor text\n") {
                    fail("Enter was not a native newline"); return
                }
                captured = window.contextActions[0]
                source().insert(source().length, "second line")
                if (window.dispatchContextAction(captured, captured.context)) {
                    fail("stale primary action accepted changed text"); return
                }
                source().select(0, 7)
                events.keyClick(Qt.Key_C, Qt.ControlModifier, 0)
                if (source().selectedText !== "private") { fail("native Copy lost selection"); return }
                events.keyClick(Qt.Key_Return, Qt.ControlModifier, 0)
                stage++
                break
			case 4:
				if (window.confirmationActive) { fail("manual translation opened a dialog"); return }
				if (window.translateInfo.state !== "disabled" || !source().text || window.translateInfo.canCopy) {
					fail("disabled-provider translation changed source or exposed a result"); return
				}
				stage++
				break
			case 5:
				if (window.confirmationActive || window.nativePopupActive) return
				if (window.translateInfo.state !== "disabled" || !source().text) {
					fail("disabled-provider state changed after opening the session"); return
				}
				if (!choose("translate-provider-choice", "yandex")
						|| !choose("translate-source-choice", "en")
						|| window.translateInfo.sourceChoice !== "en"
						|| window.translateInfo.sourceMode !== "explicit"
						|| !choose("translate-source-choice", "auto")) {
					fail("provider/source choices did not reach the session"); return
				}
				if (!choose("translate-target-choice", "en")
						|| window.translateInfo.targetChoice !== "en"
						|| window.translateInfo.targetMode !== "explicit"
						|| !choose("translate-target-choice", "automatic")
						|| window.translateInfo.targetMode !== "automatic") {
					fail("target selection did not switch between explicit and automatic modes"); return
				}
				const beforeBrowse = window.translateInfo.source
                window.toggleActions()
                if (!actionPanel.item.opened || window.translateInfo.source !== beforeBrowse) {
                    fail("opening Actions changed the translation session"); return
                }
                const required = ["primary", "copy-source", "paste-source", "change-provider",
					"change-source", "change-target", "swap", "clear", "compare", "default-provider",
					"open-settings"]
                for (const id of required) {
                    if (!window.contextActions.some(action => action.id === id)) {
                        fail("missing Translate action " + id); return
                    }
                }
                if (window.contextActions.find(action => action.id === "compare").enabled) {
                    fail("Compare was enabled without a current Ready result"); return
                }
                const sourceCopyButton = findChoice(translatePanel.item, "translate-copy-source")
                const resultCopyButton = findChoice(translatePanel.item, "translate-copy")
                if (!sourceCopyButton || !resultCopyButton || !sourceCopyButton.visible || !resultCopyButton.visible
                        || !sourceCopyButton.iconOnly || !resultCopyButton.iconOnly
                        || !sourceCopyButton.available || resultCopyButton.available
                        || sourceCopyButton.item.Accessible.name !== "Copy Original Text"
                        || resultCopyButton.item.Accessible.name !== "Copy Translation") {
                    fail("copy controls did not expose accessible names and shared eligibility"); return
                }
                stage++
                break
            case 6:
                if (!actionPanel.item.opened) return
                events.keyClick(Qt.Key_Escape, Qt.NoModifier, 0)
                stage++
                break
            case 7:
                if (actionPanel.item.opened) return
                if (!window.translateOpen || !source().activeFocus || source().selectedText !== "private") {
                    fail("Actions close lost the translation editor selection"); return
                }
                beforePaste = source().text
                source().select(0, 7)
                source().copy()
                source().select(8, 14)
                const paste = window.contextActions.find(action => action.id === "paste-source")
                if (!window.dispatchContextAction(paste, paste.context)) { fail("Paste Source rejected"); return }
                stage = 22
                break
            case 22:
                if (source().text !== beforePaste.slice(0, 8) + "private" + beforePaste.slice(14)) {
                    fail("explicit Paste did not replace the native selection"); return
                }
                source().undo()
                if (source().text !== beforePaste) { fail("Paste bypassed native Undo"); return }
                const copy = window.contextActions.find(action => action.id === "copy-source")
                if (!window.dispatchContextAction(copy, copy.context)) { fail("Copy Source rejected"); return }
                stage = 30
                break
            case 30:
                const copyFeedbackButton = findChoice(translatePanel.item, "translate-copy-source")
                const copyStatus = findChoice(translatePanel.item, "translate-status")
                // Qt's offscreen clipboard stores the text but does not confirm ownership.
                if (!window.translateInfo.error.includes("Could not copy")
                        || !copyStatus || copyStatus.text !== window.translateInfo.error
                        || !copyFeedbackButton || copyFeedbackButton.iconName === "check") {
                    fail("clipboard failure showed a success check or missing error feedback"); return
                }
                source().selectAll()
                source().paste()
                if (source().text !== beforePaste) { fail("Copy Source did not copy full source"); return }
                const disabled = window.contextActions.find(action => action.id === "swap")
                if (disabled.enabled || window.dispatchContextAction(disabled, disabled.context)) {
                    fail("unknown Auto Swap was dispatched"); return
                }
                const swapButton = findChoice(translatePanel.item, "translate-swap")
                if (!swapButton || swapButton.iconName !== "arrow-left-right" || !swapButton.iconOnly
                        || swapButton.available || !swapButton.item
                        || swapButton.item.Accessible.name !== "Swap Languages and Texts"
                        || !swapButton.item.Accessible.description) {
                    fail("Swap control is not a permanently visible, accessible icon button"); return
                }
                const change = window.contextActions.find(action => action.id === "change-source")
                if (!window.dispatchContextAction(change, change.context)) { fail("picker action rejected"); return }
                stage = 20
                break
            case 20:
                if (!window.translationPopupActive) return
                events.keyClick(Qt.Key_Escape, Qt.NoModifier, 0)
                stage = 21
                break
            case 21:
                if (window.translationPopupActive) return
                if (!source().activeFocus) { fail("picker action lost Source focus"); return }
                beforePaste = source().text
                source().select(0, 7)
                const settingsAction = window.contextActions.find(action => action.id === "open-settings")
                if (!window.dispatchContextAction(settingsAction, settingsAction.context)) {
                    fail("Settings action rejected"); return
                }
                stage = 23
                break
            case 23:
                if (!window.settingsWindow.visible || window.settingsWindow.page !== "translator"
                        || window.settingsWindow.highlightedAnchor !== "translator-default-provider") return
                if (!window.translateOpen || source().text !== beforePaste || source().selectedText !== "private") {
                    fail("independent Settings replaced the Translate editor"); return
                }
                if (!window.settingsWindow.updateSearch("translation providers")) {
                    fail("Translator settings search was rejected"); return
                }
                stage = 24
                break
            case 24:
                const destinations = window.settingsWindow.searchResults
                if (!destinations.length) return
                if (destinations[0].route.page !== "translator"
                        || destinations[0].route.anchor !== "translator-providers") {
                    fail("Translator search did not use the canonical provider anchor"); return
                }
                window.settingsWindow.clearSearch(false)
                if (!window.settingsWindow.requestNavigation({action: "close"})) {
                    fail("Settings close was rejected"); return
                }
                stage = 25
                break
            case 25:
                if (window.settingsWindow.visible || !source().activeFocus) return
                if (!window.translateOpen || source().text !== beforePaste || source().selectedText !== "private") {
                    fail("Settings close lost native editor state"); return
                }
                sourceViewState = translatePanel.item.inspectViewState()
                comparisonOriginal = JSON.parse(JSON.stringify(window.translateInfo))
                const staleFixture = JSON.parse(JSON.stringify(comparisonOriginal))
                staleFixture.result = "previous translation"
                staleFixture.resultStale = true
                staleFixture.resultPreliminary = false
                staleFixture.resultProvider = "yandex"
                staleFixture.actualSource = "en"
                staleFixture.actualTarget = "fr"
                staleFixture.autoTranslate = false
                staleFixture.state = "awaiting_input"
                staleFixture.status = "Out of date. Translate to update."
                staleFixture.languageNames = {en: "English", fr: "French"}
                translatePanel.item.updateSnapshot(staleFixture)
                const staleCaption = findChoice(translatePanel.item, "translate-result")
                const staleStatus = findChoice(translatePanel.item, "translate-status")
                const staleOrigin = findChoice(translatePanel.item, "translate-result-origin")
                const idleSpinner = findChoice(translatePanel.item, "translate-result-busy")
                if (!staleCaption || staleCaption.text !== "previous translation"
                        || !staleStatus || staleStatus.text !== "Out of date. Translate to update."
                        || !staleOrigin || !staleOrigin.text.includes("yandex")
                        || !staleOrigin.text.includes("English") || !staleOrigin.text.includes("French")
                        || idleSpinner.visible) {
                    fail("manual stale result did not show update guidance without a spinner"); return
                }
                const pendingFixture = JSON.parse(JSON.stringify(staleFixture))
                pendingFixture.autoTranslate = true
                pendingFixture.state = "pending"
                pendingFixture.resultPreliminary = true
                translatePanel.item.updateSnapshot(pendingFixture)
                const preliminaryTitle = findChoice(translatePanel.item, "translate-result-origin")
                if (!findChoice(translatePanel.item, "translate-result").Accessible.name.includes("not yet verified")
                        || !preliminaryTitle.text.includes("Unverified reverse text")) {
                    fail("preliminary reverse text was presented as a verified response"); return
                }
                if (!findChoice(translatePanel.item, "translate-result-busy").visible) {
                    fail("scheduled stale result did not show its busy indicator"); return
                }
                const comparisonFixture = JSON.parse(JSON.stringify(comparisonOriginal))
                comparisonFixture.comparison = {run: 1, items: [
                    {provider: "yandex", state: "ready", text: "stable translation line\n".repeat(30)},
                    {provider: "microsoft", state: "loading", text: ""}
                ]}
                translatePanel.item.updateSnapshot(comparisonFixture)
                stage = 26
                break
            case 26:
                const comparisonText = findChoice(translatePanel.item, "translate-comparison-text-yandex")
                const comparisonDetail = findChoice(translatePanel.item, "translate-comparison-detail")
                if (!comparisonText || !comparisonDetail || !comparisonDetail.contentItem) return
                comparisonText.forceActiveFocus(Qt.TabFocusReason)
                comparisonText.select(0, 6)
                stage = 27
                break
            case 27:
                const scrolledComparison = findChoice(translatePanel.item, "translate-comparison-detail")
                scrolledComparison.contentItem.contentY = 40
                comparisonScrollY = scrolledComparison.contentItem.contentY
                const neighborFailure = JSON.parse(JSON.stringify(window.translateInfo))
                neighborFailure.comparison.items[1].state = "error"
                neighborFailure.comparison.items[1].error = "Could not connect to the translation service."
                translatePanel.item.updateSnapshot(neighborFailure)
                stage = 28
                break
            case 28:
                const retainedText = findChoice(translatePanel.item, "translate-comparison-text-yandex")
                const retainedDetail = findChoice(translatePanel.item, "translate-comparison-detail")
                if (!retainedText || !retainedText.activeFocus || retainedText.selectedText !== "stable"
                        || retainedDetail.contentItem.contentY !== comparisonScrollY) {
                    fail("a neighbor update reset comparison selection, focus or scroll"); return
                }
                removedComparisonID = window.currentScreen.id
                if (!window.requestScreenExit(window.currentScreen.id)) {
                    fail("comparison Back was rejected"); return
                }
                stage = 29
                break
            case 29:
                const restoredSourceState = translatePanel.item.inspectViewState()
                if (!window.translateOpen || source().text !== beforePaste || source().selectedText !== "private"
                        || JSON.stringify(restoredSourceState) !== JSON.stringify(sourceViewState)) {
                    fail("comparison Back ended the session or failed to restore source selection and scroll"); return
                }
                const feedbackView = translatePanel.item
                const feedbackBase = JSON.parse(JSON.stringify(window.translateInfo))
                const testContext = feedbackBase.contextKey + "-feedback-test"
                const withFeedback = fields => Object.assign({}, feedbackBase, fields)
                let feedbackSequence = Number(feedbackBase.effectSequence || 0) + 1
                feedbackView.hasSnapshot = false
                feedbackView.updateSnapshot(withFeedback({ contextKey: testContext,
                    effectContextKey: testContext, effect: "copy-source-ok",
                    effectSequence: String(feedbackSequence)}))
                if (feedbackView.sourceCopyFeedbackVisible || feedbackView.translationCopyFeedbackVisible) {
                    fail("initial snapshot replayed an old copy effect"); return
                }
                feedbackView.hasSnapshot = true
                feedbackSequence++
                feedbackView.updateSnapshot(withFeedback({ contextKey: testContext,
                    effectContextKey: testContext, effect: "copy-source-ok",
                    effectSequence: String(feedbackSequence)}))
                if (!feedbackView.sourceCopyFeedbackVisible) {
                    fail("matching Source success did not start its checkmark timer"); return
                }
                feedbackSequence++
                feedbackView.updateSnapshot(withFeedback({ contextKey: testContext,
                    effectContextKey: testContext, effect: "copy-ok",
                    effectSequence: String(feedbackSequence)}))
                if (!feedbackView.sourceCopyFeedbackVisible || !feedbackView.translationCopyFeedbackVisible) {
                    fail("copy controls did not retain independent success feedback"); return
                }
                feedbackView.updateSnapshot(withFeedback({ contextKey: testContext + "-replacement",
                    effectContextKey: testContext, effect: "copy-ok",
                    effectSequence: String(feedbackSequence)}))
                if (feedbackView.sourceCopyFeedbackVisible || feedbackView.translationCopyFeedbackVisible) {
                    fail("old-context copy feedback survived identity replacement"); return
                }
                feedbackSequence++
                feedbackView.updateSnapshot(withFeedback({ contextKey: testContext + "-replacement",
                    effectContextKey: testContext + "-replacement", effect: "copy-ok",
                    effectSequence: String(feedbackSequence)}))
                if (!feedbackView.translationCopyFeedbackVisible) {
                    fail("matching copy success after identity change was discarded"); return
                }
                feedbackView.updateSnapshot(withFeedback({ contextKey: testContext + "-next",
                    effectContextKey: testContext + "-replacement", effect: "copy-ok",
                    effectSequence: String(feedbackSequence)}))
                if (feedbackView.translationCopyFeedbackVisible) {
                    fail("same-sequence effect replayed on replacement identity"); return
                }
                const replacement = window.pushScreen("notifications-history")
                if (!replacement || window.popScreen(removedComparisonID)
                        || window.currentScreen.id !== replacement) {
                    fail("a stale comparison completion popped a replacement screen"); return
                }
                window.popScreen(replacement)
                translatePanel.item.updateSnapshot(comparisonOriginal)
                events.keyClick(Qt.Key_Escape, Qt.NoModifier, 0)
                stage = 8
                break
            case 8:
                if (window.translateOpen || window.searchInfo.loading) return
                if (window.translateInfo.active || window.translateInfo.source || window.translateInfo.result
                        || window.searchInfo.query !== "Translate" || window.searchInfo.selected_id !== selectedID) {
                    fail("Back retained private content or lost Root Search context"); return
                }
                window.searchContext.activatePrimary()
                stage++
                break
            case 9:
                if (!window.translateOpen || !source().activeFocus) return
                if (source().text) { fail("reopening retained source"); return }
                source().insert(0, "private editor text")
                window.hide()
                stage++
                break
            case 10:
                if (window.translateOpen || window.translateInfo.active || window.translateInfo.source) {
                    fail("hide retained a translation session"); return
                }
                window.show()
                stage++
                break
            case 11:
                if (!window.visible || window.searchInfo.loading || window.launchInfo.busy) return
                window.searchContext.activatePrimary()
                stage++
                break
            case 12:
                if (!window.translateOpen || !source().activeFocus) return
                if (source().text || window.translateInfo.result) { fail("hide/reopen restored content"); return }
                running = false
                events.destroy()
                Qt.quit()
                break
            }
            } finally { dispatching = false }
        }
    }
}
`
