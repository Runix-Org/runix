package shared_test

import (
	"runtime"
	"testing"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/qml"
	"github.com/stretchr/testify/suite"
	"runix/internal/ui/shared"
	"runix/internal/uitest"
)

type CollectionSuite struct{ suite.Suite }

func TestCollectionSuite(t *testing.T) { suite.Run(t, new(CollectionSuite)) }

func (s *CollectionSuite) TestOptionalContentsClearOnReuse() {
	if runQtTestSubprocess(s.T()) {
		return
	}
	s.T().Setenv("XDG_CONFIG_HOME", s.T().TempDir())
	s.T().Setenv("QT_QUICK_BACKEND", "software")
	s.T().Setenv("QT_QUICK_CONTROLS_STYLE", "Basic")
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	app := qt.NewQApplication([]string{"collection-test", "-platform", "offscreen"})
	defer app.Delete()
	engine := qml.NewQQmlApplicationEngine()
	appearance, err := uitest.InstallAppearance(s.T(), engine)
	s.Require().NoError(err)
	defer appearance.Delete()
	defer engine.Delete()
	s.Require().NoError(shared.Install(engine))
	engine.LoadData2([]byte(`import QtQuick

Item {
    id: root
    width: 520
    height: 130
    property string outcome: "pending"
    property var list: null
    Loader {
        id: collection
        anchors.fill: parent
        sourceComponent: runixCollectionListComponent
        onLoaded: {
            root.list = item
            item.sourceModel = [{key: "with-options", title: "Optional row",
                markerText: "Unread", badges: [{text: "Alias", accessibleText: "Alias: sample"}],
                accessories: [{kind: "text", text: "Source", accessibleText: "Source name"},
                    {kind: "keycaps", text: "Enter", accessibleText: "Current Primary binding"}]}]
            item.rowKeys = ["with-options"]
            item.selectedKey = "with-options"
            item.inputAllowed = false
            item.mapRow = function(value) { return value.modelData }
        }
    }
    Timer {
        interval: 30
        repeat: true
        running: true
        property int step: 0
        onTriggered: {
            if (!root.list || !root.list.view.itemAtIndex(0)) return
            root.list.view.forceLayout()
            const first = root.list.view.itemAtIndex(0)
            if (step === 0) {
                const row = first.rowPresentation
                if (!row || row.markerText !== "Unread" || row.badges.length !== 1
                        || row.accessories.length !== 2 || row.accessories[1].kind !== "keycaps"
                        || !row.accessibleDescription.includes("Current Primary binding")) {
                    root.outcome = "optional content missing"
                    Qt.quit()
                    return
                }
                root.list.sourceModel = [{key: "without-options", title: "Plain row"}]
                root.list.rowKeys = ["without-options"]
                root.list.selectedKey = "without-options"
                root.list.validityToken = "replacement"
                step = 1
                return
            }
            const row = root.list.view.itemAtIndex(0).rowPresentation
            if (!row || row.markerText !== "" || row.badges.length !== 0 || row.accessories.length !== 0
                    || row.accessibleDescription !== "") {
                root.outcome = "reused optional content remained"
                Qt.quit()
                return
            }
            root.outcome = "ok"
            Qt.quit()
        }
    }
}`), qt.NewQUrl3("qrc:/runix/shared/CollectionSuite.qml"))
	s.Require().Len(engine.RootObjects(), 1)
	s.Equal(0, qt.QApplication_Exec())
	s.Equal("ok", engine.RootObjects()[0].Property("outcome").ToString())
}

func (s *CollectionSuite) runScenario(source string) {
	if runQtTestSubprocess(s.T()) {
		return
	}
	s.T().Setenv("XDG_CONFIG_HOME", s.T().TempDir())
	s.T().Setenv("QT_QUICK_BACKEND", "software")
	s.T().Setenv("QT_QUICK_CONTROLS_STYLE", "Basic")
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	app := qt.NewQApplication([]string{"collection-regression", "-platform", "offscreen"})
	defer app.Delete()
	engine := qml.NewQQmlApplicationEngine()
	appearance, err := uitest.InstallAppearance(s.T(), engine)
	s.Require().NoError(err)
	defer appearance.Delete()
	defer engine.Delete()
	s.Require().NoError(shared.Install(engine))
	engine.LoadData2([]byte(source), qt.NewQUrl3("qrc:/runix/shared/CollectionRegression.qml"))
	s.Require().Len(engine.RootObjects(), 1)
	s.Equal(0, qt.QApplication_Exec())
	s.Equal("ok", engine.RootObjects()[0].Property("outcome").ToString())
}

