package product

import (
	"bytes"
	"os"
	"path/filepath"
)

func (s *calculatorViewSuite) TestProductPreservesNavigationAndInvalidatesCapturedActions() {
	if runQtTestSubprocess(s.T()) {
		return
	}
	root, err := os.MkdirTemp("", "runix-calc-")
	s.Require().NoError(err)
	s.T().Cleanup(func() { s.NoError(os.RemoveAll(root)) })
	for _, name := range []string{"CONFIG", "DATA", "STATE", "CACHE"} {
		s.T().Setenv("XDG_"+name+"_HOME", filepath.Join(root, name))
	}
	s.T().Setenv("XDG_DATA_DIRS", root)
	s.T().Setenv("XDG_CONFIG_DIRS", root)
	s.T().Setenv("QT_QUICK_BACKEND", "software")
	s.T().Setenv("QT_QUICK_CONTROLS_STYLE", "Basic")
	seedShortcutOnboardingDismissed(s.T(), filepath.Join(root, "DATA"))
	applications := filepath.Join(root, "DATA", "applications")
	s.Require().NoError(os.MkdirAll(applications, 0o700))
	helper := filepath.Join(root, "helper")
	// #nosec G306 -- This private harmless helper must be executable if a regression dispatches it.
	s.Require().NoError(os.WriteFile(helper, []byte("#!/bin/sh\nexit 0\n"), 0o700))
	entry := "[Desktop Entry]\nType=Application\nName=1+2*3\nKeywords=2+3;\nExec=" + helper + "\n"
	s.Require().NoError(os.WriteFile(filepath.Join(applications, "calculator-fixture.desktop"), []byte(entry), 0o600))
	original := document
	defer func() { document = original }()
	body := bytes.TrimSpace(original)
	document = append(append([]byte(nil), body[:len(body)-1]...), []byte(calculatorSelectionDriver)...)
	s.Require().NoError(Run([]string{"calculator-selection-test", "-platform", "offscreen"}, Options{
		ActivationSocket: filepath.Join(root, "activation.sock"), InitialOperation: "show",
	}))
}

