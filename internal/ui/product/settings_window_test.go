package product

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/suite"
)

type settingsWindowSuite struct{ suite.Suite }

func TestSettingsWindowSuite(t *testing.T) { suite.Run(t, new(settingsWindowSuite)) }

func (s *settingsWindowSuite) TestIndependentWindowNavigationAndDirtyDraftGuards() {
	s.runSettingsWindow(settingsWindowDriver)
}

func (s *settingsWindowSuite) TestGlobalSearchPreservesDraftsAndNavigatesWithoutWrites() {
	s.runSettingsWindow(settingsSearchDriver)
}

func (s *settingsWindowSuite) TestInvalidOrdinaryEditKeepsDraftAcrossFocusOutAndExit() {
	s.runSettingsWindow(settingsOrdinaryEditDriver)
}

func (s *settingsWindowSuite) TestConstrainedRankingResetRouteRevealsItsDescription() {
	s.runSettingsWindow(rankingResetRevealDriver)
}

func (s *settingsWindowSuite) TestHotkeyRoutesPreserveAssignmentsAndRejectStaleActions() {
	s.runSettingsWindow(hotkeyRoutesDriver)
}

func (s *settingsWindowSuite) TestThirdPartyLicenseListDetailAndStackReturn() {
	s.runSettingsWindow(thirdPartyLicenseDriver)
}

func (s *settingsWindowSuite) runSettingsWindow(driver string) {
	if runQtTestSubprocess(s.T()) {
		return
	}
	root, err := os.MkdirTemp("", "runix-settings-window-")
	s.Require().NoError(err)
	s.T().Cleanup(func() { s.NoError(os.RemoveAll(root)) })
	for _, name := range []string{"CONFIG", "DATA", "STATE", "CACHE"} {
		s.T().Setenv("XDG_"+name+"_HOME", filepath.Join(root, name))
	}
	s.T().Setenv("XDG_DATA_DIRS", root)
	s.T().Setenv("XDG_CONFIG_DIRS", root)
	applications := filepath.Join(root, "DATA", "applications")
	s.Require().NoError(os.MkdirAll(applications, 0o700))
	entry := "[Desktop Entry]\nType=Application\nName=Aaa Settings Window Fixture\nExec=/bin/true\n"
	s.Require().NoError(os.WriteFile(filepath.Join(applications, "settings-window-fixture.desktop"),
		[]byte(entry), 0o600))
	s.T().Setenv("QT_FORCE_STDERR_LOGGING", "1")
	s.T().Setenv("QT_QUICK_CONTROLS_STYLE", "Basic")
	config := filepath.Join(root, "CONFIG", "runix")
	s.Require().NoError(os.MkdirAll(config, 0o700))
	s.Require().NoError(os.WriteFile(filepath.Join(config, "config.json"),
		[]byte(`{"shortcut_onboarding_dismissed":true}`), 0o600))
	const assignments = `{"version":4,"assignments":[{"id":"runix:toggle","action":"toggle",` +
		`"preferred":{"kind":"keyboard","keyboard":{"keysym":106,"modifiers":14}},` +
		`"enabled":true,"activation":"press"},{"id":"runix:command:5:runix:9:translate",` +
		`"action":"command","provider_id":"runix","item_id":"translate",` +
		`"preferred":{"kind":"keyboard","keyboard":{"keysym":107,"modifiers":14}},` +
		`"enabled":true,"activation":"press"}]}`
	if driver == hotkeyRoutesDriver {
		s.Require().NoError(os.WriteFile(filepath.Join(config, "hotkeys.json"), []byte(assignments), 0o600))
	}
	original := document
	defer func() { document = original }()
	body := bytes.TrimSpace(original)
	document = append(append([]byte(nil), body[:len(body)-1]...), []byte(driver)...)
	s.Require().NoError(Run([]string{"settings-window-test", "-platform", "offscreen"}, Options{
		ActivationSocket: filepath.Join(root, "activation.sock"), InitialOperation: "show",
	}))
	if driver == settingsSearchDriver {
		committed, readErr := os.ReadFile(filepath.Join(config, "config.json"))
		s.Require().NoError(readErr)
		s.Equal(`{"shortcut_onboarding_dismissed":true}`, string(committed))
	}
	if driver == hotkeyRoutesDriver {
		committed, readErr := os.ReadFile(filepath.Join(config, "hotkeys.json"))
		s.Require().NoError(readErr)
		s.Equal(assignments, string(committed), "route selection must preserve every saved assignment")
	}
	if driver == hotkeyActionsDriver {
		_, statErr := os.Stat(filepath.Join(config, "hotkeys.json"))
		s.ErrorIs(statErr, os.ErrNotExist, "Assign Hotkey navigation must not create assignment intent")
	}
}

