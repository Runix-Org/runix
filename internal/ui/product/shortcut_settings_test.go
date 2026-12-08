package product

import (
	"runtime"
	"testing"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/qml"
	"github.com/stretchr/testify/suite"
	"runix/internal/ui/shared"
)

type shortcutSettingsSuite struct{ suite.Suite }

func TestShortcutSettingsSuite(t *testing.T) { suite.Run(t, new(shortcutSettingsSuite)) }

func (s *shortcutSettingsSuite) TestVisibleRecordTargetAndReopening() {
	s.runShortcutSettings(shortcutSettingsDriver)
}

func (s *shortcutSettingsSuite) TestChosenShortcutAndCapabilityDrivenFeedback() {
	s.runShortcutSettings(shortcutCapabilityDriver)
}

func (s *shortcutSettingsSuite) TestEmbeddedWheelScrollsParent() {
	s.runShortcutSettings(shortcutWheelDriver)
}

func (s *shortcutSettingsSuite) runShortcutSettings(driver string) {
	if runQtTestSubprocess(s.T()) {
		return
	}
	s.T().Setenv("XDG_CONFIG_HOME", s.T().TempDir())
	s.T().Setenv("QT_QUICK_BACKEND", "software")
	s.T().Setenv("QT_QUICK_CONTROLS_STYLE", "Basic")
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	app := qt.NewQApplication([]string{"shortcut-settings-test", "-platform", "offscreen"})
	defer app.Delete()
	engine := qml.NewQQmlApplicationEngine()
	appearance, err := installAppearanceTest(s.T(), engine)
	s.Require().NoError(err)
	defer appearance.Delete()
	defer engine.Delete()
	s.Require().NoError(shared.Install(engine))
	component := qml.NewQQmlComponent2(engine.QQmlEngine)
	component.SetParent(engine.QObject)
	url := qt.NewQUrl3("qrc:/runix/product/ShortcutSettings.qml")
	defer url.Delete()
	component.SetData(shortcutSettingsDocument, url)
	s.Require().True(component.IsReady(), component.ErrorString())
	engine.RootContext().SetContextProperty("recorderSettingsComponent", component.QObject)
	engine.LoadData([]byte(driver))
	s.Require().Len(engine.RootObjects(), 1)
	s.Equal(0, qt.QApplication_Exec())
	s.Equal("ok", engine.RootObjects()[0].Property("outcome").ToString())
}

const shortcutSettingsDriver = `import QtQuick
import QtQuick.Controls
ApplicationWindow {
    id: window
    visible: true
    width: 720
    height: 600
    property string outcome: "pending"
    property int stage: 0
    property int cancellations: 0
    Item { id: otherFocus; width: 20; height: 20; x: 690; focus: true }
    Loader {
        id: panel
        width: 660
        height: 500
        sourceComponent: recorderSettingsComponent
        onLoaded: {
            item.info = {available: true, state: "active", saved_label: "Ctrl + Alt + Shift + K",
                capabilities: {Ownership: 1, Keyboard: true}}
            item.requested.connect(function(action) {
                if (action === "cancel") {
                    window.cancellations++
                    item.info = Object.assign({}, item.info, {recording: false, busy: false})
                }
            })
        }
    }
    function finish(message) { outcome = message; Qt.quit() }
    Timer {
        interval: 60
        running: true
        repeat: true
        onTriggered: {
            if (!panel.item || !panel.item.recorder) return
            const page = panel.item
            const control = page.actionFocusControl
            const view = page.contentItem
            switch (window.stage++) {
            case 0:
                const position = control.mapToItem(view.contentItem, 0, 0)
                panel.height = position.y + control.height + 24
                break
            case 1:
                if (view.contentHeight <= view.height) {
                    window.finish("fixture must have content below the visible Record button"); return
                }
                const before = control.mapToItem(window.contentItem, 0, 0).y
                page.reveal(control)
                if (Math.abs(control.mapToItem(window.contentItem, 0, 0).y - before) > 0.1) {
                    window.finish("focusing an already visible Record button moved the click target"); return
                }
                page.info = Object.assign({}, page.info, {recording: true, busy: false,
                    recorder_phase: "waiting"})
                break
            case 2:
                if (!page.recorder.visible) { window.finish("recorder did not open"); return }
                otherFocus.forceActiveFocus()
                break
            case 3:
                if (page.recorder.visible || window.cancellations !== 1) {
                    window.finish("losing recorder focus did not cancel once"); return
                }
                page.info = Object.assign({}, page.info, {busy: true})
                page.info = Object.assign({}, page.info, {busy: false})
                break
            case 4:
                page.info = Object.assign({}, page.info, {recording: true, busy: true})
                page.info = Object.assign({}, page.info, {busy: false})
                break
            case 5:
                if (!page.recorder.visible || window.cancellations !== 1) {
                    window.finish("reopened recorder lost focus to the old invoking control"); return
                }
                page.info = Object.assign({}, page.info, {recording: false, busy: false})
                break
            case 6:
                if (page.recorder.visible || window.cancellations !== 1) {
                    window.finish("owner-driven close repeated cancellation"); return
                }
                control.forceActiveFocus(Qt.TabFocusReason)
                panel.height = 240
                break
            case 7:
                const focused = control.mapToItem(view, 0, 0)
                if (!control.activeFocus || focused.y < 8 || focused.y + control.height > view.height - 8) {
                    window.finish("resizing hid the focused Record button or clipped its focus outline"); return
                }
                window.finish("ok")
                break
            }
        }
    }
}`
