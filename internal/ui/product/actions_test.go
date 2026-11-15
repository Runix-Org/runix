package product

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/suite"
)

type actionsSuite struct{ suite.Suite }

func TestActionsSuite(t *testing.T) { suite.Run(t, new(actionsSuite)) }

func (s *actionsSuite) TestRootDispatchPreservesInputPriority() {
	root, err := os.MkdirTemp("", "runix-actions-")
	s.Require().NoError(err)
	s.T().Cleanup(func() { _ = os.RemoveAll(root) })
	for _, name := range []string{"CONFIG", "DATA", "STATE", "CACHE"} {
		s.T().Setenv("XDG_"+name+"_HOME", filepath.Join(root, name))
	}
	s.T().Setenv("XDG_DATA_DIRS", root)
	s.T().Setenv("XDG_CONFIG_DIRS", root)
	s.T().Setenv("QT_QUICK_BACKEND", "software")
	s.T().Setenv("QT_QUICK_CONTROLS_STYLE", "Basic")
	// Run the real product composition. This in-window driver has no production hook,
	// fake provider or duplicate implementation of the dispatch/guard policy.
	original := document
	defer func() { document = original }()
	body := bytes.TrimSpace(original)
	document = append(append([]byte(nil), body[:len(body)-1]...), []byte(actionsDriver)...)
	err = Run([]string{"actions-test", "-platform", "offscreen"}, Options{
		ActivationSocket: filepath.Join(root, "activation.sock"),
		Scale:            ScaleOptions{Percent: 100},
	})
	s.Require().NoError(err, "the QML driver asserts rejected dispatch and unchanged context before quitting")
}

const actionsDriver = `
    Timer {
        id: driver
        interval: 30
        running: true
        repeat: true
        property int stage: 0
        property int ticks: 0
        property var captured: null
        property var dialog: null
        property var previousInfo: null
        function fail(message) { console.error("Actions guard regression: " + message); Qt.exit(7) }
        function importEditor(item) {
            if (item.objectName === "appearance-import-json") return item.item
            for (const child of item.children || []) {
                const found = importEditor(child)
                if (found) return found
            }
            return null
        }
        onTriggered: {
            if (++ticks > 200) { fail("timed out at stage " + stage); return }
            switch (stage) {
            case 0:
                if (!window.integrationStartupResolved || !window.shortcutStartupResolved) return
                if (window.onboarding) {
                    window.toggleActions()
                    if (actionPanel.item.opened) { fail("onboarding opened background Actions"); return }
                    window.shortcutRequest("skip")
                    return
                }
                if (window.searchInfo.loading || !window.contextActions.length) return
                captured = window.contextActions[0]
                window.searchContext.resetSearch()
                if (window.dispatchContextAction(captured, captured.context)) {
                    fail("a stale query action executed"); return
                }
                if (window.settingsOpen) { fail("stale Settings action navigated"); return }
                if (!window.openSettingsFromCommand()) { fail("could not open Settings"); return }
                stage++
                break
            case 1:
                if (!appearanceSettings.item) return
                captured = window.contextActions[0]
                if (captured.enabled || window.dispatchContextAction(captured, captured.context)) {
                    fail("disabled scale action executed"); return
                }
                importEditor(appearanceSettings.item).text = "{}"
                captured = window.contextActions.find(function(value) { return value.id === "appearance-import-json" })
                if (!captured.enabled) { fail("import action is not available for guard checks"); return }
                actionPanel.item.open()
                dialog = runixPopupComponent.createObject(window.contentItem,
                    {parent: window.Overlay.overlay, modalScrim: true, width: 200, height: 100})
                if (!dialog) { fail("could not create the real modal popup"); return }
                dialog.open()
                stage++
                break
            case 2:
                if (!dialog.opened) return
                if (!window.modalActive || window.actionInputAllowed || actionPanel.item.opened) {
                    fail("modal did not invalidate background Actions"); return
                }
                if (window.dispatchContextAction(captured, captured.context)) {
                    fail("background action passed through modal"); return
                }
                dialog.close()
                stage++
                break
            case 3:
                if (window.nativePopupActive) return
                dialog.destroy()
                dialog = runixComboBoxComponent.createObject(window.contentItem, {width: 200})
                dialog.model = ["First", "Second"]
                dialog.popup.open()
                stage++
                break
            case 4:
                if (!dialog.popup.opened) return
                window.toggleActions()
                if (!window.nativePopupActive || window.modalActive || window.actionInputAllowed
                        || actionPanel.item.opened || window.dispatchContextAction(captured, captured.context)) {
                    fail("native nonmodal dropdown allowed background Actions"); return
                }
                dialog.popup.close()
                stage++
                break
            case 5:
                if (window.nativePopupActive) return
                previousInfo = window.shortcutInfo
                window.shortcutInfo = Object.assign({}, previousInfo, {recording: true})
                actionPanel.item.open()
                if (window.actionInputAllowed || actionPanel.item.opened
                        || window.dispatchContextAction(captured, captured.context)) {
                    fail("recording state allowed background Actions"); return
                }
                window.shortcutInfo = previousInfo
                if (!window.settingsOpen) { fail("dismissal navigated away from Settings"); return }
                dialog.destroy()
                Qt.quit()
            }
        }
    }
}
`
