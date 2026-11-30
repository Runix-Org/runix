package product

// The full product harness owns QApplication isolation and private XDG trees.
func (s *settingsWindowSuite) TestContentLanguagePickerCommitAndRestartState() {
	s.runSettingsWindow(contentLanguageDriver)
}

const contentLanguageDriver = `
    Timer {
        interval: 20; running: true; repeat: true
        property int stage: 0
        property int ticks: 0
        property var settings: window.settingsWindow
        property var box: null
        function fail(message) {
            console.error("Content language stage " + stage + ": " + message)
            Qt.exit(80 + stage)
        }
        function choose(code) {
            const index = box.model.findIndex(value => value.code === code)
            if (index < 0) { fail("missing language " + code); return }
            box.activated(index)
        }
        onTriggered: {
            if (++ticks > 200) { fail("timed out"); return }
            const info = settings.contentLanguageInfo
            switch (stage) {
            case 0:
                if (!window.shortcutStartupResolved || window.searchInfo.loading) return
                window.requestSettingsRoute("appearance")
                stage++
                break
            case 1:
                if (settings.page !== "appearance" || !settings.visible) return
                settings.updateSearch("язык")
                const target = settings.searchResults.find(value => value.route.page === "general"
                    && value.route.anchor === "content-language")
                if (!target) { fail("missing unloaded-page language search"); return }
                settings.activateSearch(target, settings.searchQuery)
                stage++
                break
            case 2:
                if (settings.page !== "general" || settings.highlightedAnchor !== "content-language") return
                box = settings.find("settings-content-language", settings.contentItem)
                if (!box || !box.model.length) return
                if (box.currentIndex !== 1 || info.effective !== "en" || info.committed !== "en") {
                    fail("System position became the default"); return
                }
                box.popup.open()
                box.filterText = "Deutsch"
                if (box.visibleModelIndices.length !== 1 || box.model[box.visibleModelIndices[0]].code !== "de") {
                    fail("native-name filtering lost stable choice"); return
                }
                box.popup.close()
                if (info.committed !== "en" || info.restart_required || info.pending) {
                    fail("filter/cancel changed preference"); return
                }
                choose("de")
                if (!settings.contentLanguageInfo.pending || box.enabled) {
                    fail("save was not guarded"); return
                }
                stage++
                break
            case 3:
                if (info.pending) return
                if (info.committed !== "de" || info.effective !== "en" || !info.restart_required || info.error) {
                    fail("committed and startup policies are inconsistent"); return
                }
                choose("en")
                stage++
                break
            case 4:
                if (info.pending) return
                if (info.committed !== "en" || info.restart_required) { fail("revert left pending restart"); return }
                choose("de")
                stage++
                break
            case 5:
                if (info.pending) return
                if (!settings.currentPanel.dispatchAction("settings-content-language-restart")) {
                    fail("explicit Restart rejected"); return
                }
                stage++
                break
            case 6:
                if (!info.operation_error) return
                if (info.committed !== "de" || info.effective !== "en" || !info.restart_required || info.pending) {
                    fail("restart failure lost saved intent"); return
                }
                Qt.quit()
            }
        }
    }
}
`