const settingsWindowDriver = `
    Timer {
        interval: 20
        running: true
        repeat: true
        property int stage: 0
        property int ticks: 0
        property var settings: null
        property var scaleControl: null
        property string retainedQuery: ""
        property string retainedSelection: ""
        property real savedScale: 0
        property bool appearanceCallerRestored: false
        property string activeTheme: ""
        property int themeCount: 0
        readonly property string importJSON: JSON.stringify({version: 1, name: "Settings Import Fixture",
            appearance: "dark", colors: {background: "#111111", backgroundSecondary: "#222222", text: "#eeeeee",
                selection: "#8888ff", loader: "#8888ff", red: "#ff5555", orange: "#ff8855", yellow: "#ffff55",
                green: "#55ff55", blue: "#5555ff", purple: "#8855ff", magenta: "#ff55ff"}})
        function fail(message) {
            console.error("Settings window regression at stage " + stage + ": " + message)
            Qt.exit(50 + stage)
        }
        function find(name, root) { return window.settingsWindow.find(name, root) }
        onTriggered: {
            if (++ticks > 500) { fail("timed out"); return }
            switch (stage) {
            case 0:
                if (!window.shortcutStartupResolved || window.searchInfo.loading || !window.visible) return
                window.searchContext.submitQuery("Aaa Settings Window Fixture")
                stage++
                break
            case 1:
                if (window.searchInfo.loading || !window.searchInfo.selected_id) return
                retainedQuery = window.searchInfo.query
                retainedSelection = window.searchInfo.selected_id
                if (!window.requestSettingsRoute("general")) { fail("General route was rejected"); return }
                settings = window.settingsWindow
                stage++
                break
            case 2:
                if (!settings.visible) return
                if (settings !== window.settingsWindow || settings.page !== "general") {
                    fail("Settings did not open one General window"); return
                }
                const language = find("settings-content-language", settings.contentItem)
                if (!language || !language.activeFocus || settings.currentPanel.contentItem.contentY !== 0) {
                    fail("General did not open at the top with Content language focused"); return
                }
                if (!window.requestSettingsRoute("appearance")) { fail("Appearance route was rejected"); return }
                stage++
                break
            case 3:
                if (settings.page !== "appearance" || settings.screenStack.length !== 1) return
                scaleControl = find("settings-interface-scale", settings.contentItem)
                if (!scaleControl || !settings.currentPanel) return
                savedScale = settings.currentPanel.scaleInfo.percent
                scaleControl.forceActiveFocus()
                settings.currentPanel.contentItem.contentY = Math.max(0,
                    settings.currentPanel.contentItem.contentHeight - settings.currentPanel.contentItem.height)
                stage++
                break
            case 4:
                if (!settings.requestNavigation({action: "route", route: {page: "browser"}})) {
                    fail("Browser route was rejected"); return
                }
                stage++
                break
            case 5:
                if (settings.page !== "browser" || settings.screenStack.length !== 1) return
                const initialScreens = settings.screenStack.length
                if (!settings.requestNavigation({action: "route", route: {page: "browser"}})
                        || settings.screenStack.length !== initialScreens) {
                    fail("category navigation created a screen"); return
                }
                if (!settings.requestNavigation({action: "route", route: {
                    page: "appearance", anchor: "interface-scale"}})) {
                    fail("anchor route was rejected"); return
                }
                stage++
                break
            case 6:
                if (settings.page !== "appearance" || settings.highlightedAnchor !== "interface-scale") return
                if (settings.currentPanel.scaleInfo.percent !== savedScale) {
                    fail("anchor navigation mutated the scale setting"); return
                }
                if (settings.requestScreenExit("stale-settings-instance")) {
                    fail("stale Settings screen exit was accepted"); return
                }
                if (!settings.requestScreenExit(settings.currentScreen.id)) {
                    fail("root Settings exit was rejected"); return
                }
                stage++
                break
            case 7:
                if (settings.visible) return
                if (window.searchInfo.query !== retainedQuery || window.searchInfo.selected_id !== retainedSelection
                        || !window.visible) {
                    fail("closing Settings changed launcher visibility, query or selection"); return
                }
                if (!window.requestSettingsRoute("general") || window.settingsWindow !== settings) {
                    fail("reopening created a second Settings window"); return
                }
                stage = 10
                break
            case 10:
                if (!settings.visible) return
                if (!window.requestSettingsRoute("network")) { fail("Network route was rejected"); return }
                stage++
                break
            case 11:
                if (settings.page !== "network" || !settings.currentPanel.info
                        || settings.currentPanel.info.busy) return
                settings.currentPanel.openEditor(false)
                if (settings.screenStack.length !== 2 || settings.currentScreen.type !== "network-profile") {
                    fail("Network editor did not push a profile screen"); return
                }
                const childID = settings.currentScreen.id
                if (!settings.requestScreenExit(childID) || settings.screenStack.length !== 1
                        || settings.page !== "network") {
                    fail("Back did not restore the Network caller"); return
                }
                settings.currentPanel.openEditor(false)
                find("network-proxy-host", settings.contentItem).text = "127.0.0.1"
                find("network-proxy-port", settings.contentItem).text = "1080"
                if (!settings.dirty) { fail("network editor did not become dirty"); return }
                if (window.requestSettingsRoute("not-a-settings-page") || !settings.dirty
                        || window.confirmationActive) {
                    fail("invalid route changed or blocked the network draft"); return
                }
                settings.requestNavigation({action: "route", route: {page: "browser"}})
                stage++
                break
            case 12:
                if (!window.confirmationActive) return
                if (settings.pendingNavigation.command.route.page !== "browser") {
                    fail("network route confirmation lost destination"); return
                }
                confirmationDialog.item.cancelControl.clicked()
                stage++
                break
            case 13:
                if (window.confirmationActive) return
                if (!settings.visible || settings.page !== "network" || !settings.dirty
                        || find("network-proxy-host", settings.contentItem).text !== "127.0.0.1") {
                    fail("Keep editing did not retain the network draft"); return
                }
                settings.requestNavigation({action: "route", route: {page: "browser"}})
                stage++
                break
            case 14:
                if (!window.confirmationActive) return
                confirmationDialog.item.confirmControl.clicked()
                stage++
                break
            case 15:
                if (window.confirmationActive || settings.page !== "browser") return
                if (settings.currentPanel.dirty) { fail("Discard did not reset the network draft"); return }
                if (!window.requestSettingsRoute("appearance")) return
                stage++
                break
            case 16:
                if (settings.page !== "appearance") return
                if (!settings.currentPanel.editorOpen) {
                    settings.requestNavigation({action: "route", route: {page: "appearance", object: "import"}})
                    return
                }
                if (!appearanceCallerRestored) {
                    if (settings.screenStack.length !== 2 || settings.currentScreen.type !== "appearance-import") {
                        fail("Appearance import did not push a child screen"); return
                    }
                    const importID = settings.currentScreen.id
                    if (!settings.requestScreenExit(importID) || settings.screenStack.length !== 1
                            || settings.page !== "appearance") {
                        fail("Back did not restore the Appearance caller"); return
                    }
                    appearanceCallerRestored = true
                    settings.requestNavigation({action: "route", route: {page: "appearance", object: "import"}})
                    return
                }
                const importField = find("appearance-import-json", settings.contentItem)
                if (!importField) return
                settings.currentPanel.importSource = "path"
                settings.currentPanel.importSource = "json"
                if (settings.currentPanel.jsonError || settings.currentPanel.pathError || settings.dirty) {
                    fail("untouched source choice revealed errors or changed data"); return
                }
                importField.text = "{}"
                importField.text = ""
                if (settings.dirty) { fail("reverted import input remained dirty"); return }
                importField.text = "{}"
                if (!settings.dirty) { fail("appearance import editor did not become dirty"); return }
                settings.requestNavigation({action: "close"})
                stage++
                break
            case 17:
                if (!window.confirmationActive) return
                find("appearance-import-json", settings.contentItem).text = "{ }"
                if (settings.pendingNavigation) {
                    fail("editing retained a stale import discard intent"); return
                }
                stage = 116
                break
            case 116:
                if (window.confirmationActive || settings.nativePopupActive || window.confirmationRestorePending) return
                find("appearance-import-json", settings.contentItem).text = "{}"
                settings.requestNavigation({action: "close"})
                stage = 117
                break
            case 117:
                if (!window.confirmationActive) return
                const retainedPending = settings.pendingNavigation
                activeAppearance.setScheme("light")
                if (!window.confirmationActive || settings.pendingNavigation !== retainedPending
                        || find("appearance-import-json", settings.contentItem).text !== "{}") {
                    fail("theme refresh invalidated the pending import discard decision"); return
                }
                confirmationDialog.item.confirmControl.clicked()
                stage = 18
                break
            case 18:
                if (window.confirmationActive || settings.visible) return
                if (settings.currentPanel && settings.currentPanel.dirty) {
                    fail("Discard close retained the appearance import draft"); return
                }
                if (window.searchInfo.query !== retainedQuery || window.searchInfo.selected_id !== retainedSelection) {
                    fail("dirty Settings close changed launcher selection"); return
                }
                window.requestSettingsRoute()
                stage++
                break
            case 19:
                if (!settings.visible || settings.page !== "appearance" || !settings.currentPanel) return
                settings.width = 740
                settings.height = 520
                settings.requestNavigation({action: "route", route: {page: "appearance", object: "import"}})
                stage++
                break
            case 20:
                if (!settings.currentPanel.editorOpen) return
                const field = find("appearance-import-json", settings.contentItem)
                field.text = importJSON
                settings.actionFooter.backControl.clicked()
                if (!window.confirmationActive) {
                    fail("Back did not request the dirty import decision"); return
                }
                confirmationDialog.item.cancelControl.clicked()
                stage = 120
                break
            case 120:
                if (window.confirmationActive) return
                const preservedField = find("appearance-import-json", settings.contentItem)
                if (preservedField.text !== importJSON || !settings.dirty) {
                    fail("Back lost the retained import draft"); return
                }
                preservedField.forceActiveFocus()
                const scroll = settings.currentPanel.contentItem.contentY
                activeAppearance.setScheme("light")
                if (preservedField.text !== importJSON || !preservedField.activeFocus
                        || settings.currentPanel.contentItem.contentY !== scroll) {
                    fail("theme refresh lost import draft, focus or scroll"); return
                }
                activeTheme = activeAppearance.activeID
                themeCount = activeAppearance.darkThemes.length
                settings.currentPanel.dispatchAction("appearance-import-submit")
                if (!settings.currentPanel.submitting || !settings.currentPanel.editorOpen) {
                    fail("accepted import closed before confirmed completion"); return
                }
                if (settings.requestScreenExit(settings.currentScreen.id)
                        || settings.dispatchContextAction(settings.contextActions[0], settings.actionContextKey)) {
                    fail("pending import admitted exit or another Submit"); return
                }
                stage = 21
                break
            case 21:
                if (settings.currentPanel.submitting || settings.currentPanel.editorOpen) return
                if (activeAppearance.activeID !== activeTheme
                        || activeAppearance.darkThemes.length !== themeCount + 1) {
                    fail("import selected a theme or did not publish the saved entry"); return
                }
                settings.requestNavigation({action: "route", route: {page: "appearance", object: "import"}})
                stage++
                break
            case 22:
                if (!settings.currentPanel.editorOpen) return
                find("appearance-import-json", settings.contentItem).text = importJSON
                settings.currentPanel.dispatchAction("appearance-import-submit")
                stage++
                break
            case 23:
                if (settings.currentPanel.submitting || settings.currentPanel.editorOpen) return
                if (activeAppearance.activeID !== activeTheme
                        || activeAppearance.darkThemes.length !== themeCount + 1) {
                    fail("duplicate import changed selection or created another entry"); return
                }
                settings.requestNavigation({action: "route", route: {page: "appearance", object: "import"}})
                stage++
                break
            case 24:
                if (!settings.currentPanel.editorOpen) return
                find("appearance-import-json", settings.contentItem).text = "{}"
                settings.actionFooter.backControl.clicked()
                if (!window.confirmationActive) { fail("discard decision did not open"); return }
                confirmationDialog.item.confirmControl.clicked()
                stage++
                break
            case 25:
                if (window.confirmationActive || settings.nativePopupActive || window.confirmationRestorePending) return
                if (settings.currentPanel.editorOpen || settings.dirty
                        || !settings.currentPanel.importControl.activeFocus) {
                    fail("Discard did not restore Import theme focus: target="
                        + (settings.actionFocusControl === settings.currentPanel.importControl)
                        + " focus=" + (settings.activeFocusItem ? settings.activeFocusItem.objectName : "none")
                        + " buttonFocus=" + settings.currentPanel.importControl.focus
                        + " buttonVisible=" + settings.currentPanel.importControl.visible
                        + " host=" + (window.decisionHost ? window.decisionHost.objectName : "none")); return
                }
                const importView = settings.currentPanel.contentItem
                const importButton = settings.currentPanel.importControl
                const importTop = importButton.mapToItem(importView, 0, 0).y
                if (importTop < 0 || importTop + importButton.height > importView.height + 0.5) {
                    fail("Discard restored Import theme focus outside the viewport"); return
                }
                settings.requestNavigation({action: "route", route: {page: "general", anchor: "launcher-layout"}})
                stage++
                break
            case 26:
                if (settings.page !== "general" || settings.highlightedAnchor !== "launcher-layout") return
                settings.width = 820
                settings.height = 520
                window.width = 800
                window.height = 560
                find("settings-window-reset", settings.contentItem).clicked()
                stage++
                break
            case 27:
                if (window.width !== 640 || window.height !== 420) return
                if (settings.width !== 820 || settings.height !== 520
                        || window.searchInfo.query !== retainedQuery
                        || window.searchInfo.selected_id !== retainedSelection) {
                    fail("launcher reset changed Settings bounds or search state"); return
                }
                settings.requestNavigation({action: "route", route: {page: "calculator", anchor: "rate-updates"}})
                stage++
                break
            case 28:
                if (settings.page !== "calculator" || settings.highlightedAnchor !== "rate-updates") return
                if (!find("settings-calculator-interval", settings.contentItem)) return
                if (window.searchInfo.query !== retainedQuery || window.searchInfo.selected_id !== retainedSelection) {
                    fail("Calculator navigation reset launcher search"); return
                }
                Qt.quit()
            }
        }
    }
}
`

