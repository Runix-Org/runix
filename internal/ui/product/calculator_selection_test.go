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
	config := filepath.Join(root, "CONFIG", "runix")
	s.Require().NoError(os.MkdirAll(config, 0o700))
	s.Require().NoError(os.WriteFile(filepath.Join(config, "config.json"),
		[]byte(`{"shortcut_onboarding_dismissed":true}`), 0o600))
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
        function fail(message) {
            console.error("Calculator selection regression at stage " + stage + ": " + message)
            Qt.exit(30 + stage)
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
                Qt.quit()
            }
        }
    }
}
`
