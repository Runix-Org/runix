package product

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/suite"
	"runix/internal/shortcuts"
)

type rootNavigationSuite struct{ suite.Suite }

func TestRootNavigationSuite(t *testing.T) { suite.Run(t, new(rootNavigationSuite)) }
func (s *rootNavigationSuite) TestScopedCollectionRoutes() {
	applicationsType, applicationsDomain := navigationScreen("applications-search", "")
	s.Require().Equal("applications-search", applicationsType)
	s.Require().Empty(applicationsDomain)
	commandsType, commandsDomain := navigationScreen("commands-search", "")
	s.Require().Equal("commands-search", commandsType)
	s.Require().Empty(commandsDomain)
	shortcutsType, shortcutsDomain := navigationScreen("shortcuts-search", "")
	s.Require().Equal("shortcuts-search", shortcutsType)
	s.Require().Empty(shortcutsDomain)
	groupType, groupDomain := navigationScreen(shortcuts.GroupCommandID(shortcuts.GeneralGroupID), "")
	s.Equal("shortcuts-search", groupType)
	s.Equal(shortcuts.GeneralGroupID, groupDomain)
}

func (s *rootNavigationSuite) TestDirectHistoryChildShortcutAndRootCompletion() {
	if runQtTestSubprocess(s.T()) {
		return
	}
	root, err := os.MkdirTemp("", "runix-root-nav-")
	s.Require().NoError(err)
	s.T().Cleanup(func() { s.NoError(os.RemoveAll(root)) })
	for _, name := range []string{"CONFIG", "DATA", "STATE", "CACHE"} {
		s.T().Setenv("XDG_"+name+"_HOME", filepath.Join(root, name))
	}
	s.T().Setenv("XDG_DATA_DIRS", root)
	s.T().Setenv("XDG_CONFIG_DIRS", root)
	s.T().Setenv("QT_FORCE_STDERR_LOGGING", "1")
	s.T().Setenv("QT_QUICK_BACKEND", "software")
	s.T().Setenv("QT_QUICK_CONTROLS_STYLE", "Basic")
	seedShortcutOnboardingDismissed(s.T(), filepath.Join(root, "DATA"))
	original := document
	defer func() { document = original }()
	body := bytes.TrimSpace(original)
	document = append(append([]byte(nil), body[:len(body)-1]...), []byte(rootNavigationDriver)...)
	s.Require().NoError(Run([]string{"root-navigation-test", "-platform", "offscreen"}, Options{
		ActivationSocket: filepath.Join(root, "activation.sock"), InitialOperation: "show",
	}))
}