const rankingResetRevealDriver = `
    Timer {
        interval: 20
        running: true
        repeat: true
        property int stage: 0
        property int ticks: 0
        onTriggered: {
            if (++ticks > 200) { console.error("Ranking reset route timed out"); Qt.exit(81); return }
            if (!window.shortcutStartupResolved || !window.rankingResetInfo.known) return
            const settings = window.settingsWindow
            if (stage === 0) {
                settings.width = 720
                settings.height = 480
                if (!window.requestSettingsRoute("general#reset-search-ranking")) return
                stage = 1
                return
            }
            if (settings.page !== "general" || settings.highlightedAnchor !== "reset-search-ranking") return
            if (stage++ === 1) return
            let row = settings.find("settings-ranking-reset", settings.contentItem)
            while (row && row.anchorId !== "reset-search-ranking") row = row.parent
            if (!row || row.height <= 0) return
            const view = settings.currentPanel.contentItem
            const top = row.mapToItem(view, 0, 0).y
            if (top < 0 || top + row.height > view.height + 0.5) {
                console.error("Ranking reset route clipped its label or description")
                Qt.exit(82)
                return
            }
            Qt.quit()
        }
    }
}
`

const hotkeyRoutesDriver = `
    Timer {
        interval: 20; running: true; repeat: true
        property int stage: 0
        property int ticks: 0
        property var captured: null
        property string key: ""
        function fail(message) { console.error("Hotkey routes stage " + stage + ": " + message); Qt.exit(80 + stage) }
        onTriggered: {
            if (++ticks > 300) { fail("timed out"); return }
            const settings = window.settingsWindow
            const panel = settings.currentPanel
            const info = window.shortcutInfo
            if (!window.shortcutStartupResolved || window.searchInfo.loading || info.busy) return
            if (info.recording || window.translateOpen) { fail("navigation recorded or executed a command"); return }
            switch (stage) {
            case 0:
                if (!window.requestSettingsRoute("shortcut#command-translate")) { fail("route rejected"); return }
                stage++; break
            case 1:
                if (!settings.visible || !panel || panel.targetId !== "translate"
                        || info.selected_target.item_id !== "translate") return
                if (!info.saved || info.saved.item_id !== "translate" || panel.choices.length !== 5) {
                    fail("wrong assignment projection"); return
                }
                captured = settings.contextActions.find(value => value.id === "remove")
                key = settings.actionContextKey
                panel.selectionRequested("toggle")
                stage++; break
            case 2:
                if (!panel || panel.targetId !== "toggle" || info.selected_target.action !== "toggle") return
                if (!info.saved || info.saved.action !== "toggle") { fail("toggle assignment was lost"); return }
                if (settings.dispatchContextAction(captured, key)) { fail("stale removal accepted"); return }
                panel.selectionRequested("settings")
                stage++; break
            case 3:
                if (!panel || info.selected_target.item_id !== "settings") return
                if (info.saved || panel.targetId !== "settings") {
                    fail("unassigned command used another binding"); return
                }
                if (window.requestSettingsRoute("shortcut#command-missing")) { fail("unknown target accepted"); return }
                if (!window.requestSettingsRoute("general")) { fail("could not leave collection"); return }
                stage++; break
            case 4:
                if (settings.page !== "general") return
                window.requestSettingsRoute("shortcut#command-translate")
                stage++; break
            case 5:
                if (settings.page !== "shortcut" || !panel || panel.targetId !== "translate"
                        || info.selected_target.item_id !== "translate") return
                if (!info.saved || info.saved.item_id !== "translate" || info.assignments.length !== 2) {
                    fail("reopening changed committed intent"); return
                }
                Qt.quit(); break
            }
        }
    }
}
`

