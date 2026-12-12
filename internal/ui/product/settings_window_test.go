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
	"runix/internal/hotkeysettings"
	"runix/internal/preferences"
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

func (s *settingsWindowSuite) TestStartupToggleKeepsIntentAndShortcutStatus() {
	s.runSettingsWindow(`
    Timer {
        interval: 20; running: true; repeat: true
        property int ticks: 0
        property int changes: 0
        property bool opened: false
        onTriggered: {
            if (++ticks > 200) { Qt.exit(71); return }
            if (!window.shortcutStartupResolved || window.shortcutInfo.busy) return
            if (!opened) {
                opened = true
                window.requestSettingsRoute("general")
                return
            }
            const settings = window.settingsWindow
            const box = settings.find("shortcut-autostart", settings.contentItem)
            const shortcuts = settings.find("settings-shortcut-panel", settings.contentItem)
            if (!box || !shortcuts) return
            const expected = changes === 1
            if (!box.enabled || box.checked !== expected || window.shortcutInfo.autostart.enabled !== expected) {
                Qt.exit(72); return
            }
            if (changes === 2) { Qt.quit(); return }
            const status = shortcuts.feedback
            box.click()
            if (box.enabled || box.checked === expected || shortcuts.feedback !== status) {
                Qt.exit(73); return
            }
            changes++
        }
    }
}`)
}

func (s *settingsWindowSuite) TestHotkeyRoutesPreserveAssignmentsAndRejectStaleActions() {
	s.runSettingsWindow(hotkeyRoutesDriver)
}

func (s *settingsWindowSuite) TestThirdPartyLicenseListDetailAndStackReturn() {
	s.runSettingsWindow(thirdPartyLicenseDriver)
}

func (s *settingsWindowSuite) TestStorageRouteLoadsRealSnapshotAndControls() {
	s.runSettingsWindow(storageSettingsDriver)
}

func (s *settingsWindowSuite) TestCategoryInitialViewportAndRestoration() {
	s.runSettingsWindow(settingsViewportDriver)
}

