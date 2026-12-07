package product

const settingsSearchDriver = `
    Timer {
        interval: 20
        running: true
        repeat: true
        property int stage: 0
        property int ticks: 0
        property var settings: window.settingsWindow
        property real savedScale: 0
        property var staleResult: null
        property var pendingClick: null
        function fail(message) {
            console.error("Settings search regression at stage " + stage + ": " + message)
            Qt.exit(80 + stage)
        }
        function key(value) {
            const event = {key: value, modifiers: Qt.NoModifier, isAutoRepeat: false, accepted: false}
            settings.searchKey(event)
            return event.accepted
        }
        function click(item) {
            const events = Qt.createQmlObject('import QtTest; TestEvent {}', item)
            const x = item.width / 2, y = item.height / 2
            events.mouseMove(item, x, y, 0, Qt.NoButton, Qt.NoModifier)
            events.mousePress(item, x, y, Qt.LeftButton, Qt.NoModifier, 0)
            events.mouseRelease(item, x, y, Qt.LeftButton, Qt.NoModifier, 0)
            events.destroy()
        }
        onTriggered: {
            if (++ticks > 400) { fail("timed out"); return }
            if (pendingClick) {
                if (!pendingClick.visible || pendingClick.width <= 0 || pendingClick.height <= 0) return
                const target = pendingClick
                pendingClick = null
                click(target)
                return
            }
            switch (stage) {
            case 0:
                if (!window.shortcutStartupResolved || window.onboarding || !window.visible) return
                if (!window.requestSettingsRoute("general")) { fail("Settings refused"); return }
                stage++
                break
            case 1:
                if (!settings.visible) return
                settings.focusSearch()
                settings.updateSearch("масштаб")
                stage++
                break
            case 2:
                if (!settings.searchResults.length) { fail("unloaded Appearance was not indexed"); return }
                if (settings.screenStack.length !== 1 || settings.page !== "general") {
                    fail("query changed the Settings screen stack"); return
                }
                staleResult = settings.searchResults[0]
                settings.updateSearch("default browser")
                if (settings.activateSearch(staleResult, "масштаб")) { fail("stale result activated"); return }
                stage = 102
                break
            case 102:
                const list = settings.find("settings-search-results", settings.contentItem)
                const row = list.itemAtIndex(0)
                if (!row) return
                click(row)
                if (settings.page !== "general") {
                    fail("pointer result did not navigate to Default browser"); return
                }
                stage = 3
                break
            case 3:
                if (settings.page !== "general" || settings.highlightedAnchor !== "default-browser") return
                if (settings.searching
                        || !settings.find("settings-default-browser", settings.contentItem).activeFocus) {
                    fail("result did not exit search and focus its real anchor"); return
                }
                settings.focusSearch()
                settings.updateSearch("no-such-setting-xyz")
                if (settings.searchResults.length || !settings.searching) { fail("No Results state missing"); return }
                if (!key(Qt.Key_Escape) || settings.visible) {
                    fail("search Escape did not request Settings exit"); return
                }
                stage++
                break
            case 4:
                if (settings.visible) return
                if (!window.requestSettingsRoute("general")) { fail("Settings refused reopen"); return }
                stage++
                break
            case 5:
                if (!settings.visible || settings.page !== "general") return
                stage++
                break
            case 6:
                if (settings.page !== "general") return
                settings.updateSearch("interface scale")
                if (!settings.searchResults.length) return
                settings.activateSearch(settings.searchResults[0], settings.searchQuery)
                stage++
                break
            case 7:
                if (settings.page !== "appearance" || settings.highlightedAnchor !== "interface-scale") return
                savedScale = settings.currentPanel.scaleInfo.percent
                settings.updateSearch("interface scale")
                key(Qt.Key_Return)
                if (settings.currentPanel.scaleInfo.percent !== savedScale || settings.searching) {
                    fail("same-anchor navigation changed scale or retained search"); return
                }
                settings.requestNavigation({action: "route", route: {page: "general", anchor: "proxy-configure"}})
                stage++
                break
            case 8:
                const proxy = settings.find("settings-network-panel", settings.contentItem)
                if (settings.page !== "general" || !proxy || proxy.info.busy) return
                proxy.openEditor(false)
                settings.find("network-proxy-host", settings.contentItem).text = "private-draft.invalid"
                settings.focusSearch()
                settings.updateSearch("custom proxy")
                key(Qt.Key_Return)
                if (!window.confirmationActive || settings.page !== "general" || !settings.dirty) {
                    fail("search bypassed dirty editor guard"); return
                }
                pendingClick = confirmationDialog.item.cancelControl
                stage++
                break
            case 9:
                if (window.confirmationActive || settings.nativePopupActive) return
                if (!settings.searching || !settings.dirty
                        || settings.find("network-proxy-host", settings.contentItem).text !== "private-draft.invalid") {
                    fail("Keep editing lost search or draft"); return
                }
                settings.updateSearch("default browser")
                key(Qt.Key_Return)
                if (!window.confirmationActive) { fail("retry did not ask to discard"); return }
                pendingClick = confirmationDialog.item.confirmControl
                stage++
                break
            case 10:
                if (window.confirmationActive || settings.page !== "general") return
                if (settings.searching || settings.dirty) { fail("Discard did not complete search route"); return }
                if (settings.nativePopupActive || settings.highlightedAnchor !== "default-browser"
                        || !settings.find("settings-default-browser", settings.contentItem).activeFocus) return
                if (settings.requestNavigation({action: "route", route: {page: "general", anchor: "missing"}})) {
                    fail("missing target was accepted"); return
                }
                Qt.quit()
            }
        }
    }
}
`