const calculatorSelectionDriver = `
    Timer {
        interval: 20
        running: true
        repeat: true
        property int stage: 0
        property int ticks: 0
        property var captured: null
        property var previousRevisions: null
        property var previousRouteRevision: 0
        property var retainedLayout: null
        function checkRetainedPresentation() {
            if (!retainedLayout) return true
            const loader = find("calculator-card", window.contentItem), card = loader.item
            const results = find("search-results", window.contentItem)
            const footer = find("context-footer", window.contentItem).item
            const pair = [card.info.expression, card.info.answer]
            const layout = [loader.y, loader.height, results.y, results.height]
            if (!loader.visible || !card.visible || card.implicitHeight !== 176
                    || JSON.stringify(layout) !== JSON.stringify(retainedLayout)
                    || !card.selected || !["1+1:2", "1+11:12"].includes(pair.join(":"))
                    || footer.primaryControl.text !== captured.label || !footer.actionsControl.visible
                    || results.item.inspect().empty_state) {
                fail("replacement changed card geometry, selection, expression/answer pair or footer"); return false
            }
            if (window.searchPresentationPending && (card.inputAllowed
                    || footer.primaryControl.enabled || footer.actionsControl.enabled)) {
                fail("retained presentation remained actionable"); return false
            }
            return true
        }
        function fail(message) {
            console.error("Calculator selection regression at stage " + stage + ": " + message)
            Qt.exit(30 + stage)
        }
        function find(name, owner) {
            if (owner.objectName === name) return owner
            for (const child of owner.children || []) {
                const found = find(name, child)
                if (found) return found
            }
            return null
        }
        function checkHelpInput() {
            const loader = find("calculator-card", window.contentItem)
            const card = loader.item, button = card.helpControl
            let helps = 0, copies = 0, selections = 0
            const countHelp = function() { helps++ }
            const countCopy = function() { copies++ }
            const countSelection = function() { selections++ }
            card.helpRequested.connect(countHelp)
            card.activated.connect(countCopy)
            card.selectionRequested.connect(countSelection)
            const before = JSON.stringify(window.calculatorInfo)
            const events = Qt.createQmlObject('import QtTest; TestEvent {}', button)
            events.mouseMove(button, button.width / 2, button.height / 2, 0, Qt.NoButton, Qt.NoModifier)
            events.mousePress(button, button.width / 2, button.height / 2, Qt.LeftButton, Qt.NoModifier, 0)
            events.mouseRelease(button, button.width / 2, button.height / 2, Qt.LeftButton, Qt.NoModifier, 0)
            window.searchContext.queryControl.forceActiveFocus()
            for (let i = 0; i < 4 && !button.activeFocus; i++)
                events.keyClick(Qt.Key_Tab, Qt.NoModifier, 0)
            if (!button.activeFocus) { fail("help is not reachable with Tab"); return false }
            events.keyClick(Qt.Key_Return, Qt.NoModifier, 0)
            events.keyClick(Qt.Key_Space, Qt.NoModifier, 0)
            events.destroy()
            card.helpRequested.disconnect(countHelp)
            card.activated.disconnect(countCopy)
            card.selectionRequested.disconnect(countSelection)
            window.searchContext.queryControl.forceActiveFocus()
            if (helps !== 3 || copies !== 0 || selections !== 0
                    || window.selectedTarget.kind !== "launchable"
                    || window.searchInfo.query !== "2+3" || JSON.stringify(window.calculatorInfo) !== before) {
                fail("help input propagated into Copy, selection or evaluation"); return false
            }
            return true
        }
        onTriggered: {
            if (++ticks > 300) { fail("timed out"); return }
            switch (stage) {
            case 0:
                if (!window.shortcutStartupResolved
                        || window.searchInfo.loading || !window.visible) return
                window.searchContext.submitQuery("1+2*3")
                stage++
                break
            case 1:
                if (window.calculatorInfo.status !== "ready" || window.searchInfo.loading) return
                if (window.selectedTarget.kind !== "calculator" || window.calculatorInfo.answer !== "7") {
                    fail("new ready expression did not prefer its card"); return
                }
                captured = window.contextActions[0]
                window.toggleActions()
                if (!actionPanel.item.opened) { fail("Actions did not open"); return }
                window.searchContext.submitQuery("2+3")
                window.searchContext.moveSelection(1)
                if (window.dispatchContextAction(captured, captured.context) || actionPanel.item.opened) {
                    fail("query replacement retained an actionable old answer"); return
                }
                stage++
                break
            case 2:
                if (window.calculatorInfo.status !== "ready" || window.searchInfo.loading) return
                if (window.calculatorInfo.answer !== "5" || window.selectedTarget.kind !== "launchable"
                        || !window.searchInfo.selected_id) {
                    fail("late answer stole deliberate ordinary selection"); return
                }
                running = false // QtTest input pumps events; do not reenter this stage.
                if (!checkHelpInput()) return
                running = true
                window.searchContext.moveSelection(-1)
                if (window.selectedTarget.kind !== "calculator") { fail("Up did not enter card"); return }
                captured = window.contextActions[0]
                if (!window.dispatchContextAction(captured, captured.context)) {
                    fail("current primary copy was rejected"); return
                }
                if (!window.visible || window.searchInfo.query !== "2+3"
                        || window.launchInfo.busy || window.settingsOpen) {
                    fail("copy altered launch lifecycle, query or Settings navigation"); return
                }
                window.searchContext.submitQuery("100 +")
                if (window.dispatchContextAction(captured, captured.context)) {
                    fail("incomplete input retained old copy"); return
                }
                stage++
                break
            case 3:
                window.searchContext.submitQuery("2+3")
                stage++
                break
            case 4:
                if (window.calculatorInfo.status !== "ready" || window.searchInfo.loading
                        || window.selectedTarget.kind !== "calculator") return
                if (window.settingsOpen) { window.settingsWindow.requestNavigation({action: "close"}); return }
                captured = window.contextActions.find(value => value.id === "configure-calculator")
                if (!captured) { fail("calculator card has no Configure action"); return }
                previousRevisions = [window.calculatorInfo.input_revision, window.calculatorInfo.result_revision]
                previousRouteRevision = window.settingsWindow.navigation.revision
                window.toggleActions()
                if (!actionPanel.item.opened) { fail("calculator Actions did not open"); return }
                stage++
                break
            case 5:
                window.searchContext.submitQuery("4+4")
                stage++
                break
            case 6:
                if (window.searchInfo.query !== "4+4" || window.searchInfo.loading
                        || window.calculatorInfo.input_revision === previousRevisions[0]) return
                const accepted = window.dispatchContextAction(captured, captured.context)
                if (accepted || window.settingsOpen || actionPanel.item.opened
                        || window.settingsWindow.navigation.revision !== previousRouteRevision) {
                    fail("stale Configure changed the Settings route"); return
                }
                stage++
                break
            case 7:
                if (window.calculatorInfo.status !== "ready" || window.searchInfo.loading
                        || window.selectedTarget.kind !== "calculator") return
                captured = window.contextActions.find(value => value.id === "configure-calculator")
                window.toggleActions()
                if (!actionPanel.item.invoke(captured) || actionPanel.item.opened) {
                    fail("calculator Configure did not close Actions before navigation"); return
                }
                stage++
                break
            case 8:
                if (!window.settingsOpen) return
                if (window.settingsWindow.page !== "calculator") {
                    fail("calculator Configure returned the wrong destination"); return
                }
                window.settingsWindow.requestNavigation({action: "close"})
                window.searchContext.submitQuery("1+1")
                stage++
                break
            case 9:
                if (window.calculatorInfo.status !== "ready" || window.searchInfo.loading) return
                if (window.searchInfo.count !== 0 || window.calculatorInfo.answer !== "2") {
                    fail("calculator-only fixture did not settle"); return
                }
                const card = find("calculator-card", window.contentItem)
                const results = find("search-results", window.contentItem)
                retainedLayout = [card.y, card.height, results.y, results.height]
                window.afterAnimating.connect(checkRetainedPresentation)
                captured = window.contextActions[0]
                window.searchContext.submitQuery("1+11")
                if (!checkRetainedPresentation()) return
                if (window.dispatchContextAction(captured, captured.context)) {
                    fail("retained answer authorized a stale action"); return
                }
                stage++
                break
            case 10:
                if (!checkRetainedPresentation()) return
                if (window.calculatorInfo.status !== "ready" || window.searchInfo.loading) return
                if (window.calculatorInfo.answer !== "12") { fail("replacement answer missing"); return }
                window.afterAnimating.disconnect(checkRetainedPresentation)
                retainedLayout = null
                running = false
                const query = window.searchContext.queryControl
                query.forceActiveFocus()
                const input = Qt.createQmlObject('import QtTest; TestEvent {}', query)
                const probe = Qt.createQmlObject('import QtQuick; TextInput {}', window.contentItem)
                query.select(0, 1)
                input.keyClick(Qt.Key_C, Qt.ControlModifier, 0)
                probe.paste()
                if (probe.text !== "1") { fail("selection lost native Copy"); return }
                query.deselect()
                input.keyClick(Qt.Key_C, Qt.ControlModifier, 0)
                probe.clear(); probe.paste()
                if (probe.text !== "12") { fail("context Copy did not copy answer"); return }
                input.keyClick(Qt.Key_C, Qt.ControlModifier | Qt.ShiftModifier, 0)
                probe.clear(); probe.paste()
                if (probe.text !== "1+11 = 12") { fail("extended Copy did not copy expression"); return }
                input.keyClick(Qt.Key_Return, Qt.ControlModifier, 0)
                input.destroy(); probe.destroy()
                running = true
                stage = 12
                break
            case 12:
                if (window.searchInfo.query !== "12") return
                window.searchContext.submitQuery("zzzzzzzzzz")
                stage = 11
                break
            case 11:
                if (window.calculatorInfo.status === "loading" || window.searchInfo.loading) return
                const empty = find("search-results", window.contentItem).item.inspect().empty_state
                if (!empty || empty.kind !== "no-results") {
                    fail("non-calculator empty query did not restore no-results"); return
                }
                if (find("calculator-card", window.contentItem).visible) {
                    fail("completed ordinary query retained the calculator card"); return
                }
                Qt.quit()
            }
        }
    }
}
`