const rootNavigationDriver = `
    Timer {
        interval: 20; running: true; repeat: true
        property int stage: 0
        property int ticks: 0
        property var screenEvents: []
        function fail(message) {
            running = false; console.error("Root navigation stage " + stage + ": " + message); Qt.exit(80 + stage)
        }
        Component.onCompleted: window.currentScreenChanged.connect(function() {
            if (window.visible) screenEvents.push(window.currentScreen.type)
        })
        onTriggered: {
            if (++ticks > 350) {
                fail("timeout: screen=" + currentScreen.type + " visible=" + window.visible
                     + " stack=" + screenStack.length + " history=" + !!historyPanel.item
                     + " shortcut=" + shortcutFormInfo.active + " notes=" + notesInfo.id
                     + " translate=" + !!translatePanel.item); return
            }
            switch (stage) {
            case 0:
                if (!window.visible || !shortcutStartupResolved || searchInfo.loading || !historyPanel.item
                        || !shortcutForm.item || !translatePanel.item || !notesPanel.item) return
                screenEvents = []
                beginRootReplacement()
                if (!installNavigationRoot("history", "notifications-history", "")) {
                    fail("History root setup rejected"); return
                }
                stage++; break
            case 1:
                if (currentScreen.type !== "notifications-history") return
                if (screenStack.length !== 1 || contextFooter.item.backAvailable) {
                    fail("direct History root has a parent or shows Back"); return
                }
                openShortcutFormFromCommand()
                stage++; break
            case 2:
                if (currentScreen.type !== "shortcut-form" || !shortcutFormInfo.active) return
                if (screenStack.length !== 2 || !contextFooter.item.backAvailable) {
                    fail("shortcut form did not open as a History child"); return
                }
                requestScreenExit(currentScreen.id)
                stage++; break
            case 3:
                if (currentScreen.type !== "notifications-history") return
                if (screenStack.length !== 1 || contextFooter.item.backAvailable) {
                    fail("child form did not return to same History root"); return
                }
                openShortcutFormFromCommand()
                stage++; break
            case 4:
                if (currentScreen.type !== "shortcut-form" || !shortcutFormInfo.active) return
                const shortcutInstance = Number(shortcutFormInfo.instance)
                beginRootReplacement()
                if (!installNavigationRoot("shortcut-create", "shortcut-form", shortcutInstance)) {
                    fail("shortcut form root setup rejected"); return
                }
                stage++; break
            case 5:
                if (currentScreen.type !== "shortcut-form" || !shortcutFormInfo.active) return
                if (screenStack.length !== 1 || contextFooter.item.backAvailable) {
                    fail("direct shortcut form root shows Back"); return
                }
                shortcutForm.item.request("edit", {
                    name: "Private root test", url: "https://example.invalid/root-test", group_id: "general"
                })
                stage = 50; break
            case 50:
                if (shortcutFormInfo.name !== "Private root test"
                        || shortcutFormInfo.url !== "https://example.invalid/root-test") return
                shortcutForm.item.request("submit")
                stage = 6; break
            case 6:
                if (window.visible || currentScreen.type === "shortcut-form") return
                if (screenEvents.indexOf("search") >= 0) {
                    fail("root form completion visibly switched to Search"); return
                }
                beginRootReplacement()
                if (!installNavigationRoot("translate", "translate", "")) {
                    fail("Translate root setup rejected"); return
                }
                requestVisibility("show")
                stage++; break
            case 7:
                if (currentScreen.type !== "translate" || !window.visible) return
                requestVisibility("hide")
                stage++; break
            case 8:
                if (window.visible || currentScreen.type !== "search" || screenStack.length !== 1) return
                requestVisibility("show")
                stage = 80; break
            case 80:
                if (!window.visible || currentScreen.type !== "search") return
                beginRootReplacement()
                if (!installNavigationRoot("history", "notifications-history", "")) {
                    fail("replacement History root setup rejected"); return
                }
                stage = 9; break
            case 9:
                if (currentScreen.type !== "notifications-history") return
                requestNotesCommand("notes-create")
                stage++; break
            case 10:
                if (currentScreen.type !== "notes-editor" || !notesInfo.id || notesInfo.busy) return
                beginRootReplacement()
                if (!installNavigationRoot("notes-create", "notes-editor", notesInfo.id)) {
                    fail("Notes root setup rejected"); return
                }
                if (!notesPanel.item.leave()) { fail("Notes root leave rejected"); return }
                stage++; break
            case 11:
                if (window.visible || currentScreen.type === "notes-editor") return
                if (screenEvents.indexOf("search") >= 0) {
                    fail("Notes root leave visibly switched to Search"); return
                }
                beginRootReplacement()
                if (!installNavigationRoot("history", "notifications-history", "")) {
                    fail("replacement History root setup rejected"); return
                }
                stage++; break
            case 12:
                if (currentScreen.type !== "notifications-history") return
                const stale = shortcutFormInfo.instance
                const oldRoot = currentScreen.id
                beginRootReplacement()
                if (!installNavigationRoot("applications-search", "applications-search", "")) {
                    fail("replacement applications root setup rejected"); return
                }
                syncFormScreen("shortcut-form", {active: false, instance: stale})
                if (currentScreen.id === oldRoot || currentScreen.type !== "applications-search"
                        || screenStack.length !== 1) {
                    fail("stale completed form popped replacement root"); return
                }
                requestVisibility("show")
                stage++; break
            case 13:
                if (!window.visible || currentScreen.type !== "applications-search"
                        || searchInfo.scope !== "applications") return
                if (screenStack.length !== 1 || contextFooter.item.backAvailable
                        || searchContext.calculatorActive) {
                    fail("direct Applications root has Back or calculator content"); return
                }
                searchContext.submitQuery("needle")
                stage++; break
            case 14:
                if (searchInfo.query !== "needle" || searchInfo.loading) return
                if (!openCommandsSearchFromCommand() || currentScreen.type !== "commands-search") {
                    fail("Commands child entry rejected"); return
                }
                if (openCommandsSearchFromCommand()) {
                    fail("repeated Commands destination was admitted"); return
                }
                stage++; break
            case 15:
                if (currentScreen.type !== "commands-search" || searchInfo.scope !== "commands"
                        || !contextFooter.item.backAvailable) return
                if (openApplicationsSearchFromCommand()) {
                    fail("repeated Applications destination was admitted"); return
                }
                if (!popScreen(currentScreen.id)) { fail("Commands return rejected"); return }
                stage = 18; break
            case 18:
                if (currentScreen.type !== "applications-search" || searchInfo.scope !== "applications"
                        || searchInfo.query !== "needle") return
                if (!openShortcutsSearchFromCommand()) { fail("Shortcuts child entry rejected"); return }
                stage = 19; break
            case 19:
                if (searchInfo.scope !== "shortcuts" || searchInfo.loading) return
                if (searchInfo.query !== "" || searchInfo.count !== 1 || !contextFooter.item.backAvailable
                        || searchInfo.selected_provider !== "shortcut" || searchContext.calculatorActive) {
                    fail("Shortcuts inherited input, lost its full collection or exposed another provider"); return
                }
                searchContext.submitQuery("unmatched")
                stage = 20; break
            case 20:
                if (searchInfo.loading || searchInfo.query !== "unmatched") return
                const create = contextActions.find(value => value.id === "create-shortcut")
                if (searchInfo.count !== 0 || !create || !create.enabled
                        || contextActions.some(value =>
                            ["primary", "edit-shortcut", "delete-shortcut"].includes(value.id))) {
                    fail("empty collection lost Create or retained entity Actions"); return
                }
                if (!dispatchContextAction(create, create.context)) { fail("Create action rejected"); return }
                stage = 21; break
            case 21:
                if (!shortcutFormOpen || !shortcutFormInfo.active) return
                shortcutForm.item.request("edit", {
                    name: "Unmatched saved", url: "https://example.invalid/new", group_id: "general"
                })
                stage = 22; break
            case 22:
                if (shortcutFormInfo.name !== "Unmatched saved") return
                shortcutForm.item.submit()
                stage = 23; break
            case 23:
                if (!shortcutCollection || searchInfo.loading
                        || searchInfo.query !== "unmatched" || searchInfo.count !== 1) return
                if (searchInfo.selected_provider !== "shortcut" || !searchContext.queryControl.focus) {
                    fail("committed creation did not restore its actual collection focus"); return
                }
                beginRootReplacement()
                installNavigationRoot("shortcuts-search", "shortcuts-search", "")
                stage = 24; break
            case 24:
                if (searchInfo.loading || searchInfo.scope !== "shortcuts") return
                if (screenStack.length !== 1 || contextFooter.item.backAvailable || searchInfo.query !== ""
                        || searchInfo.count !== 2) {
                    fail("direct Shortcuts root is not a fresh full collection"); return
                }
                if (!openShortcutFormFromCommand()) { fail("direct-root child form rejected"); return }
                stage = 25; break
            case 25:
                if (!shortcutFormOpen) return
                requestScreenExit(currentScreen.id)
                stage = 26; break
            case 26:
                if (!shortcutCollection || searchInfo.loading) return
                if (screenStack.length !== 1 || contextFooter.item.backAvailable) {
                    fail("nested form did not return to direct Shortcuts root"); return
                }
                if (!openShortcutsSearchFromCommand("general")) { fail("group child entry rejected"); return }
                stage = 27; break
            case 27:
                if (searchInfo.loading || searchInfo.scope !== "shortcuts-group:general") return
                if (screenTitle !== "General Shortcuts" || searchInfo.count !== 2
                        || screenStack.length !== 2 || !contextFooter.item.backAvailable
                        || openShortcutsSearchFromCommand("general")) {
                    fail("group identity, membership or duplicate guard failed"); return
                }
                if (!openShortcutFormFromCommand()) { fail("group child form rejected"); return }
                stage = 28; break
            case 28:
                if (!shortcutFormOpen) return
                requestScreenExit(currentScreen.id)
                stage = 29; break
            case 29:
                if (searchInfo.loading || searchInfo.scope !== "shortcuts-group:general") return
                if (screenTitle !== "General Shortcuts" || screenStack.length !== 2) {
                    fail("group child return lost identity"); return
                }
                if (!popScreen(currentScreen.id)) { fail("group Back rejected"); return }
                stage = 30; break
            case 30:
                if (searchInfo.loading || searchInfo.scope !== "shortcuts") return
                if (screenStack.length !== 1 || contextFooter.item.backAvailable) {
                    fail("aggregate return lost direct root"); return
                }
                running = false
                Qt.quit()
            }
        }
    }
}
`
