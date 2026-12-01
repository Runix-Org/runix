package product

func (s *settingsWindowSuite) TestAssignHotkeyUsesCurrentSupportedChoiceWithoutExecution() {
	s.runSettingsWindow(hotkeyActionsDriver)
}

const hotkeyActionsDriver = `
    Timer {
        interval: 20; running: true; repeat: true
        property int ticks: 0
        property int stage: 0
        function fail(message) {
            running = false
            console.error("Hotkey Actions regression at stage " + stage + ": " + message)
            Qt.exit(80)
        }
        onTriggered: {
            if (++ticks > 300) { fail("timed out"); return }
            if (!window.shortcutStartupResolved || !window.searchContext || window.searchInfo.loading
                    || window.shortcutInfo.busy) return
            switch (stage) {
            case 0:
                window.searchContext.submitQuery("Aaa Settings Window Fixture")
                stage++; break
            case 1:
                if (!window.searchInfo.selected_id) return
                if (window.searchInfo.selected_provider !== "desktop"
                        || window.contextActions.some(value => value.id === "assign-hotkey"
                            || value.id === "edit-hotkey")) {
                    fail("unsupported desktop assignment offered"); return
                }
                window.searchContext.submitQuery("settings")
                stage++; break
            case 2:
                if (!window.searchInfo.selected_id) return
                const choice = (window.shortcutInfo.choices || []).find(value => value.id === "settings")
                if (window.searchInfo.selected_provider !== "runix" || !choice || !choice.available
                        || choice.identity !== window.searchInfo.selected_id) {
                    fail("current supported command missing"); return
                }
                const captured = window.contextActions.find(value => value.id === "assign-hotkey")
                if (!captured || !captured.enabled) { fail("Assign Hotkey not offered"); return }
                const stale = Object.assign({}, captured, {commandChoice: Object.assign({}, captured.commandChoice,
                    {identity: "stale-identity"})})
                if (window.dispatchContextAction(stale, window.actionContextKey)) {
                    fail("stale full identity accepted"); return
                }
                if (!window.dispatchContextAction(captured, window.actionContextKey)) {
                    fail("current action rejected"); return
                }
                stage++; break
            case 3:
                const settings = window.settingsWindow
                if (!settings.visible || window.shortcutInfo.selected_target.item_id !== "settings") return
                if (settings.navigation.current.route.page !== "shortcut"
                        || settings.navigation.current.route.anchor !== "command-settings"
                        || window.shortcutInfo.recording || window.launchInfo.busy || window.shortcutInfo.saved
                        || window.searchInfo.query !== "settings") {
                    fail("wrong route, recording or command execution"); return
                }
                running = false
                Qt.quit(); break
            }
        }
    }
}
`