func (s *settingsWindowSuite) runSettingsWindow(driver string) string {
	if runQtTestSubprocess(s.T()) {
		return ""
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
	if driver == contrastWarningDriver {
		themes := filepath.Join(root, "DATA", "runix", "themes", "nested")
		s.Require().NoError(os.MkdirAll(themes, 0o700))
		fixture := `{"version":1,"name":"Contrast warning fixture","appearance":"dark","colors":{` +
			`"background":"#000000","backgroundSecondary":"#ffffff","text":"#777777",` +
			`"selection":"#8888ff","loader":"#8888ff","red":"#ff5555","orange":"#ff8855",` +
			`"yellow":"#ffff55","green":"#55ff55","blue":"#5555ff","purple":"#8855ff","magenta":"#ff55ff"}}`
		s.Require().NoError(os.WriteFile(filepath.Join(themes, "contrast.json"), []byte(fixture), 0o600))
	}
	s.T().Setenv("QT_FORCE_STDERR_LOGGING", "1")
	s.T().Setenv("QT_QUICK_CONTROLS_STYLE", "Basic")
	ctx := context.Background()
	data, openErr := datadb.Open(ctx, datadb.Environment{DataHome: filepath.Join(root, "DATA")})
	s.Require().NoError(openErr)
	values := preferences.NewDatabase(data)
	seed := map[string]json.RawMessage{"shortcut_onboarding_dismissed": json.RawMessage("true")}
	if driver == translatorToggleDriver {
		seed["translation"] = json.RawMessage(`{"enabledProviders":["yandex"],` +
			`"providerRoutes":{"google":"proxy"}}`)
	}
	const assignments = `{"version":4,"assignments":[{"id":"runix:toggle","action":"toggle",` +
		`"preferred":{"kind":"keyboard","keyboard":{"keysym":106,"modifiers":14}},` +
		`"enabled":true,"activation":"press"},{"id":"runix:command:5:runix:9:translate",` +
		`"action":"command","provider_id":"runix","item_id":"translate",` +
		`"preferred":{"kind":"keyboard","keyboard":{"keysym":107,"modifiers":14}},` +
		`"enabled":true,"activation":"press"}]}`
	if driver == hotkeyRoutesDriver || driver == hotkeyRemovalDriver {
		var saved struct {
			Assignments json.RawMessage `json:"assignments"`
		}
		s.Require().NoError(json.Unmarshal([]byte(assignments), &saved))
		seed[hotkeysettings.AssignmentsKey] = saved.Assignments
	}
	s.Require().NoError(values.Update(func(settings map[string]json.RawMessage) error {
		for key, value := range seed {
			settings[key] = value
		}
		return nil
	}))
	s.NoError(data.Close(ctx))
	original := document
	defer func() { document = original }()
	body := bytes.TrimSpace(original)
	document = append(append([]byte(nil), body[:len(body)-1]...), []byte(driver)...)
	s.Require().NoError(Run([]string{"settings-window-test", "-platform", "offscreen"}, Options{
		ActivationSocket: filepath.Join(root, "activation.sock"), InitialOperation: "show",
	}))
	if driver == settingsSearchDriver {
		data, openErr := datadb.Open(ctx, datadb.Environment{DataHome: filepath.Join(root, "DATA")})
		s.Require().NoError(openErr)
		committed, readErr := preferences.NewDatabase(data).Read()
		s.Require().NoError(readErr)
		s.Equal("true", string(committed["shortcut_onboarding_dismissed"]))
		s.NoError(data.Close(ctx))
	}
	if driver == hotkeyRoutesDriver {
		data, openErr := datadb.Open(ctx, datadb.Environment{DataHome: filepath.Join(root, "DATA")})
		s.Require().NoError(openErr)
		committed, readErr := preferences.NewDatabase(data).Read()
		s.Require().NoError(readErr)
		var legacy struct {
			Assignments json.RawMessage `json:"assignments"`
		}
		s.Require().NoError(json.Unmarshal([]byte(assignments), &legacy))
		s.JSONEq(string(legacy.Assignments), string(committed[hotkeysettings.AssignmentsKey]),
			"route selection must preserve every saved assignment")
		s.NoError(data.Close(ctx))
	}
	if driver == hotkeyActionsDriver {
		data, openErr := datadb.Open(ctx, datadb.Environment{DataHome: filepath.Join(root, "DATA")})
		s.Require().NoError(openErr)
		committed, readErr := preferences.NewDatabase(data).Read()
		s.Require().NoError(readErr)
		s.NotContains(committed, hotkeysettings.AssignmentsKey,
			"Opening and cancelling Assign Hotkey must not create assignment intent")
		s.NoError(data.Close(ctx))
	}
	if driver == hotkeyRemovalDriver {
		data, openErr := datadb.Open(ctx, datadb.Environment{DataHome: filepath.Join(root, "DATA")})
		s.Require().NoError(openErr)
		committed, readErr := preferences.NewDatabase(data).Read()
		s.Require().NoError(readErr)
		var remaining []hotkeysettings.Assignment
		s.Require().NoError(json.Unmarshal(committed[hotkeysettings.AssignmentsKey], &remaining))
		s.Require().Len(remaining, 1)
		s.Equal("toggle", remaining[0].Action)
		s.NoError(data.Close(ctx))
	}
	return root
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
                if (!settings.requestNavigation({action: "route", route: {
                    page: "general", anchor: "default-browser"}})) {
                    fail("Default browser route was rejected"); return
                }
                stage++
                break
            case 5:
                if (settings.page !== "general" || settings.screenStack.length !== 1) return
                const initialScreens = settings.screenStack.length
                if (!settings.requestNavigation({action: "route", route: {page: "general", anchor: "default-browser"}})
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
                if (!window.requestSettingsRoute("general#proxy-mode")) { fail("Proxy route was rejected"); return }
                stage++
                break
            case 11:
                const proxy = find("settings-network-panel", settings.contentItem)
                if (settings.page !== "general" || !proxy || proxy.info.busy) return
                proxy.openEditor(false)
                if (settings.screenStack.length !== 2 || settings.currentScreen.type !== "network-profile") {
                    fail("Network editor did not push a profile screen"); return
                }
                const childID = settings.currentScreen.id
                if (!settings.requestScreenExit(childID) || settings.screenStack.length !== 1
                        || settings.page !== "general") {
                    fail("Back did not restore the General caller"); return
                }
                proxy.openEditor(false)
                find("network-proxy-host", settings.contentItem).text = "127.0.0.1"
                find("network-proxy-port", settings.contentItem).text = "1080"
                if (!settings.dirty) { fail("network editor did not become dirty"); return }
                if (window.requestSettingsRoute("not-a-settings-page") || !settings.dirty
                        || window.confirmationActive) {
                    fail("invalid route changed or blocked the network draft"); return
                }
                settings.requestNavigation({action: "route", route: {page: "general", anchor: "default-browser"}})
                stage++
                break
            case 12:
                if (!window.confirmationActive) return
                if (settings.pendingNavigation.command.route.page !== "general") {
                    fail("network route confirmation lost destination"); return
                }
                confirmationDialog.item.cancelControl.clicked()
                stage++
                break
            case 13:
                if (window.confirmationActive) return
                if (!settings.visible || settings.page !== "general" || !settings.dirty
                        || find("network-proxy-host", settings.contentItem).text !== "127.0.0.1") {
                    fail("Keep editing did not retain the network draft"); return
                }
                settings.requestNavigation({action: "route", route: {page: "general", anchor: "default-browser"}})
                stage++
                break
            case 14:
                if (!window.confirmationActive) return
                confirmationDialog.item.confirmControl.clicked()
                stage++
                break
            case 15:
                if (window.confirmationActive || settings.page !== "general") return
                if (settings.currentPanel.dirty) { fail("Discard did not reset the network draft"); return }
                if (!window.requestSettingsRoute("appearance")) return
                stage++
                break
            case 16:
				if (settings.page !== "appearance" || !settings.currentPanel) return
				if (!settings.requestNavigation({action: "route", route: {page: "appearance", object: "themes"}})) {
					fail("Theme chooser route was rejected"); return
				}
				stage++
				break
			case 17:
				if (settings.currentScreen.type !== "appearance-themes") return
				if (!settings.requestNavigation({action: "route", route: {page: "appearance", object: "problems"}})) {
					fail("Theme problems route was rejected"); return
				}
				stage++
				break
			case 18:
				if (settings.currentScreen.type !== "appearance-problems") return
				if (settings.screenStack.length !== 3 || !settings.currentPanel.problemsOpen) {
					fail("Theme problems did not open from the chooser"); return
				}
				if (!settings.requestScreenExit(settings.currentScreen.id) || settings.screenStack.length !== 2
						|| settings.currentScreen.type !== "appearance-themes"
						|| settings.navigation.current.route.object !== "themes") {
					fail("Back did not restore the theme chooser"); return
				}
				settings.requestNavigation({action: "route", route: {page: "general", anchor: "launcher-layout"}})
				stage = 26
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
        property string savedIntent: ""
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
                savedIntent = JSON.stringify(info.assignments)
                window.shortcutRequest("select", {action: "command", provider_id: "runix", item_id: "translate"})
                stage++; break
            case 1:
                if (info.selected_target.item_id !== "translate") return
                if (!window.requestSettingsRoute("shortcut#toggle-shortcut")) { fail("toggle route rejected"); return }
                stage++; break
            case 2:
                if (!settings.visible || !panel || info.selected_target.action !== "toggle") return
                const shortcutPanel = settings.find("settings-shortcut-panel", settings.contentItem)
                if (!info.saved || info.saved.action !== "toggle"
                        || !shortcutPanel || shortcutPanel.target.action !== "toggle") {
                    fail("Settings did not restore the main toggle editor"); return
                }
                for (const anchor of [
                    "hotkey-assignments", "command-translate", "command-settings", "command-missing"
                ]) {
                    if (window.requestSettingsRoute("shortcut#" + anchor)) { fail("obsolete target accepted"); return }
                }
                if (JSON.stringify(info.assignments) !== savedIntent) { fail("navigation changed assignments"); return }
                if (!window.requestSettingsRoute("general")) { fail("could not leave shortcut settings"); return }
                stage++; break
            case 3:
                if (settings.page !== "general") return
                if (!window.requestSettingsRoute("shortcut")) { fail("public shortcut page rejected"); return }
                stage++; break
            case 4:
                if (settings.page !== "general" || settings.highlightedAnchor !== "toggle-shortcut"
                        || !panel || info.selected_target.action !== "toggle") return
                if (!info.saved || info.saved.action !== "toggle" || JSON.stringify(info.assignments) !== savedIntent) {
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
            if (settings && settings.visible && settings.actionFooter
                    && settings.actionFooter.contextIcon !== settingsScreenIcon) {
                fail("Settings icon changed while browsing About or licenses"); return
            }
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

const storageSettingsDriver = `
    Timer {
        interval: 20
        running: true
        repeat: true
        property int ticks: 0
        property int stage: 0
        property var settings: null
        function fail(message) {
            console.error("Storage settings regression: " + message)
            Qt.exit(80)
        }
        onTriggered: {
            if (++ticks > 500) { fail("timed out at stage " + stage); return }
            if (!settings) {
                if (!window.shortcutStartupResolved || window.searchInfo.loading || !window.visible) return
                if (!window.requestSettingsRoute("storage")) { fail("Storage route was rejected"); return }
                settings = window.settingsWindow
                return
            }
            if (!settings.visible || settings.page !== "storage") return
            if (stage === 0) {
                if (!settings.storageInfo || !settings.storageInfo.statsReady) return
                if (!settings.storageInfo.stats || settings.storageInfo.stats.MainBytes <= 0) {
                    fail("DATA snapshot did not report the physical main file"); return
                }
                for (const id of ["settings-storage-automatic", "settings-storage-optimize"])
                    if (!settings.find(id, settings.contentItem)) { fail("missing Storage control " + id); return }
                const actions = settings.currentPanel.contextActions.map(value => value.id)
                if (JSON.stringify(actions) !== JSON.stringify([
                        "optimize", "details", "refresh", "collect", "compact", "diagnostics"])) {
                    fail("Storage Actions order changed: " + JSON.stringify(actions)); return
                }
                if (settings.dataEditingPaused) { fail("edit admission remained paused"); return }
                if (!settings.requestNavigation({action: "route", route: {page: "storage", object: "details"}})) {
                    fail("Storage details route was rejected"); return
                }
                stage = 1
                return
            }
            if (stage === 1 && settings.currentScreen.type === "storage-details") {
                if (!settings.find("settings-storage-panel", settings.contentItem)) {
                    fail("Storage details did not load"); return
                }
                if (!settings.requestNavigation({action: "pop", instance: settings.currentScreen.id})) {
                    fail("Storage details Back was rejected"); return
                }
                stage = 2
                return
            }
            if (stage === 2 && settings.currentScreen.type === "settings") {
                if (!settings.storageInfo.statsReady) { fail("Storage caller snapshot was not retained"); return }
                if (!settings.requestNavigation({action: "route", route: {page: "storage", object: "diagnostics"}})) {
                    fail("Storage diagnostics route was rejected"); return
                }
                stage = 3
                return
            }
            if (stage === 3 && settings.currentScreen.type === "storage-diagnostics") {
                if (!settings.find("settings-storage-copy-diagnostics", settings.contentItem)) {
                    fail("Storage diagnostics copy control is missing"); return
                }
                if (!settings.requestNavigation({action: "pop", instance: settings.currentScreen.id})) {
                    fail("Storage diagnostics Back was rejected"); return
                }
				stage = 4
				return
			}
			if (stage === 4 && settings.currentScreen.type === "settings") {
				if (!settings.storageInfo.statsReady) { fail("diagnostics Back did not restore Storage"); return }
				Qt.exit(0)
			}
        }
    }
}`

const settingsViewportDriver = `
    Timer {
        interval: 20
        running: true
        repeat: true
        property int stage: 0
        property int ticks: 0
        property int settled: 0
        property int pageIndex: 0
        property var settings: null
        property var pages: ["general", "appearance", "calculator", "translator", "notes", "storage", "about"]
        property real savedScroll: 0
        function fail(message) {
            console.error("Settings viewport stage " + stage + ": " + message)
            Qt.exit(90 + stage)
        }
        function route(page, anchor) {
            settled = 0
            if (!settings.requestNavigation({action: "route", route: {page: page, anchor: anchor || ""}}))
                fail("route rejected: " + page)
        }
        onTriggered: {
            if (++ticks > 500) { fail("timed out"); return }
            if (!settings) {
                if (!window.shortcutStartupResolved || window.searchInfo.loading || !window.visible) return
                if (!window.requestSettingsRoute("general")) { fail("initial route rejected"); return }
                settings = window.settingsWindow
                settings.width = 720
                settings.height = 480
                return
            }
            if (!settings.visible || !settings.currentPanel) return
            const view = settings.currentPanel.contentItem
            switch (stage) {
            case 0:
                if (settings.page !== pages[pageIndex]) return
                if (settings.page === "storage"
                        && (!settings.storageInfo.statsReady || settings.storageInfo.busy)) return
                if (++settled < 8) return
                if (view.contentY !== 0) { fail(pages[pageIndex] + " skipped leading content"); return }
                if (++pageIndex < pages.length) { route(pages[pageIndex]); return }
                route("storage")
                stage++
                break
            case 1: {
                if (settings.page !== "storage" || settings.storageInfo.busy || ++settled < 8) return
                const automatic = settings.find("settings-storage-automatic", settings.contentItem)
                const optimize = settings.find("settings-storage-optimize", settings.contentItem)
                if (!automatic || !optimize) { fail("three Storage rows are incomplete"); return }
                automatic.forceActiveFocus(Qt.OtherFocusReason)
                savedScroll = view.contentY
                route("about")
                stage++
                break
            }
            case 2:
                if (settings.page !== "about" || ++settled < 8) return
                route("storage")
                stage++
                break
            case 3: {
                if (settings.page !== "storage" || ++settled < 8) return
                if (Math.abs(view.contentY - savedScroll) > 1) {
                    fail("restored viewport " + view.contentY + " instead of " + savedScroll
                        + "; saved " + JSON.stringify(settings.navigation.current.view)
                        + "; focus " + settings.pageFocusID + "; reflow blocked "
                        + settings.restoredFocusOutsideViewport); return
                }
                const automatic = settings.find("settings-storage-automatic", settings.contentItem)
                if (!automatic.activeFocus) { fail("saved control focus was lost"); return }
                settings.find("settings-storage-optimize", settings.contentItem).forceActiveFocus(Qt.TabFocusReason)
                settled = 0
                stage++
                break
            }
            case 4: {
                if (++settled < 8) return
                const optimize = settings.find("settings-storage-optimize", settings.contentItem)
                const position = optimize.mapToItem(view, 0, 0)
                if (position.y < 0 || position.y + optimize.height > view.height) {
                    fail("Optimize control was not visible"); return
                }
                route("storage", "storage-optimize")
                stage++
                break
            }
            case 5: {
                if (++settled < 8) return
                const optimize = settings.find("settings-storage-optimize", settings.contentItem)
                const point = optimize.mapToItem(view, 0, 0)
                if (!optimize.activeFocus || point.y < 0 || point.y + optimize.height > view.height) {
                    fail("explicit Optimize anchor did not reveal and focus its control"); return
                }
                Qt.exit(0)
            }
            }
        }
    }
}`
