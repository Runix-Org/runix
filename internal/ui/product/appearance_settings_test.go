package product

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/mappu/miqt/qt6/qml"
	"runix/internal/appearance"
	"runix/internal/datadb"
	"runix/internal/theme"
	"runix/internal/ui/appearanceview"
)

func installAppearanceTest(t *testing.T, engine *qml.QQmlApplicationEngine) (*appearanceview.Adapter, error) {
	t.Helper()
	root := t.TempDir()
	home := filepath.Join(root, "home")
	t.Setenv("HOME", home)
	dataHome, stateHome := filepath.Join(root, "data"), filepath.Join(root, "state")
	t.Setenv("XDG_DATA_HOME", dataHome)
	t.Setenv("XDG_STATE_HOME", stateHome)
	env := appearance.Environment{DataHome: dataHome, StateHome: stateHome, Home: home}
	data, err := datadb.Open(context.Background(), datadb.Environment{DataHome: env.DataHome, Home: env.Home})
	if err != nil {
		return nil, err
	}
	catalog, err := theme.Bundled()
	if err != nil {
		_ = data.Close(context.Background())
		return nil, err
	}
	adapter, err := appearanceview.Install(engine, env, catalog, data)
	if err != nil {
		_ = data.Close(context.Background())
		return nil, err
	}
	t.Cleanup(func() { _ = data.Close(context.Background()) })
	return adapter, nil
}

func (s *settingsWindowSuite) TestContrastWarningTracksUnresolvedCorrection() {
	s.runSettingsWindow(contrastWarningDriver)
}

func (s *settingsWindowSuite) TestThemeDraftIsolatedUntilSaveAndDiscardedOnExit() {
	s.runSettingsWindow(themeDraftDriver)
}

const contrastWarningDriver = `
    Timer {
        interval: 20
        running: true
        repeat: true
        property int stage: 0
        property int ticks: 0
        property var panel: null
        property var contrastRow: null
        property string selectedID: ""
        function fail(message) {
            console.error("Contrast warning regression at stage " + stage + ": " + message)
            Qt.exit(80 + stage)
        }
        function saveCorrection(enabled) {
            panel.updateDraft({mode: "dark", dark_id: selectedID, improve_contrast: enabled})
            return panel.editorPreferences.improve_contrast === enabled
        }
        onTriggered: {
            if (++ticks > 400) { fail("timed out"); return }
            switch (stage) {
            case 0:
                if (!window.shortcutStartupResolved || window.searchInfo.loading || !window.visible) return
                if (!window.requestSettingsRoute("appearance#improve-contrast")) { fail("route rejected"); return }
                stage++
                break
            case 1:
                panel = window.settingsWindow.currentPanel
                if (!panel || !panel.contrastControl) return
                contrastRow = panel.contrastControl
                while (contrastRow && !(contrastRow.anchorId === "improve-contrast"
                        && contrastRow.status !== undefined)) contrastRow = contrastRow.parent
                if (!contrastRow) { fail("contrast row unavailable"); return }
                if (contrastRow.status.length) { fail("warning shown with correction off"); return }
                stage++
                break
            case 2:
                if (activeAppearance.mutationBusy) return
                const fixture = activeAppearance.darkThemes.find(value => value.id === "user/nested/contrast.json")
                if (!fixture) { fail("user theme file was not loaded"); return }
                selectedID = fixture.id
                if (!saveCorrection(false)) { fail("theme selection rejected"); return }
                stage++
                break
            case 3:
                if (panel.editorAppearance.activeID !== selectedID) return
                if (!panel.editorAppearance.diagnostics.some(value => value.diagnostic.target > 0
                        && !value.diagnostic.passing)) { fail("fixture has no contrast failure"); return }
                if (contrastRow.status.length) { fail("uncorrected theme shows correction warning"); return }
                if (!saveCorrection(true)) { fail("correction rejected"); return }
                stage++
                break
            case 4:
                if (!panel.editorPreferences.improve_contrast) return
                if (!panel.editorAppearance.diagnostics.some(value => value.diagnostic.target > 0
                        && !value.diagnostic.passing)) { fail("fixture no longer has unresolved contrast"); return }
                if (!contrastRow.status.length) { fail("unresolved correction has no warning"); return }
                if (!saveCorrection(false)) { fail("correction disable rejected"); return }
                stage++
                break
            case 5:
                if (panel.editorPreferences.improve_contrast) return
                if (contrastRow.status.length) { fail("warning remained after disabling correction"); return }
                panel.updateDraft({background_mode: "desktop"})
                stage++
                break
            case 6:
                if (!contrastRow.status.length) { fail("desktop has no readability guidance"); return }
                panel.backgroundControl.checked = true
                panel.backgroundControl.toggled()
                stage++
                break
            case 7:
                const helper = window.settingsWindow.find("settings-contrast-description",
                    window.settingsWindow.contentItem)
                if (!helper || !helper.visible || helper.height <= 0 || !helper.text.length) {
                    fail("contrast explanation disappeared with simulated background"); return
                }
                if (contrastRow.status.length) { fail("desktop warning remained in simulated mode"); return }
                Qt.quit()
                break
            }
        }
    }
}
`

