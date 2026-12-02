package product

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/suite"
)

type aliasActionsSuite struct{ suite.Suite }

func TestAliasActionsSuite(t *testing.T) { suite.Run(t, new(aliasActionsSuite)) }

func (s *aliasActionsSuite) TestActionsSaveCancelAndRestoreSearch() {
	if runQtTestSubprocess(s.T()) {
		return
	}
	root, err := os.MkdirTemp("", "runix-alias-actions-")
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
	entry := "[Desktop Entry]\nType=Application\nName=Alias Fixture\nExec=/bin/true\n"
	s.Require().NoError(os.WriteFile(filepath.Join(applications, "alias-fixture.desktop"), []byte(entry), 0o600))
	original := document
	defer func() { document = original }()
	body := bytes.TrimSpace(original)
	document = append(append([]byte(nil), body[:len(body)-1]...), []byte(aliasActionsDriver)...)
	s.Require().NoError(Run([]string{"alias-actions-test", "-platform", "offscreen"}, Options{
		ActivationSocket: filepath.Join(root, "activation.sock"), InitialOperation: "show",
	}))
}

const aliasActionsDriver = `
    Timer {
        interval: 20
        running: true
        repeat: true
        property int stage: 0
        property int ticks: 0
        property var events: null
        property string selectedID: ""
        property string query: "Alias Fixture"
        property string aliasText: "native alias"
        function fail(message) {
            running = false
            console.error("Alias Actions regression at stage " + stage + ": " + message)
            Qt.exit(80 + stage)
        }
        function field() { return aliasForm.item ? aliasForm.item.focusControl : null }
        function capture(id) {
            const descriptor = window.contextActions.find(value => value.id === id)
            if (!descriptor) { fail("missing " + id + " action"); return false }
            actionPanel.item.open()
            if (!actionPanel.item.invoke(descriptor)) { fail("could not invoke " + id); return false }
            return true
        }
        function ownerAlias() { return (window.aliasInfo.aliases || {})[selectedID] || "" }
        onTriggered: {
            if (++ticks > 300) { fail("timed out"); return }
            switch (stage) {
            case 0:
                if (!window.shortcutStartupResolved || !window.searchContext || window.searchInfo.loading) return
                events = Qt.createQmlObject('import QtTest; TestEvent {}', window.searchContext.queryControl)
                window.searchContext.submitQuery(query)
                stage++
                break
            case 1:
                if (window.searchInfo.loading || !window.searchInfo.selected_id || !window.aliasInfo.known
                        || !window.searchInfo.activation_enabled) return
                if (window.searchInfo.selected_provider !== "desktop") { fail("fixture was not selected"); return }
                selectedID = window.searchInfo.selected_id
                const assign = window.contextActions.find(value => value.id === "assign-alias")
                if (!assign || !assign.enabled) { fail("Assign Alias was not offered"); return }
                if (!capture("assign-alias")) return
                stage++
                break
            case 2:
                if (!window.aliasFormOpen || !field() || !field().activeFocus) return
                if (window.aliasFormLabel !== "Assign Alias") { fail("wrong assignment heading"); return }
                if (!window.baseContextActions.some(value => value.id === "submit-alias")
                        || !window.baseContextActions.some(value => value.id === "cancel-alias")) {
                    fail("Save/Cancel were not offered"); return
                }
                const stale = {action: "submit", instance: window.aliasFormInfo.instance,
                    revision: window.aliasFormInfo.revision, text: "stale draft"}
                field().text = aliasText
                aliasBridge.itemAt(0).send(stale)
                if (!window.aliasFormOpen || window.aliasFormInfo.text !== aliasText
                        || window.aliasFormInfo.submit_sequence !== 0 || window.aliasFormInfo.busy) {
                    fail("stale submit changed or saved the current draft"); return
                }
                events.keyClick(Qt.Key_Return, Qt.NoModifier, 0)
                events.keyClick(Qt.Key_Enter, Qt.ShiftModifier, 0)
                if (!window.aliasFormOpen || window.aliasFormInfo.submit_sequence !== 0 || window.aliasFormInfo.busy) {
                    fail("ordinary Enter or Shift+Enter submitted the alias form"); return
                }
                events.keyClick(Qt.Key_Return, Qt.ControlModifier, 0)
                stage++
                break
            case 3:
                if (window.aliasFormOpen || ownerAlias() !== aliasText || window.searchInfo.loading) return
                if (window.searchInfo.query !== query || window.searchInfo.selected_id !== selectedID) {
                    fail("save did not restore same-query selection"); return
                }
                if (!window.contextActions.some(value => value.id === "edit-alias")
                        || !window.contextActions.some(value => value.id === "remove-alias")) {
                    fail("Edit/Remove Alias actions were not offered"); return
                }
                if (!capture("edit-alias")) return
                stage++
                break
            case 4:
                if (!window.aliasFormOpen || !field() || !field().activeFocus) return
                if (window.aliasFormLabel !== "Edit Alias" || field().text !== aliasText
                        || field().selectedText !== aliasText) {
                    fail("edit did not prefill and select the saved alias"); return
                }
                field().text = "discarded alias"
                events.keyClick(Qt.Key_Escape, Qt.NoModifier, 0)
                stage++
                break
            case 5:
                if (!window.confirmationActive || !confirmationDialog.item.cancelControl.activeFocus) return
                if (!window.aliasFormInfo.dirty || field().text !== "discarded alias") {
                    fail("dirty exit lost its draft or safe decision"); return
                }
                events.keyClick(Qt.Key_Escape, Qt.NoModifier, 0)
                stage = 40
                break
            case 40:
                if (window.confirmationActive) return
                if (!window.aliasFormOpen || field().text !== "discarded alias" || !field().activeFocus) {
                    fail("decision Escape did not keep editing"); return
                }
                window.requestScreenExit(window.currentScreen.id)
                stage = 41
                break
            case 41:
                if (!window.confirmationActive) return
                field().text = "newer draft"
                stage = 42
                break
            case 42:
                if (window.confirmationActive) return
                if (!window.aliasFormOpen || field().text !== "newer draft") {
                    fail("stale decision discarded newer input"); return
                }
                window.close()
                stage = 43
                break
            case 43:
                if (!window.confirmationActive || !confirmationDialog.item.cancelControl.activeFocus) return
                confirmationDialog.item.confirmControl.clicked()
                stage = 44
                break
            case 44:
                if (window.confirmationActive || window.aliasFormOpen) return
                if (ownerAlias() !== aliasText || window.searchInfo.query !== query
                        || window.searchInfo.selected_id !== selectedID) {
                    fail("Escape wrote the draft or lost search context"); return
                }
                if (!capture("edit-alias")) return
                stage = 6
                break
            case 6:
                if (!window.aliasFormOpen || !field() || !field().activeFocus) return
                events.keyClick(Qt.Key_Enter, Qt.ControlModifier, 0)
                stage = 11
                break
            case 11:
                if (window.aliasFormOpen) return
                if (ownerAlias() !== aliasText || window.searchInfo.query !== query) {
                    fail("unchanged Save changed alias or query"); return
                }
                if (!capture("edit-alias")) return
                stage = 12
                break
            case 12:
                if (!window.aliasFormOpen || !field() || !field().activeFocus) return
                field().text = "renamed alias"
                events.keyClick(Qt.Key_Return, Qt.ControlModifier, 0)
                stage = 7
                break
            case 7:
                if (window.aliasFormOpen || ownerAlias() !== "renamed alias" || window.searchInfo.loading) return
                if (window.searchInfo.query !== query || window.searchInfo.selected_id !== selectedID) {
                    fail("edit save lost search context"); return
                }
                if (!capture("remove-alias")) return
                stage++
                break
            case 8:
                if (window.aliasInfo.pending || ownerAlias() !== "" || window.searchInfo.loading) return
                if (window.searchInfo.query !== query || window.searchInfo.selected_id !== selectedID) {
                    fail("remove did not preserve query/selection"); return
                }
                if (!window.contextActions.some(value => value.id === "assign-alias")) {
                    fail("Remove did not restore Assign Alias"); return
                }
                if (!capture("assign-alias")) return
                stage++
                break
            case 9:
                if (!window.aliasFormOpen || !field() || !field().activeFocus) return
                field().text = "cancel me"
                field().text = ""
                if (window.aliasFormInfo.dirty) { fail("reverted assignment remained dirty"); return }
                events.keyClick(Qt.Key_Escape, Qt.NoModifier, 0)
                stage++
                break
            case 10:
                if (window.aliasFormOpen) return
                if (ownerAlias() || window.searchInfo.query !== query || window.searchInfo.selected_id !== selectedID) {
                    fail("assignment Escape did not discard and restore search"); return
                }
                running = false
                events.destroy()
                Qt.quit()
                break
            }
        }
    }
}
`