func (s *CollectionSuite) TestGeometryAndNativeQueryBinding() {
	s.runScenario(`import QtQuick
import QtQuick.Controls
ApplicationWindow {
    id: window
    visible: true
    width: 360
    height: 210
    property string outcome: "pending"
    property string queryText: "initial"
    property string edited: ""
    property int moves: 0
    property int primaries: 0
    function fail(message) { outcome = message; Qt.quit() }
    Loader {
        id: query
        width: parent.width
        sourceComponent: runixCollectionQueryComponent
        onLoaded: {
            item.text = Qt.binding(() => window.queryText)
            item.queryEdited.connect(text => window.edited = text)
            item.moveRequested.connect(delta => window.moves += delta)
            item.primaryRequested.connect(() => window.primaries++)
        }
    }
    Loader {
        id: collection
        y: 40
        width: parent.width
        height: 160
        sourceComponent: runixCollectionListComponent
        onLoaded: {
            item.sourceModel = [
                {key: "long", title: "Authoritative title that must keep its priority under width pressure",
                    secondaryText: "12/6/2026 10:00", markerText: "Unread", iconTone: "warning",
                    badges: [{text: "An exceptionally long alias badge"}],
                    accessories: [{kind: "text", text: "18446744073709551615 repeats"},
                        {kind: "text", text: "An exceptionally long source/component name"},
                        {kind: "icon", name: "pin"}]},
                {key: "plain", title: "Plain <& title"},
                {key: "keys", title: "Keys", accessories: [{kind: "keycaps",
                    text: "Ctrl + Alt + Shift + Super + Return", accessibleText: "Complete combination"}]}]
            item.rowKeys = ["long", "plain", "keys"]
            item.mapRow = source => source.modelData
            item.keyRouter = (event, editor) => query.item.routeKey(event, editor)
        }
    }
    Timer {
        interval: 20
        running: true
        repeat: true
        property int ticks: 0
        property int stage: 0
        onTriggered: {
            if (++ticks > 100) { window.fail("geometry/query timed out"); return }
            if (!collection.item || !query.item) return
            collection.item.view.forceLayout()
            const first = collection.item.view.itemAtIndex(0)
            const plain = collection.item.view.itemAtIndex(1)
            const keys = collection.item.view.itemAtIndex(2)
            if (!first || !plain || !keys || !first.rowPresentation) return
            if (stage === 0) {
                const row = first.rowPresentation.inspect()
                const blank = plain.rowPresentation.inspect()
                const shortcut = keys.rowPresentation.inspect()
                if (row.badge.width > (row.badge.region_width - runixControlStyle.resultTextSpacing) / 3 + 0.1
                        || row.title_width < row.badge.region_width * 0.60 || row.secondary_width > 0.1
                        || row.accessory_width > row.accessory_budget + 0.1
                        || row.accessories.some(value => value.width < 0` +
		` || value.x + value.width > row.accessory_width + 0.1)
                        || !row.accessories[2].visible || row.accessories[2].width < 16
                        || plain.rowPresentation.renderedTitle !== "Plain <& title"
                        || blank.accessory_width !== 0 || blank.badge.width !== 0
                        || shortcut.accessory_width !== 0 || shortcut.accessories[0].visible
                        || !keys.rowPresentation.accessibleDescription.includes("Complete combination")) {
                    window.fail("bounded title/accessory/keycap geometry failed"); return
                }
                query.item.editor.forceActiveFocus()
                const events = Qt.createQmlObject('import QtTest; TestEvent {}', window.contentItem)
                query.item.editor.selectAll()
                events.keyClick(Qt.Key_X, Qt.NoModifier, 0)
                events.keyClick(Qt.Key_Down, Qt.NoModifier, 0)
                events.keyClick(Qt.Key_Down, Qt.ControlModifier, 0)
                events.keyClick(Qt.Key_Return, Qt.NoModifier, 0)
                events.destroy()
                const repeated = {key: Qt.Key_Return, modifiers: Qt.NoModifier, isAutoRepeat: true, accepted: false}
                query.item.routeKey(repeated, query.item.editor)
                const composing = {key: Qt.Key_Down, modifiers: Qt.NoModifier, isAutoRepeat: false, accepted: false}
                query.item.routeKey(composing, {inputMethodComposing: true})
                if (window.edited !== "x" || window.moves !== 1 || window.primaries !== 1
                        || !query.item.editor.activeFocus || composing.accepted || repeated.accepted) {
                    window.fail("native editor routing or IME/repeat guards failed"); return
                }
                window.queryText = "replacement"
                stage++
                return
            }
            if (query.item.editor.text !== "replacement" || !query.item.editor.activeFocus) {
                window.fail("native editing destroyed the owner's query binding"); return
            }
            window.outcome = "ok"
            Qt.quit()
        }
    }
}`)
}