const themeDraftDriver = `
    Timer {
        interval: 20
        running: true
        repeat: true
        property int stage: -3
        property int ticks: 0
        property var settings: null
        property var panel: null
        property string committed: ""
        property string background: ""
        property string targetMode: ""
        property string savedPreferences: ""
        function fail(message) {
            console.error("Theme draft regression at stage " + stage + ": " + message)
            Qt.exit(90 + stage)
        }
        function globallyUnchanged() {
            return JSON.stringify(activeAppearance.preferences) === committed
                && activeAppearance.surfaces.b0.toString() === background
                && runixControlStyle.popup.toString() === activeAppearance.surfaces.b1.toString()
        }
        onTriggered: {
            if (++ticks > 400) { fail("timed out"); return }
            switch (stage) {
            case -3:
                if (!window.shortcutStartupResolved || window.searchInfo.loading || !window.visible) return
                if (!window.requestSettingsRoute("appearance#background-transparency")) {
                    fail("transparency route rejected"); return
                }
                settings = window.settingsWindow
                stage++
                break
            case -2:
                panel = settings.currentPanel
                if (!panel || !panel.transparencyControl || !panel.transparencyControl.activeFocus) return
                panel.transparencyControl.value = 35
                panel.transparencyControl.moved()
                if (panel.transparencyControl.value !== 35) {
                    fail("save start restored the previous transparency"); return
                }
                stage++
                break
            case -1:
                if (activeAppearance.mutationBusy || activeAppearance.preferences.background_opacity !== 65) return
                if (panel.editorOpen || panel.dirty || settings.currentScreen.type !== "settings"
                        || panel.transparencyOperation !== 0 || panel.transparencyControl.value !== 35) {
                    fail("transparency did not apply independently on the main page"); return
                }
                stage++
                break
            case 0:
                if (!window.shortcutStartupResolved || window.searchInfo.loading || !window.visible) return
                if (!window.requestSettingsRoute("appearance")) { fail("root route rejected"); return }
                settings = window.settingsWindow
                if (!settings.requestNavigation({action: "route", route: {
                        page: "appearance", object: "themes", anchor: "background-mode"}})) {
                    fail("chooser route rejected"); return
                }
                stage++
                break
            case 1:
                panel = settings.currentPanel
                if (!panel || !panel.editorOpen || !panel.modeControl || !panel.backgroundControl
                        || !panel.transparencyControl) return
                if (settings.highlightedAnchor !== "background-mode" || !panel.backgroundControl.activeFocus) {
                    fail("background route did not reveal and focus its control"); return
                }
                if (panel.editorPreferences.background_mode !== "simulated") {
                    fail("background did not default simulated"); return
                }
                committed = JSON.stringify(activeAppearance.preferences)
                background = activeAppearance.surfaces.b0.toString()
                panel.backgroundControl.checked = false
                panel.backgroundControl.toggled()
                if (panel.editorPreferences.background_mode !== "desktop" || !panel.dirty || !globallyUnchanged()) {
                    fail("desktop transparency draft leaked into committed state"); return
                }
                panel.backgroundControl.checked = true
                panel.backgroundControl.toggled()
                if (panel.dirty || !globallyUnchanged()) {
                    fail("background draft did not revert"); return
                }
                panel.backgroundControl.checked = false
                panel.backgroundControl.toggled()
                if (panel.editorPreferences.background_mode !== "desktop"
                        || panel.editorPreferences.background_opacity !== 65
                        || !panel.dirty || !globallyUnchanged() || activeAppearance.rootOpacity !== 1) {
                    fail("desktop transparency draft leaked into committed state"); return
                }
                targetMode = activeAppearance.effectiveAppearance === "dark" ? "light" : "dark"
                panel.modeControl.activated(targetMode === "light" ? 1 : 2)
                stage++
                break
            case 2:
                if (panel.editorAppearance.effectiveAppearance !== targetMode) return
                if (!panel.dirty || !globallyUnchanged()
                        || panel.editorAppearance.surfaces.b0.toString() === background) {
                    fail("theme selection changed the application instead of only its preview"); return
                }
                if (panel.editorAppearance.rootOpacity !== 0.65 || window.background.opacity !== 1
                        || settings.background.opacity !== 1) { fail("preview changed live window opacity"); return }
                const previewRow = settings.find("settings-theme-preview-row", settings.contentItem)
                const plainPreviewRow = settings.find("settings-theme-preview-plain-row", settings.contentItem)
                if (!previewRow || previewRow.controlStyle === runixControlStyle
                        || !Qt.colorEqual(previewRow.controlStyle.text, panel.editorAppearance.foregrounds.primary)
                        || !Qt.colorEqual(previewRow.controlStyle.selectedRow, panel.editorAppearance.surfaces.selected)
                        || previewRow.badges.length !== 1 || previewRow.accessories.length !== 2
                        || !plainPreviewRow || plainPreviewRow.badges.length !== 0
                        || plainPreviewRow.accessories.length !== 1 || plainPreviewRow.markerText !== "") {
                    fail("local palette preview did not render the neutral row contract"); return
                }
                if (!settings.requestNavigation({action: "route", route: {page: "appearance", object: "problems"}})
                        || window.confirmationActive) {
                    fail("file problems discarded or blocked the draft"); return
                }
                stage++
                break
            case 3:
                if (settings.currentScreen.type !== "appearance-problems") return
                if (!settings.requestScreenExit(settings.currentScreen.id) || window.confirmationActive
                        || settings.currentScreen.type !== "appearance-themes" || !panel.dirty
                        || panel.editorPreferences.mode !== targetMode || !globallyUnchanged()) {
                    fail("return from problems lost the preview draft"); return
                }
                if (!settings.requestScreenExit(settings.currentScreen.id)) { fail("exit rejected"); return }
                stage++
                break
            case 4:
                if (!window.confirmationActive) return
                confirmationDialog.item.cancelControl.clicked()
                stage++
                break
            case 5:
                if (window.confirmationActive) return
                if (!panel.dirty || panel.editorPreferences.mode !== targetMode || !globallyUnchanged()) {
                    fail("Keep editing lost or applied the draft"); return
                }
                if (!panel.dispatchAction("settings-theme-save")) { fail("Save rejected"); return }
                stage++
                break
            case 6:
                if (activeAppearance.mutationBusy || settings.currentScreen.type !== "settings") return
                if (activeAppearance.preferences.mode !== targetMode
                        || activeAppearance.effectiveAppearance !== targetMode
                        || activeAppearance.surfaces.b0.toString() === background
                        || activeAppearance.preferences.background_mode !== "desktop"
                        || activeAppearance.rootOpacity !== 0.65 || window.background.opacity !== 0.65
                        || settings.background.opacity !== 0.65 || window.color.a !== 0 || settings.color.a !== 0
                        || runixControlStyle.popup.a !== 1) {
                    fail("Save did not apply the draft with opaque popups and transparent window backgrounds"); return
                }
                savedPreferences = JSON.stringify(activeAppearance.preferences)
                if (!settings.requestNavigation({action: "route", route: {page: "appearance", object: "themes"}})) {
                    fail("reopen rejected"); return
                }
                stage++
                break
            case 7:
                if (!panel.editorOpen) return
                panel.modeControl.activated(targetMode === "light" ? 2 : 1)
                panel.backgroundControl.checked = true
                panel.backgroundControl.toggled()
                if (!settings.requestScreenExit(settings.currentScreen.id)) { fail("dirty exit rejected"); return }
                stage++
                break
            case 8:
                if (!window.confirmationActive) return
                confirmationDialog.item.confirmControl.clicked()
                stage++
                break
            case 9:
                if (window.confirmationActive || settings.currentScreen.type !== "settings") return
                if (JSON.stringify(activeAppearance.preferences) !== savedPreferences) {
                    fail("Discard changed saved preferences"); return
                }
                settings.requestNavigation({action: "route", route: {page: "appearance", object: "themes"}})
                stage++
                break
            case 10:
                if (!panel.editorOpen) return
                if (panel.dirty || JSON.stringify(panel.editorPreferences) !== savedPreferences
                        || panel.editorAppearance.effectiveAppearance !== targetMode
                        || panel.editorPreferences.background_opacity !== 65 || activeAppearance.rootOpacity !== 0.65) {
                    fail("reopening restored an unsaved draft"); return
                }
                Qt.quit()
                break
            }
        }
    }
}
`