const settingsOrdinaryEditDriver = `
    Timer {
        interval: 20
        running: true
        repeat: true
        property int stage: 0
        property int ticks: 0
        property var settings: window.settingsWindow
        property var editState: null
        property var editor: null
        function fail(message) {
            console.error("Settings ordinary edit regression at stage " + stage + ": " + message)
            Qt.exit(90 + stage)
        }
        onTriggered: {
            if (++ticks > 400) { fail("timed out"); return }
            switch (stage) {
            case 0:
                if (!window.shortcutStartupResolved || window.onboarding || !window.visible) return
                if (!window.requestSettingsRoute("general")) { fail("Settings refused"); return }
                stage++
                break
            case 1:
                if (!settings.visible) return
                editState = runixSettingsEditComponent.createObject(settings)
                editor = runixSettingsTextEditorComponent.createObject(settings.contentItem,
                    {editState: editState, label: "Ephemeral invalid edit"})
                stage++
                break
            case 2:
                if (!editor || editor.status !== Loader.Ready) return
                editState.valid = false
                editState.validationError = "Enter a complete value."
                editState.edit("exact invalid draft")
                editor.field.forceActiveFocus()
                settings.focusSearch()
                if (!settings.dirty || settings.focusedEditState !== editState) {
                    fail("focusOut lost the retained edit state"); return
                }
                if (!settings.requestScreenExit(settings.currentScreen.id) || !window.confirmationActive) {
                    fail("exit did not guard the invalid draft"); return
                }
                if (editState.localValue !== "exact invalid draft"
                        || editState.visibleError !== "Enter a complete value.") {
                    fail("opening the decision changed the draft or error"); return
                }
                confirmationDialog.item.cancelControl.clicked()
                stage++
                break
            case 3:
                if (window.confirmationActive) return
                if (editState.localValue !== "exact invalid draft"
                        || editState.visibleError !== "Enter a complete value.") {
                    fail("Keep editing changed the draft or error"); return
                }
                if (!settings.requestScreenExit(settings.currentScreen.id) || !window.confirmationActive) {
                    fail("retry did not guard the retained draft"); return
                }
                if (editState.localValue !== "exact invalid draft"
                        || editState.visibleError !== "Enter a complete value.") {
                    fail("retry changed the draft or error"); return
                }
                confirmationDialog.item.confirmControl.clicked()
                stage++
                break
            case 4:
                if (settings.visible || window.confirmationActive) return
                if (editState.committedValue !== "" || editState.localValue !== ""
                        || editState.visibleError !== "") {
                    fail("Discard changed committed data or retained a local draft"); return
                }
                Qt.quit()
                break
            }
        }
    }
}`

