package product

func (s *settingsWindowSuite) TestAssignHotkeyUsesCurrentSupportedChoiceWithoutExecution() {
	s.runSettingsWindow(hotkeyActionsDriver)
}

func (s *settingsWindowSuite) TestRootHotkeyAccessoriesFollowSelectionAndLiveEvidence() {
	s.runSettingsWindow(rootHotkeyAccessoriesDriver)
}

func (s *settingsWindowSuite) TestRootHotkeyRemovalIsImmediateAndRejectsStaleTarget() {
	s.runSettingsWindow(hotkeyRemovalDriver)
}

const hotkeyRemovalDriver = `
    Timer {
        interval: 20; running: true; repeat: true
        property int ticks: 0
        property int stage: 0
        property var captured: null
        function fail(message) {
            running = false
            console.error("Hotkey removal regression: " + message)
            Qt.exit(81)
        }
        function removeAction() { return window.contextActions.find(value => value.id === "remove-hotkey") }
        onTriggered: {
            if (++ticks > 400) { fail("timed out"); return }
            if (!window.shortcutStartupResolved || !window.searchContext || window.searchInfo.loading) return
            if (stage === 0) {
                if (window.shortcutInfo.busy) return
                window.searchContext.submitQuery("translate")
                stage++; return
            }
            if (!window.searchInfo.selected_id || window.searchInfo.selected_provider !== "runix"
                    || window.shortcutInfo.busy) return
            if (stage === 1) {
                if (!removeAction()) return
                const actions = window.contextActions.filter(value => value.group === "Quick Access"
                    && value.id.endsWith("-hotkey"))
                if (actions.length !== 2 || actions[0].id !== "change-hotkey" || actions[1].id !== "remove-hotkey") {
                    fail("unexpected Quick Access hotkeys: " + actions.map(value => value.id).join()); return
                }
                captured = removeAction()
                if (!window.dispatchContextAction(captured, window.actionContextKey)) {
                    fail("remove rejected"); return
                }
                stage++; return
            }
            if (stage === 2) {
                if (window.confirmationActive) { fail("removal requested confirmation"); return }
                if (window.shortcutInfo.busy || window.rootHotkeyCaller) return
                if ((window.shortcutInfo.assignments || []).some(value => value.item_id === "translate")) {
                    fail("immediate removal did not clear the current assignment"); return
                }
                if (!(window.shortcutInfo.assignments || []).some(value => value.action === "toggle")
                        || !window.contextActions.some(value => value.id === "assign-hotkey")) {
                    fail("removal affected another assignment"); return
                }
                window.searchContext.submitQuery("settings")
                stage++; return
            }
            if (stage === 3) {
                if (!window.searchInfo.selected_id || window.searchInfo.selected_provider !== "runix") return
                if (window.dispatchContextAction(captured, captured.context)) {
                    fail("stale removal accepted on another selection"); return
                }
                running = false
                Qt.quit()
            }
        }
    }
}
`

const rootHotkeyAccessoriesDriver = `
    Timer {
        interval: 20; running: true; repeat: true
        property int ticks: 0
        property int stage: 0
        property var rows: null
        property var identities: []
        property var revision: null
        property var geometry: null
        function find(item) {
            if (item.objectName === "search-results") return item.item
            for (const child of item.children || []) {
                const result = find(child)
                if (result) return result
            }
            return null
        }
        function choice(identity, state, label, enabled) {
            return {identity: identity, available: true, assigned: true, target: {enabled: enabled},
                state: state, effective_label: label}
        }
        function fail(message) {
            running = false
            console.error("Root accessory regression at stage " + stage + ": " + message)
            Qt.exit(81)
        }
        onTriggered: {
            if (++ticks > 200) { fail("timed out"); return }
            if (!window.shortcutStartupResolved || window.searchInfo.loading || window.shortcutInfo.busy) return
            if (!rows) rows = find(window.contentItem)
            if (!rows || rows.view.count < 2) return
            rows.view.forceLayout()
            const first = rows.view.itemAtIndex(0)
            const second = rows.view.itemAtIndex(1)
            if (!first || !second || !first.rowPresentation || !second.rowPresentation) return
            if (stage === 0) {
                identities = [first.collectionKey, second.collectionKey]
                rows.select(0)
                rows.hotkeyChoices = [choice(identities[0], "active", "Super + Q", true),
                    choice(identities[1], "active", "Super + W", true)]
                stage++; return
            }
            const a = first.rowPresentation.inspect()
            const b = second.rowPresentation.inspect()
            if (stage === 1) {
                if (a.accessories.slice(-1)[0].kind !== "keycaps"
                        || b.accessories.slice(-1)[0].kind !== "text") {
                    fail("selected active row did not replace type exclusively"); return
                }
                geometry = [a.title_width, a.badge.region_width, a.badge.x]
                revision = [rows.info.generation, rows.info.rows_revision, rows.info.query_revision]
                rows.select(1)
                stage++; return
            }
            if (stage === 2) {
                if (a.accessories.slice(-1)[0].kind !== "text"
                        || b.accessories.slice(-1)[0].kind !== "keycaps"
                        || geometry[0] !== a.title_width || geometry[1] !== a.badge.region_width
                        || geometry[2] !== a.badge.x) {
                    fail("selection did not restore type with stable text geometry"); return
                }
                rows.select(0)
                stage++; return
            }
            const states = ["inactive", "pending", "mismatch", "unconfirmed", "revoked"]
            if (stage > 3 && a.accessories.slice(-1)[0].kind !== "text") {
                fail("inactive evidence claimed an active keycap"); return
            }
            if (stage >= 3 && stage < 3 + states.length) {
                rows.hotkeyChoices = [choice(identities[0], states[stage - 3], "Super + Q", true)]
                stage++; return
            }
            if (stage === 3 + states.length) {
                rows.hotkeyChoices = [choice(identities[0], "active", "Super + Q", false)]
                stage++; return
            }
            if (stage === 4 + states.length) {
                rows.hotkeyChoices = []
                stage++; return
            }
            if (stage === 5 + states.length) {
                rows.hotkeyChoices = [choice(identities[0], "active", "Super + Q", true)]
                rows.selectionVisible = false
                stage++; return
            }
            if (stage === 6 + states.length) {
                rows.selectionVisible = true
                rows.hotkeyChoices = null
                stage++; return
            }
            if (revision[0] !== rows.info.generation || revision[1] !== rows.info.rows_revision
                    || revision[2] !== rows.info.query_revision || rows.info.selected_id !== identities[0]) {
                fail("accessory updates replaced search or lost selection"); return
            }
            running = false
            Qt.quit()
        }
    }
}
`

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
                if (!captured || !captured.enabled || captured.group !== "Quick Access") {
                    fail("Assign Hotkey not offered in Quick Access"); return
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
