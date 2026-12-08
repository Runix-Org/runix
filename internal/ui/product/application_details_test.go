package product

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/suite"
	"runix/internal/appsettings"
)

type applicationDetailsSuite struct{ suite.Suite }

func TestApplicationDetailsSuite(t *testing.T) { suite.Run(t, new(applicationDetailsSuite)) }

func (s *applicationDetailsSuite) TestSnapshotCopiesPreserveReadingAndCaller() {
	if runQtTestSubprocess(s.T()) {
		return
	}
	root, err := os.MkdirTemp("", "runix-details-")
	s.Require().NoError(err)
	s.T().Cleanup(func() { s.NoError(os.RemoveAll(root)) })
	for _, name := range []string{"CONFIG", "DATA", "STATE", "CACHE"} {
		s.T().Setenv("XDG_"+name+"_HOME", filepath.Join(root, name))
	}
	s.T().Setenv("XDG_DATA_DIRS", root)
	s.T().Setenv("XDG_CONFIG_DIRS", root)
	s.T().Setenv("QT_QUICK_BACKEND", "software")
	s.T().Setenv("QT_QUICK_CONTROLS_STYLE", "Basic")
	s.T().Setenv("QT_FORCE_STDERR_LOGGING", "1")
	directory := filepath.Join(root, "DATA", "applications")
	s.Require().NoError(os.MkdirAll(directory, 0o700))
	entry := "[Desktop Entry]\nType=Application\nName=Detailsfixture\nGenericName=Detailsfixture\n" +
		"Comment=Detailsfixture\nExec=/bin/true " + strings.Repeat("unbroken", 100) + " %U\n" +
		"Keywords=one;two;three;\nActions=Read;\n[Desktop Action Read]\nName=Read only\nExec=/bin/true %f\n"
	s.Require().NoError(os.WriteFile(filepath.Join(directory, "detailsfixture.desktop"), []byte(entry), 0o600))
	storage, err := appsettings.Open(context.Background(), appsettings.Environment{
		DataHome: filepath.Join(root, "DATA"), StateHome: filepath.Join(root, "STATE"), Home: root,
	})
	s.Require().NoError(err)
	defer func() { s.NoError(storage.Close(context.Background())) }()
	original := document
	defer func() { document = original }()
	body := bytes.TrimSpace(original)
	document = append(append([]byte(nil), body[:len(body)-1]...), []byte(applicationDetailsDriver)...)
	s.Require().NoError(Run([]string{"details-test", "-platform", "offscreen"}, Options{
		Storage: storage, ActivationSocket: filepath.Join(root, "activation.sock"),
	}))
}

const applicationDetailsDriver = `
    Timer {
        interval: 35
        running: true
        repeat: true
        property int stage: 0
        property int ticks: 0
        property var saved: null
        property var editor: null
        property var captured: null
        property double oldSequence: 0
        property double scroll: 0
        function fail(message) {
            console.error("Application Details: " + message)
            Qt.exit(41)
        }
        onTriggered: {
            if (++ticks > 200) { fail("timeout at " + stage); return }
            if (!window.shortcutStartupResolved) return
            if (window.onboarding) { window.shortcutRequest("skip"); return }
            if (stage === 0) {
                if (window.searchInfo.loading) return
                window.searchContext.submitQuery("detailsfixture")
                stage++
                return
            }
            if (stage === 1) {
                if (window.searchInfo.loading || window.searchInfo.query !== "detailsfixture"
                        || window.searchInfo.selected_provider !== "desktop") return
                saved = window.captureScreenState()
                if (!window.openApplicationPreview()) { fail("valid capture rejected"); return }
                stage++
                return
            }
            const panel = applicationPreviewPanel.item
            if (stage === 2) {
                if (!panel || !panel.focusControl || panel.inspect().content_height <= 0) return
                if (window.screenTitle !== "Application Details" || contextFooter.item.primaryAction
                        || window.contextActions.some(action => !!action.role)) {
                    fail("information page gained a role or wrong footer identity"); return
                }
                const controls = panel.valueControls
                editor = controls.name
                if (!editor || editor.text !== "Detailsfixture" || !controls.exec
                        || controls.exec.text.indexOf("unbroken") < 0 || !controls["action:Read:exec"]) {
                    fail("captured metadata missing from composition"); return
                }
                if (controls["generic-name"].visible || controls.comment.visible) {
                    fail("exact duplicates stayed visible"); return
                }
                editor.forceActiveFocus()
                editor.select(2, 8)
                scroll = panel.focusControl.contentY
                captured = window.contextActions.find(action => action.id === "copy:exec")
                if (!window.dispatchContextAction(captured, window.actionContextKey)) {
                    fail("offscreen original-value copy rejected"); return
                }
                oldSequence = panel.sequence
                stage++
                return
            }
            if (stage === 3) {
                if (editor.selectionStart !== 2 || editor.selectionEnd !== 8
                        || panel.focusControl.contentY !== scroll || !editor.activeFocus) {
                    fail("full copy mutated native selection/focus/viewport"); return
                }
                if (!window.contextActions.some(action => action.id === "copy:generic-name")
                        || !window.contextActions.some(action => action.id === "copy:comment")) {
                    fail("presentation suppression removed source copy actions"); return
                }
                if (!panel.requestCopy("all")) { fail("Copy All rejected"); return }
                window.requestScreenExit(window.currentScreen.id)
                stage++
                return
            }
            if (stage === 4) {
                if (window.currentScreen.type !== "search" || window.searchInfo.query !== saved.search.query
                        || window.searchInfo.selected_id !== saved.search.selected) {
                    fail("Back lost invoking query or stable selection"); return
                }
                if (window.dispatchContextAction(captured, captured.context)
                        || window.copyApplicationPreview("name", oldSequence)) {
                    fail("removed page accepted stale copy"); return
                }
                if (!window.openApplicationPreview()) { fail("reopening failed"); return }
                stage++
                return
            }
            if (stage === 5) {
                if (!panel || !panel.focusControl) return
                if (panel.sequence === oldSequence || window.copyApplicationPreview("name", oldSequence)) {
                    fail("old snapshot copied replacement page"); return
                }
                Qt.quit()
            }
        }
    }
}
`