func (s *CollectionSuite) TestCapturedPointerRejectsReplacedRowsAndContext() {
	s.runScenario(`import QtQuick
import QtQuick.Controls
ApplicationWindow {
    id: window
    visible: true
    width: 360
    height: 180
    property string outcome: "pending"
    property int activations: 0
    property string activatedKey: ""
    property var events: null
    function fail(message) { outcome = message; Qt.quit() }
    Loader {
        id: collection
        anchors.fill: parent
        sourceComponent: runixCollectionListComponent
        onLoaded: {
            item.sourceModel = [{key: "first", title: "First"}, {key: "second", title: "Second"}]
            item.rowKeys = ["first", "second"]
            item.selectedKey = "first"
            item.validityToken = "initial"
            item.mapRow = source => source.modelData
            item.captureTarget = key => ({key: key})
            item.activateTarget = captured => {
                window.activations++
                window.activatedKey = captured.key
                item.selectedKey = captured.key
                return true
            }
        }
    }
    Timer {
        interval: 20
        running: true
        repeat: true
        property int ticks: 0
        property int stage: 0
        onTriggered: {
            if (++ticks > 100) { window.fail("pointer scenario timed out"); return }
            if (!collection.item) return
            const list = collection.item
            list.view.forceLayout()
            const first = list.view.itemAtIndex(0), second = list.view.itemAtIndex(1)
            if (!first || !second) return
            if (!window.events) window.events = Qt.createQmlObject('import QtTest; TestEvent {}', window.contentItem)
            const events = window.events
            if (stage === 0) {
                events.mousePress(second, 100, second.height / 2, Qt.LeftButton, Qt.NoModifier, 0)
                events.mouseRelease(second, 100, second.height / 2, Qt.LeftButton, Qt.NoModifier, 0)
                if (window.activations !== 1 || window.activatedKey !== "second") {
                    window.fail("single click did not activate the exact unselected key once"); return
                }
                events.mouseDoubleClick(second, 100, second.height / 2, Qt.LeftButton, Qt.NoModifier, 0)
                events.mouseRelease(second, 100, second.height / 2, Qt.LeftButton, Qt.NoModifier, 0)
                if (window.activations !== 1) { window.fail("double-click repeated activation"); return }
                events.mousePress(first, 100, first.height / 2, Qt.LeftButton, Qt.NoModifier, 0)
                list.validityToken = "changed"
                list.validityToken = "initial"
                events.mouseRelease(first, 100, first.height / 2, Qt.LeftButton, Qt.NoModifier, 0)
                if (window.activations !== 1) { window.fail("restored token revived a stale press"); return }
                events.mousePress(first, 100, first.height / 2, Qt.LeftButton, Qt.NoModifier, 0)
                list.sourceModel = [{key: "replacement", title: "Replacement"}, {key: "second", title: "Second"}]
                list.rowKeys = ["replacement", "second"]
                stage++
                return
            }
            events.mouseRelease(first, 100, first.height / 2, Qt.LeftButton, Qt.NoModifier, 0)
            if (window.activations !== 1) { window.fail("rebound delegate activated its new occupant"); return }
            list.view.contentY = 5
            const anchor = list.captureViewport()
            list.sourceModel = [{key: "survivor", title: "Survivor"}]
            list.rowKeys = ["survivor"]
            list.view.forceLayout()
            list.viewportAnchor = anchor
            list.restoreViewport()
            if (!Number.isFinite(list.view.contentY) || list.view.contentY !== list.view.originY) {
                window.fail("removed anchor did not clamp to the nearest surviving row"); return
            }
            window.outcome = "ok"
            Qt.quit()
        }
    }
}`)
}

