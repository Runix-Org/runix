package product

import (
	"runtime"
	"testing"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/qml"
	"github.com/stretchr/testify/suite"
	"runix/internal/ui/shared"
)

type calculatorSettingsSuite struct{ suite.Suite }

func TestCalculatorSettingsSuite(t *testing.T) { suite.Run(t, new(calculatorSettingsSuite)) }

func (s *calculatorSettingsSuite) TestCommittedPolicySurvivesUnavailablePendingAndFailure() {
	if runQtTestSubprocess(s.T()) {
		return
	}
	s.T().Setenv("XDG_CONFIG_HOME", s.T().TempDir())
	s.T().Setenv("QT_QUICK_BACKEND", "software")
	s.T().Setenv("QT_QUICK_CONTROLS_STYLE", "Basic")
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	app := qt.NewQApplication([]string{"calculator-settings-test", "-platform", "offscreen"})
	defer app.Delete()
	engine := qml.NewQQmlApplicationEngine()
	appearance, err := installAppearanceTest(s.T(), engine)
	s.Require().NoError(err)
	defer appearance.Delete()
	defer engine.Delete()
	s.Require().NoError(shared.Install(engine))
	component := qml.NewQQmlComponent2(engine.QQmlEngine)
	component.SetParent(engine.QObject)
	url := qt.NewQUrl3("qrc:/runix/product/CalculatorSettings.qml")
	defer url.Delete()
	component.SetData(calculatorSettingsDocument, url)
	s.Require().True(component.IsReady(), component.ErrorString())
	infoComponent := qml.NewQQmlComponent2(engine.QQmlEngine)
	infoComponent.SetParent(engine.QObject)
	infoURL := qt.NewQUrl3("qrc:/runix/product/CalculatorInformation.qml")
	defer infoURL.Delete()
	infoComponent.SetData(calculatorInformationDocument, infoURL)
	s.Require().True(infoComponent.IsReady(), infoComponent.ErrorString())
	engine.RootContext().SetContextProperty("calculatorInformationComponent", infoComponent.QObject)
	engine.RootContext().SetContextProperty("calculatorSettingsComponent", component.QObject)
	engine.LoadData([]byte(calculatorSettingsDriver))
	s.Require().Len(engine.RootObjects(), 1)
	window := engine.RootObjects()[0]
	s.Equal(0, qt.QApplication_Exec())
	s.Equal("ok", window.Property("outcome").ToString())
}

const calculatorSettingsDriver = `import QtQuick
import QtQuick.Controls
ApplicationWindow {
    id: window
    width: 420; height: 480; visible: true
    property string outcome: "incomplete"
    property int requests: 0
    property var lastInterval: -1
    property var panel: null
    property var information: null
    property int informationRequests: 0
    property string informationAction: ""
    function find(name, parent) {
        if (parent.objectName === name) return parent.item || parent
        for (const child of parent.children || []) {
            const found = find(name, child)
            if (found) return found
        }
        return null
    }
    function snapshot(changes) {
        return Object.assign({revision: 1, busy: false, probing: false, saving: false, available: false,
            policy_ready: true, status: "Calculator not available", guidance: "Check the runtime.",
            path: "", version: "Runtime version: unknown.", interval: 0, refresh_busy: false,
            error: "", sources: [{index: 1, label: "ECB", quote: "unknown", checked: "unknown",
                available: "2026-11-30 12:00 UTC", pending: false, error: ""}]}, changes)
    }
    Component.onCompleted: {
        panel = calculatorSettingsComponent.createObject(contentItem, {width: width, height: height})
        panel.request.connect(function(action, interval) { requests++; lastInterval = interval })
        panel.calculatorInfo = snapshot({})
    }
    Timer {
        interval: 20; running: true; repeat: true
        property int stage: 0
        function fail(message) { console.error(message); Qt.exit(1) }
        onTriggered: {
            if (!panel) return
            const interval = find("settings-calculator-interval", panel)
            if (!interval) return
            const refresh = find("settings-calculator-refresh", panel)
            if (!refresh) return
            switch (stage++) {
            case 0:
                if (!interval.enabled || interval.displayText !== "Off" || refresh.enabled || requests !== 0) {
                    fail("Unavailable runtime hid committed policy or rendering executed work"); return
                }
                interval.activated(3)
                if (requests !== 1 || lastInterval !== 21600000000000 || interval.displayText !== "Off") {
                    fail("Interval intent changed the displayed committed value"); return
                }
                panel.calculatorInfo = snapshot({busy: true, saving: true})
                break
            case 1:
                if (interval.enabled || interval.displayText !== "Off" || requests !== 1) {
                    fail("Pending save lost committed Off or repeated work"); return
                }
                panel.calculatorInfo = snapshot({error: "Could not save update policy."})
                break
            case 2:
                if (!interval.enabled || interval.displayText !== "Off" || requests !== 1) {
                    fail("Failed save lost committed policy"); return
                }
                panel.calculatorInfo = snapshot({available: true, interval: 21600000000000})
                break
            case 3:
                if (interval.displayText !== "Every 6 hours" || !refresh.enabled || requests !== 1) {
                    fail("Confirmed policy did not reach the control"); return
                }
                interval.forceActiveFocus(Qt.TabFocusReason)
                panel.calculatorInfo = snapshot({available: true, interval: 21600000000000, revision: 2,
                    rates_status: "Last update: today"})
                break
            case 4:
                if (!interval.activeFocus || requests !== 1) {
                    fail("Snapshot refresh lost editor focus or executed work"); return
                }
                panel.calculatorInfo = snapshot({available: true, refresh_busy: true,
                    rates_status: "Updating exchange rates…"})
                if (refresh.enabled || panel.ratesStatus !== "Last update: today") {
                    fail("Short update replaced the last result or allowed another refresh"); return
                }
                panel.calculatorInfo = snapshot({available: true})
                break
            case 5:
                if (!refresh.enabled || interval.displayText !== "Off") {
                    fail("Manual refresh depends on automatic policy"); return
                }
                refresh.clicked()
                if (requests !== 2 || lastInterval !== 0) { fail("Manual refresh changed policy"); return }
                information = calculatorInformationComponent.createObject(contentItem,
                    {width: width, height: height, mode: "sources",
                     calculatorInfo: {revision: 1, interval: 0, diagnostics: "Engine diagnostic fixture.",
                        sources: [{index: 1, label: "ECB", quote: "2026-12-09", checked: "today",
                            available: "2026-12-09", status: "Available", attempted: true,
                            pending: false, error: ""}]}})
                information.request.connect(function(action, interval) {
                    informationRequests++; informationAction = action
                })
                break
            case 6:
                const table = find("settings-calculator-sources-table", information)
                const header = find("settings-calculator-sources-header", information)
                const source = find("settings-calculator-source-row", information)
                if (!table || !header || !source || source.height <= 0 || header.height <= 0
                        || table.height < source.height + header.height
                        || table.width > information.width || table.y < 0) {
                    fail("Rate table is missing, collapsed or outside its viewport"); return
                }
                information.mode = "diagnostics"
                break
            case 7:
                const probe = find("settings-calculator-information-probe", information)
                if (!probe || informationRequests !== 0) {
                    fail("Diagnostics page did not render without probing"); return
                }
                probe.clicked()
                if (informationRequests !== 1 || informationAction !== "probe") {
                    fail("Diagnostics Check again did not request a probe"); return
                }
                outcome = "ok"
                Qt.quit()
            }
        }
    }
    Timer { interval: 3000; running: true; onTriggered: { console.error("Calculator rows timed out"); Qt.exit(2) } }
}`
