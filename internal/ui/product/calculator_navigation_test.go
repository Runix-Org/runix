package product

func (s *settingsWindowSuite) TestCalculatorInformationActionsRestoreCaller() {
	s.runSettingsWindow(calculatorNavigationDriver)
}

const calculatorNavigationDriver = `
    Timer {
        interval: 20
        running: true
        repeat: true
        property int stage: 0
        property int ticks: 0
        property var settings: null
        property var captured: null
        property int caller: 0
        property int child: 0
        function fail(message) {
            console.error("Calculator navigation regression at stage " + stage + ": " + message)
            Qt.exit(90 + stage)
        }
        onTriggered: {
            if (++ticks > 500) { fail("timed out"); return }
            switch (stage) {
            case 0:
                if (!window.shortcutStartupResolved || window.searchInfo.loading || !window.visible) return
                if (!window.requestSettingsRoute("calculator")) { fail("Settings did not open"); return }
                settings = window.settingsWindow
                stage++
                break
            case 1:
                if (!settings.visible || !settings.currentPanel || !settings.currentPanel.actionFocusControl) return
                caller = settings.currentScreen.id
                captured = settings.contextActions.find(action => action.id === "view-sources")
                if (!captured || !settings.dispatchContextAction(captured, captured.context)) {
                    fail("sources Action was rejected"); return
                }
                stage++
                break
            case 2:
                if (settings.currentScreen.type !== "calculator-sources" || !settings.currentPanel) return
                child = settings.currentScreen.id
                if (settings.navigation.current.route.object !== "sources"
                        || settings.currentPanel.mode !== "sources") {
                    fail("source route and displayed mode differ"); return
                }
                if (settings.dispatchContextAction(captured, captured.context)) {
                    fail("covered caller Action was accepted"); return
                }
                if (settings.popScreen(caller)) { fail("stale caller popped child"); return }
                if (!settings.requestScreenExit(child)) { fail("sources Back failed"); return }
                stage++
                break
            case 3:
                if (settings.currentScreen.id !== caller || !settings.currentPanel) return
                const action = settings.contextActions.find(value => value.label === "Show Calculator Diagnostics")
                if (!action || !settings.dispatchContextAction(action, action.context)) {
                    fail("diagnostics Action was rejected"); return
                }
                stage++
                break
            case 4:
                if (settings.currentScreen.type !== "calculator-diagnostics" || !settings.currentPanel) return
                if (settings.currentPanel.mode !== "diagnostics") { fail("wrong diagnostic document"); return }
                if (!settings.requestScreenExit(settings.currentScreen.id)) { fail("diagnostics Back failed"); return }
                stage++
                break
            case 5:
                if (settings.currentScreen.id !== caller || settings.currentScreen.type !== "settings") return
                if (settings.navigation.current.route.page !== "calculator"
                        || (settings.navigation.current.route.object || "") !== "") {
                    fail("caller route was not restored"); return
                }
                Qt.quit()
                break
            }
        }
    }
}
`