const thirdPartyLicenseDriver = `
    Timer {
        interval: 20
        running: true
        repeat: true
        property int stage: 0
        property int ticks: 0
        property var settings: null
        property var license: null
        property int listScreen: 0
        property int detailScreen: 0
        function fail(message) {
            console.error("License screen regression at stage " + stage + ": " + message)
            Qt.exit(60 + stage)
        }
        onTriggered: {
            if (++ticks > 500) { fail("timed out"); return }
            switch (stage) {
            case 0:
                if (!window.shortcutStartupResolved || window.searchInfo.loading || !window.visible) return
                if (!window.requestSettingsRoute("general")) { fail("Settings did not open"); return }
                settings = window.settingsWindow
                stage++
                break
            case 1:
                if (!settings.visible) return
                if (!settings.openRoute({page: "about", object: "licenses"})) {
                    fail("license list route was rejected"); return
                }
                stage++
                break
            case 2:
                if (settings.currentScreen.type !== "third-party-licenses") return
                if (settings.navigation.current.route.object !== "licenses") {
                    fail("list route was not retained"); return
                }
                license = settings.currentPanel.sortedComponents[1]
                if (!license || !settings.currentPanel.actionFocusControl) {
                    fail("license list or its first focus target is missing"); return
                }
                listScreen = settings.currentScreen.id
                if (settings.openRoute({page: "about", object: "licenses/not-a-license"})) {
                    fail("unknown license detail route was accepted"); return
                }
                const view = settings.find("license-open-" + license.id, settings.contentItem)
                if (!view) { fail("the selected component has no View control"); return }
                view.forceActiveFocus(Qt.TabFocusReason)
                const open = settings.contextActions.find(action => action.id === "open-license-details")
                if (!open || !settings.dispatchContextAction(open, open.context)) {
                    fail("the selected component's shared View action was rejected"); return
                }
                stage++
                break
            case 3:
                if (settings.currentScreen.type !== "third-party-license") return
                detailScreen = settings.currentScreen.id
                const text = settings.find("third-party-license-text", settings.contentItem)
                const info = settings.inspectLicenses()
                if (!text || text.text !== license.text || info.selected_id !== license.id
                        || info.detail_length !== license.text.length) {
                    fail("detail did not show the complete selected notice"); return
                }
                const copy = settings.contextActions.find(action => action.id === "copy-license-text")
                if (!copy || copy.role !== "primary"
                        || !settings.dispatchContextAction(copy, copy.context)) {
                    fail("shared Copy action was missing or rejected"); return
                }
                if (settings.popScreen(listScreen)) { fail("stale caller instance popped the detail"); return }
                if (!settings.requestScreenExit(detailScreen)) { fail("detail Back was rejected"); return }
                stage++
                break
            case 4:
                if (settings.currentScreen.id !== listScreen
                        || settings.currentScreen.type !== "third-party-licenses"
                        || settings.navigation.current.route.object !== "licenses") return
                if (!settings.requestScreenExit(listScreen)) { fail("list Back was rejected"); return }
                stage++
                break
            case 5:
                if (settings.currentScreen.type !== "settings"
                        || (settings.navigation.current.route.object || "") !== "") return
                Qt.quit()
                break
            }
        }
    }
}
`