func (s *CollectionSuite) TestReservedAccessoriesKeepAliasGeometryAndWholeChordMetadata() {
	s.runScenario(`import QtQuick
import QtQuick.Controls
ApplicationWindow {
    id: window
    visible: true
    width: 520
    height: 100
    property string outcome: "pending"
    function fail(message) { outcome = message; Qt.quit() }
    Loader {
        id: row
        width: parent.width
        height: 44
        sourceComponent: runixCollectionRowComponent
        onLoaded: {
            item.title = "An exceptionally long authoritative application title"
            item.secondaryText = "Supporting text yields first"
            item.badges = [{text: "long alias", accessibleText: "Alias: long alias"}]
            item.reserveAccessorySpace = true
            item.accessories = [{kind: "icon", name: "pin", accessibleText: "Pinned to Favorites"},
                {kind: "text", text: "Application", accessibleText: "Application"}]
        }
    }
    Timer {
        interval: 20; running: true; repeat: true
        property int stage: 0
        property var geometry: null
        onTriggered: {
            if (!row.item) return
            const info = row.item.inspect()
            if (stage === 0) {
                geometry = [info.title_width, info.badge.x, info.badge.width, info.badge.region_width]
                row.item.accessories = [{kind: "icon", name: "pin", accessibleText: "Pinned to Favorites"},
                    {kind: "keycaps", text: "Ctrl + Alt + Shift + Super + Return",
                        accessibleText: "Application, Ctrl + Alt + Shift + Super + Return"}]
                stage++; return
            }
            if (info.title_width !== geometry[0] || info.badge.x !== geometry[1]
                    || info.badge.width !== geometry[2] || info.badge.region_width !== geometry[3]
                    || info.secondary_width > 0 || info.accessory_width > info.accessory_budget + 0.1
                    || info.accessories[1].visible || !info.accessories[0].visible
                    || !row.item.accessibleDescription.includes("Application, Ctrl + Alt + Shift + Super + Return")
                    || !row.item.accessibleDescription.includes("Alias: long alias")) {
                fail("reserved alias geometry, overflow or whole-combination metadata failed"); return
            }
            outcome = "ok"
            Qt.quit()
        }
    }
}`)
}

func (s *CollectionSuite) TestOverflowTooltipPreservesSelectionAndClickActivation() {
	s.runScenario(`import QtQuick
import QtQuick.Controls
ApplicationWindow {
    id: window
    visible: true
    width: 520
    height: 160
    property string outcome: "pending"
    property int activations: 0
    property var events: null
    readonly property string chord: "Application, Ctrl + Alt + Shift + Super + Return"
    function fail(message) { outcome = message; Qt.quit() }
    function tooltipVisible(item) {
        if (!item || !item.visible) return false
        if (item.text === chord) return true
        for (const child of item.children || []) if (tooltipVisible(child)) return true
        return false
    }
    Loader {
        id: collection
        anchors.fill: parent
        sourceComponent: runixCollectionListComponent
        onLoaded: {
            item.sourceModel = [{key: "first", title: "First"}, {key: "second", title: "Second"}]
            item.rowKeys = ["first", "second"]
            item.selectedKey = "first"
            item.mapRow = source => ({key: source.modelData.key, title: source.modelData.title,
                reserveAccessorySpace: true, accessories: [{kind: "keycaps",
                    text: "Ctrl + Alt + Shift + Super + Return", accessibleText: window.chord}]})
            item.captureTarget = key => ({key: key})
            item.activateTarget = captured => {
                window.activations++
                item.selectedKey = captured.key
                return true
            }
        }
    }
    Timer {
        interval: 20; running: true; repeat: true
        property int stage: 0
        property int ticks: 0
        onTriggered: {
            if (++ticks > 100) { fail("overflow hover scenario timed out at stage " + stage); return }
            if (!collection.item) return
            const list = collection.item
            list.view.forceLayout()
            const second = list.view.itemAtIndex(1)
            if (!second) return
            if (!window.events) window.events = Qt.createQmlObject('import QtTest; TestEvent {}', window.contentItem)
            if (stage === 0) {
                window.events.mouseMove(second, second.width - 32, second.height / 2, 0, Qt.NoButton, Qt.NoModifier)
                stage++; return
            }
            if (stage === 1) {
                if (!tooltipVisible(window.Overlay.overlay)) return
                if (list.selectedKey !== "first" || window.activations !== 0) {
                    fail("overflow hover selected or activated the row"); return
                }
                window.events.mousePress(second, second.width - 32, second.height / 2, Qt.LeftButton, Qt.NoModifier, 0)
                window.events.mouseRelease(second, second.width - 32, second.height / 2,
                    Qt.LeftButton, Qt.NoModifier, 0)
                if (list.selectedKey !== "second" || window.activations !== 1) {
                    fail("tooltip hover intercepted row activation"); return
                }
                list.mapRow = source => ({key: source.modelData.key, title: source.modelData.title,
                    reserveAccessorySpace: true, accessories: [{kind: "text", text: "Application"}]})
                stage++; return
            }
            if (tooltipVisible(window.Overlay.overlay)) return
            outcome = "ok"
            Qt.quit()
        }
    }
}`)
}
