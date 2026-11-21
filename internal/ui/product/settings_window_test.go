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
	s.T().Setenv("QT_QUICK_CONTROLS_STYLE", "Basic")
	config := filepath.Join(root, "CONFIG", "runix")
	s.Require().NoError(os.MkdirAll(config, 0o700))
	s.Require().NoError(os.WriteFile(filepath.Join(config, "config.json"),
		[]byte(`{"shortcut_onboarding_dismissed":true}`), 0o600))
	original := document
	defer func() { document = original }()
	body := bytes.TrimSpace(original)
	document = append(append([]byte(nil), body[:len(body)-1]...), []byte(settingsWindowDriver)...)
	s.Require().NoError(Run([]string{"settings-window-test", "-platform", "offscreen"}, Options{
		ActivationSocket: filepath.Join(root, "activation.sock"), InitialOperation: "show",
	}))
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
                if (!window.requestSettingsRoute("settings")) { fail("General route was rejected"); return }
                settings = window.settingsWindow
                stage++
                break
            case 2:
                if (!settings.visible) return
                if (settings !== window.settingsWindow || settings.page !== "general") {
                    fail("Settings did not open one General window"); return
                }
                if (!window.requestSettingsRoute("appearance")) { fail("Appearance route was rejected"); return }
                stage++
                break
            case 3:
                if (settings.page !== "appearance" || !settings.navigation.canBack) return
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
                if (settings.page !== "browser" || !settings.navigation.canBack) return
                const entryCount = settings.navigation.entries.length
                const historyIndex = settings.navigation.currentIndex
                if (!settings.requestNavigation({action: "route", route: {page: "browser"}})
                        || settings.navigation.entries.length !== entryCount
                        || settings.navigation.currentIndex !== historyIndex) {
                    fail("same-page navigation created duplicate history"); return
                }
                if (!settings.requestNavigation({action: "back"})) { fail("Back was rejected"); return }
                stage++
                break
            case 6:
                if (settings.page !== "appearance") return
                if (settings.stableFocus() !== "settings-interface-scale"
                        || settings.currentPanel.contentItem.contentY <= 0) {
                    fail("Back did not restore Appearance focus and scroll"); return
                }
                if (!settings.requestNavigation({action: "forward"})) { fail("Forward was rejected"); return }
                stage++
                break
            case 7:
                if (settings.page !== "browser") return
                if (!settings.requestNavigation({action: "route", route: {
                    page: "appearance", anchor: "interface-scale"}})) {
                    fail("anchor route was rejected"); return
                }
                stage++
                break
            case 8:
                if (settings.page !== "appearance" || settings.highlightedAnchor !== "interface-scale") return
                if (settings.currentPanel.scaleInfo.percent !== savedScale) {
                    fail("anchor navigation mutated the scale setting"); return
                }
                settings.requestNavigation({action: "close"})
                stage++
                break
            case 9:
                if (settings.visible) return
                if (window.searchInfo.query !== retainedQuery || window.searchInfo.selected_id !== retainedSelection
                        || !window.visible) {
                    fail("closing Settings changed launcher visibility, query or selection"); return
                }
                if (!window.requestSettingsRoute("settings") || window.settingsWindow !== settings) {
                    fail("reopening created a second Settings window"); return
                }
                stage++
                break
            case 10:
                if (!settings.visible) return
                if (!window.requestSettingsRoute("network")) { fail("Network route was rejected"); return }
                stage++
                break
            case 11:
                if (settings.page !== "network" || !settings.currentPanel.info
                        || settings.currentPanel.info.busy) return
                find("network-proxy-mode", settings.contentItem).currentIndex = 2
                find("network-proxy-url", settings.contentItem).text = "socks5h://127.0.0.1:1080"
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
                        || find("network-proxy-url", settings.contentItem).text !== "socks5h://127.0.0.1:1080") {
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
                const importField = find("appearance-import-json", settings.contentItem)
                if (!importField) return
                importField.text = "{}"
                if (!settings.dirty) { fail("appearance import editor did not become dirty"); return }
                settings.requestNavigation({action: "close"})
                stage++
                break
            case 17:
                if (!window.confirmationActive) return
                confirmationDialog.item.confirmControl.clicked()
                stage++
                break
            case 18:
                if (window.confirmationActive || settings.visible) return
                if (settings.currentPanel && settings.currentPanel.dirty) {
                    fail("Discard close retained the appearance import draft"); return
                }
                if (window.searchInfo.query !== retainedQuery || window.searchInfo.selected_id !== retainedSelection) {
                    fail("dirty Settings close changed launcher selection"); return
                }
                Qt.quit()
            }
        }
    }
}
`
