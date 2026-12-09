package product

func (s *settingsWindowSuite) TestAssignHotkeyUsesCurrentSupportedChoiceWithoutExecution() {
	s.runSettingsWindow(hotkeyActionsDriver)
}

func (s *settingsWindowSuite) TestRootHotkeyRemovalRequiresCurrentConfirmation() {
	s.runSettingsWindow(hotkeyRemovalDriver)
}

const hotkeyActionsDriver = `
    Timer {
        interval: 20; running: true; repeat: true
        property int ticks: 0
        property int stage: 0
        property string identity: ""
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
                        || !window.contextActions.some(value => value.id === "assign-hotkey")) {
                    fail("catalog desktop assignment missing"); return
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
                identity = choice.identity
                const captured = window.contextActions.find(value => value.id === "assign-hotkey")
                if (!captured || !captured.enabled || captured.group !== "Configuration") {
                    fail("Assign Hotkey not offered in Configuration"); return
                }
                const stale = Object.assign({}, captured, {commandChoice: Object.assign({}, captured.commandChoice,
                    {identity: "stale-identity"})})
                if (window.dispatchContextAction(stale, window.actionContextKey)) {
                    fail("stale full identity accepted"); return
                }
                const oldSource = Object.assign({}, captured, {commandChoice: Object.assign({}, captured.commandChoice,
                    {source_generation: captured.commandChoice.source_generation + 1})})
                if (window.dispatchContextAction(oldSource, window.actionContextKey)) {
                    fail("stale source accepted"); return
                }
                if (!window.dispatchContextAction(captured, window.actionContextKey)) {
                    fail("current action rejected"); return
                }
                stage++; break
            case 3:
                if (!window.rootHotkeyRecorder || !window.rootHotkeyRecorder.visible) return
                if (window.settingsWindow.visible || !window.shortcutInfo.recording || window.launchInfo.busy
                        || window.shortcutInfo.saved || window.searchInfo.query !== "settings"
                        || window.rootHotkeyRecorder.itemTitle !== "Settings") {
                    fail("wrong recorder, Settings navigation or command execution"); return
                }
                window.rootHotkeyRecorder.close()
                stage++; break
            case 4:
                if (window.shortcutInfo.recording || window.rootHotkeyCaller) return
                if (window.searchInfo.query !== "settings" || window.searchInfo.selected_id !== identity
                        || window.settingsWindow.visible || window.shortcutInfo.saved) {
                    fail("cancel did not preserve caller and intent"); return
                }
                running = false
                Qt.quit(); break
            }
        }
    }
}
`

const hotkeyRemovalDriver = `
    Timer {
        interval: 20; running: true; repeat: true
        property int ticks: 0
        property int stage: 0
        property var captured: null
        function fail(message) {
            running = false
            console.error("Hotkey removal regression at stage " + stage + ": " + message)
            Qt.exit(81)
        }
        function removeAction() { return window.contextActions.find(value => value.id === "remove-hotkey") }
        onTriggered: {
            if (++ticks > 400) { fail("timed out"); return }
            if (!window.shortcutStartupResolved || !window.searchContext || window.searchInfo.loading) return
            switch (stage) {
            case 0:
                if (window.shortcutInfo.busy) return
                window.searchContext.submitQuery("translate")
                stage++; break
            case 1:
                if (window.shortcutInfo.busy || !removeAction()) return
                const actions = window.contextActions.filter(value => value.group === "Configuration")
                if (actions.length !== 2 || actions[0].id !== "change-hotkey" || actions[1].id !== "remove-hotkey") {
                    fail("inactive assignment lacks ordered Change/Remove"); return
                }
                captured = removeAction()
                if (!window.dispatchContextAction(captured, window.actionContextKey)) {
                    fail("remove rejected"); return
                }
                stage++; break
            case 2:
                if (!window.confirmationActive || !confirmationDialog.item.cancelControl.activeFocus) return
                if (!(window.shortcutInfo.assignments || []).some(value => value.item_id === "translate")) {
                    fail("removed before confirmation"); return
                }
                confirmationDialog.item.cancelControl.clicked()
                stage++; break
            case 3:
                if (window.confirmationActive || window.shortcutInfo.busy || window.rootHotkeyCaller) return
                if (!(window.shortcutInfo.assignments || []).some(value => value.item_id === "translate")) {
                    fail("cancel removed intent"); return
                }
                window.searchContext.submitQuery("settings")
                stage++; break
            case 4:
                if (!window.searchInfo.selected_id || window.searchInfo.selected_provider !== "runix") return
                if (window.dispatchContextAction(captured, captured.context)) {
                    fail("stale removal accepted on another selection"); return
                }
                window.searchContext.submitQuery("translate")
                stage++; break
            case 5:
                if (window.shortcutInfo.busy || !removeAction()) return
                if (!window.dispatchContextAction(removeAction(), window.actionContextKey)) {
                    fail("second remove rejected"); return
                }
                stage++; break
            case 6:
                if (!window.confirmationActive || !confirmationDialog.item.cancelControl.activeFocus) return
                window.searchContext.submitQuery("settings")
                stage++; break
            case 7:
                if (window.confirmationActive || window.shortcutInfo.busy || window.rootHotkeyCaller) return
                if (!(window.shortcutInfo.assignments || []).some(value => value.item_id === "translate")) {
                    fail("stale confirmation removed intent"); return
                }
                window.searchContext.submitQuery("translate")
                stage++; break
            case 8:
                if (window.shortcutInfo.busy || !removeAction()) return
                if (!window.dispatchContextAction(removeAction(), window.actionContextKey)) {
                    fail("final remove rejected"); return
                }
                stage++; break
            case 9:
                if (!window.confirmationActive || !confirmationDialog.item.cancelControl.activeFocus) return
                confirmationDialog.item.confirmControl.clicked()
                stage++; break
            case 10:
                if (window.confirmationActive || window.shortcutInfo.busy || window.rootHotkeyCaller) return
                if ((window.shortcutInfo.assignments || []).some(value => value.item_id === "translate")
                        || !(window.shortcutInfo.assignments || []).some(value => value.action === "toggle")
                        || !window.contextActions.some(value => value.id === "assign-hotkey")
                        || window.searchInfo.query !== "translate" || window.settingsWindow.visible) {
                    fail("confirmed removal affected other intent or lost caller"); return
                }
                running = false
                Qt.quit(); break
            }
        }
    }
}
`
