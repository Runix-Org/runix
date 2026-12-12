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

type ControlsSuite struct{ suite.Suite }

func TestControlsSuite(t *testing.T) { suite.Run(t, new(ControlsSuite)) }

func (s *ControlsSuite) TestPopupAndActionPanelFocusAndDispatch() {
	if runQtTestSubprocess(s.T()) {
		return
	}
	s.T().Setenv("XDG_CONFIG_HOME", s.T().TempDir())
	s.T().Setenv("QT_QUICK_BACKEND", "software")
	s.T().Setenv("QT_QUICK_CONTROLS_STYLE", "Basic")
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	app := qt.NewQApplication([]string{"combobox-test", "-platform", "offscreen"})
	defer app.Delete()
	engine := qml.NewQQmlApplicationEngine()
	appearance, err := uitest.InstallAppearance(s.T(), engine)
	s.Require().NoError(err)
	defer appearance.Delete()
	defer engine.Delete()
	s.Require().NoError(shared.Install(engine))
	clickSerial := 0
	clicks := qt.NewQTimer2(engine.QObject)
	clicks.OnTimeout(func() {
		if len(engine.RootObjects()) == 0 {
			return
		}
		root := engine.RootObjects()[0]
		serial := root.Property("clickSerial").ToInt()
		if serial == clickSerial {
			return
		}
		clickSerial = serial
		position := qt.NewQPointF()
		defer position.Delete()
		position.SetX(root.Property("clickX").ToDouble())
		position.SetY(root.Property("clickY").ToDouble())
		press := qt.NewQMouseEvent(qt.QEvent__MouseButtonPress, position,
			qt.LeftButton, qt.LeftButton, qt.NoModifier)
		qt.QCoreApplication_SendEvent(root, press.QEvent)
		press.Delete()
		release := qt.NewQMouseEvent(qt.QEvent__MouseButtonRelease, position,
			qt.LeftButton, qt.NoButton, qt.NoModifier)
		qt.QCoreApplication_SendEvent(root, release.QEvent)
		release.Delete()
	})
	clicks.Start(10)
	engine.LoadData([]byte(`import QtQuick
import QtQuick.Controls
ApplicationWindow {
    id: window
    visible: true
    width: 400
    height: 300
    property string outcome: "pending"
    property int stage: 0
    property int actionCount: 0
    property int stateActions: 0
    property int activations: 0
    property int activatedIndex: -1
    property int clickSerial: 0
    property real clickX: 0
    property real clickY: 0
    property var topKey: null
    property real topOffset: 0
    function results() {
        return choice.item.popup.contentItem.children.find(item => item.objectName === "comboSearchResults")
    }
    function clickChoice(index) {
        const point = choice.item.popup.contentItem.mapToItem(window.contentItem,
            choice.item.width / 2, index * 36 + 18)
        clickX = point.x
        clickY = point.y
        clickSerial++
    }
    Loader {
        id: emptyState
        width: 240
        height: 120
        visible: false
        sourceComponent: runixEmptyStateComponent
        onLoaded: item.actionRequested.connect(function() { window.stateActions++ })
    }
    Loader { id: field; sourceComponent: runixTextFieldComponent; width: 220 }
    Loader { id: fallback; x: 240; sourceComponent: runixTextFieldComponent; width: 120 }
    Loader { id: modalField; x: 240; y: 40; sourceComponent: runixTextFieldComponent; width: 120 }
    Loader {
        id: choice
        y: 60
        sourceComponent: runixComboBoxComponent
        onLoaded: {
            item.searchable = true
            item.model = ["Amber", "Blue", "Cyan", "Indigo", "Violet"]
            item.currentIndex = 2
            item.activated.connect(function(index) {
                window.activations++
                window.activatedIndex = index
            })
        }
    }
    Loader {
        id: actionPanel
        anchors.fill: parent
        sourceComponent: runixActionPanelComponent
        onLoaded: {
            item.actions = [
                { id: "disabled", label: "Disabled", enabled: false, busy: false },
                { id: "busy", label: "Busy", enabled: true, busy: true },
                { id: "apply", label: "Apply", enabled: true, busy: false }
            ]
            item.contextKey = "first"
            item.fallbackFocus = Qt.binding(function() { return fallback.item })
            item.triggered.connect(() => window.actionCount++)
        }
    }
    Loader {
        id: popupProbe
        sourceComponent: runixPopupComponent
        onLoaded: item.parent = window.Overlay.overlay
    }
    Item {
        id: popupLayer
        parent: window.Overlay.overlay
        visible: false
        Item { id: popupTarget }
    }
    Rectangle {
        id: modalLayer
        parent: window.Overlay.overlay
        visible: false
        property bool runixModalGuard: true
    }
    Item {
        id: siblingPopupLayer
        parent: window.Overlay.overlay
        visible: false
    }
    function finish(result) { outcome = result; Qt.quit() }
    function searchField() {
        const loader = choice.item.popup.contentItem.children.find(item => item.objectName === "comboSearchFieldLoader")
        return loader ? loader.item : null
    }
    Timer {
        interval: 50
        running: true
        repeat: true
        onTriggered: {
            switch (window.stage++) {
            case 0:
                field.item.forceActiveFocus()
                break
            case 1:
                if (!field.item.activeFocus) { window.finish("initial focus missing"); return }
                choice.item.popup.open()
                break
            case 2:
                if (!choice.item.popup.visible || choice.item.currentIndex !== 2 || window.activations !== 0) {
                    window.finish("opening changed or activated the current row"); return
                }
                if (choice.item.visibleModelIndices.length !== 5 || choice.item.searchHighlight !== 2) {
                    window.finish("opening lost the current item"); return
                }
                choice.item.filterText = "blue"
                if (choice.item.visibleModelIndices.length !== 1 || choice.item.visibleModelIndices[0] !== 1) {
                    window.finish("filter changed original model indices"); return
                }
                if (!searchField() || searchField().text !== "blue") {
                    window.finish("search text did not follow the filter"); return
                }
                choice.item.popup.close()
                break
            case 3:
                if (choice.item.popup.visible || !field.item.activeFocus || window.activations !== 0) {
                    window.finish("filter close activated or lost focus"); return
                }
                if (choice.item.invokingFocusItem !== null) {
                    window.finish("closed popup retained the invoking item"); return
                }
                choice.item.popup.open()
                if (!searchField() || searchField().text !== "" || choice.item.filterText !== "") {
                    window.finish("reopening retained the previous search text"); return
                }
                choice.item.filterText = "violet"
                choice.item.searchHighlight = 4
                choice.item.model = ["Amber", "Blue", "Cyan", "Indigo", "Violet", "White"]
                if (choice.item.filterText !== "violet" || choice.item.searchHighlight !== 4
                        || choice.item.visibleModelIndices[0] !== 4) {
                    window.finish("model refresh lost query or stable highlight"); return
                }
                choice.item.activateSearchIndex(choice.item.searchHighlight)
                if (window.activations !== 1 || window.activatedIndex !== 4 || choice.item.currentIndex !== 4
                        || choice.item.popup.visible || !field.item.activeFocus) {
                    window.finish("selection did not activate original row and restore focus"); return
                }
                break
            case 4:
                field.item.text = "restore selection"
                field.item.select(8, 2)
                actionPanel.item.open()
                actionPanel.item.contextKey = "replacement"
                if (actionPanel.item.opened || !field.item.activeFocus) {
                    window.finish("stale context did not close and restore focus"); return
                }
                field.item.forceActiveFocus()
                actionPanel.item.contextKey = "first"
                actionPanel.item.open()
                if (actionPanel.item.invoke(actionPanel.item.actions[0])) {
                    window.finish("disabled action invoked"); return
                }
                if (actionPanel.item.invoke(actionPanel.item.actions[1])) {
                    window.finish("busy action invoked"); return
                }
                if (!actionPanel.item.invoke(actionPanel.item.actions[2])) {
                    window.finish("enabled action did not invoke"); return
                }
                if (actionPanel.item.invoke(actionPanel.item.actions[2])) {
                    window.finish("duplicate action invoked"); return
                }
                break
            case 5:
                if (window.actionCount !== 1 || !field.item.activeFocus || field.item.selectionStart !== 2
                        || field.item.selectionEnd !== 8 || field.item.cursorPosition !== 2) {
                    window.finish("action dispatch or directional selection restore failed"); return
                }
                actionPanel.item.open()
                const escape = {key: Qt.Key_Escape, accepted: false}
                if (!actionPanel.item.handleEscape(escape) || actionPanel.item.opened || !escape.accepted
                        || !field.item.activeFocus) {
                    window.finish("Escape did not close Actions and restore its invoker"); return
                }
                actionPanel.item.open()
                modalField.item.forceActiveFocus()
                actionPanel.item.allowed = false
                if (actionPanel.item.opened || !modalField.item.activeFocus) {
                    window.finish("modal focus was stolen by close"); return
                }
                actionPanel.item.allowed = true
                break
            case 6:
                field.item.forceActiveFocus()
                actionPanel.item.open()
                field.sourceComponent = null
                break
            case 7:
                actionPanel.item.close()
                break
            case 8:
                if (!fallback.item.activeFocus) { window.finish("fallback focus was not restored"); return }
                emptyState.item.title = "Setup needs attention"
                emptyState.item.description = "Long guidance that must wrap inside a narrow viewport. ".repeat(12)
                emptyState.item.actionText = "Check again"
                emptyState.item.actionEnabled = false
                emptyState.visible = true
                break
            case 9:
                if (!fallback.item.activeFocus) { window.finish("state arrival stole editor focus"); return }
                const state = emptyState.item
                if (state.inspect().content_height <= state.height) {
                    window.finish("long guidance has no scrollable overflow"); return
                }
                if (!state.actionControl || state.actionControl.enabled
                        || state.actionControl.width > state.width) {
                    window.finish("state action ignored enablement or viewport bounds"); return
                }
                state.actionControl.clicked()
                if (window.stateActions !== 0) { window.finish("disabled state action dispatched"); return }
                state.actionEnabled = true
                state.actionControl.clicked()
                if (window.stateActions !== 1) { window.finish("enabled state action did not dispatch once"); return }
                state.actionText = ""
                break
            case 10:
                if (emptyState.item.actionControl) { window.finish("missing action retained a button"); return }
                emptyState.visible = false
                choice.item.searchable = false
                choice.item.model = ["System", "Light", "Dark"]
                choice.item.currentIndex = 2
                choice.item.popup.open()
                break
            case 11:
                window.clickChoice(1)
                break
            case 12:
                if (window.activations !== 2 || window.activatedIndex !== 1 || choice.item.currentIndex !== 1
                        || choice.item.popup.visible) {
                    window.finish("pointer did not select Light in the ordinary popup"); return
                }
                choice.item.popup.open()
                break
            case 13:
                window.clickChoice(2)
                break
            case 14:
                if (window.activations !== 3 || window.activatedIndex !== 2 || choice.item.currentIndex !== 2
                        || choice.item.popup.visible) {
                    window.finish("pointer did not select Dark in the ordinary popup"); return
                }
                choice.item.popup.open()
                break
            case 15:
                window.clickChoice(0)
                break
            case 16:
                if (window.activations !== 4 || window.activatedIndex !== 0 || choice.item.currentIndex !== 0
                        || choice.item.popup.visible) {
                    window.finish("pointer did not select System in the ordinary popup"); return
                }
                popupLayer.visible = true
                modalLayer.visible = true
                if (popupProbe.item.overlayFocusBlocked(popupTarget)) {
                    window.finish("modal scrim blocked restoration into its popup owner"); return
                }
                siblingPopupLayer.visible = true
                if (!popupProbe.item.overlayFocusBlocked(popupTarget)) {
                    window.finish("sibling popup did not block background restoration"); return
                }
                siblingPopupLayer.visible = false
                if (!popupProbe.item.overlayFocusBlocked(field.item)) {
                    window.finish("modal popup did not block restoration to background focus"); return
                }
                modalLayer.visible = false
                popupLayer.visible = false
                choice.item.searchable = true
                choice.item.textRole = "label"
                choice.item.valueRole = "id"
                choice.item.model = Array.from({length: 80}, (_, id) => ({id: id, label: "Same name"}))
                choice.item.currentIndex = 25
                choice.item.popup.open()
                break
            case 17:
                results().positionViewAtIndex(38, ListView.Beginning)
                results().contentY += 5
                break
            case 18: {
                const list = results()
                const row = list.itemAt(1, list.contentY + 1)
                if (!row || row.modelData < 30) { window.finish("could not scroll the catalog"); return }
                window.topKey = choice.item.model[row.modelData].id
                window.topOffset = list.contentY - row.y
                choice.item.model = Array.from(choice.item.model).reverse()
                break
            }
            case 19: {
                const list = results()
                const row = list.itemAt(1, list.contentY + 1)
                if (!row || choice.item.model[row.modelData].id !== window.topKey
                        || Math.abs(list.contentY - row.y - window.topOffset) > 1) {
                    window.finish("catalog reorder lost the visible row or its scroll offset"); return
                }
                choice.item.activateSearchIndex(choice.item.searchHighlight)
                if (window.activations !== 5 || choice.item.currentValue !== 25) {
                    window.finish("catalog reorder selected another item with the same label"); return
                }
                window.finish("ok")
            }
            }
        }
    }
    Timer {
        interval: 5000
        running: true
        onTriggered: window.finish("timeout")
    }
}`))
	s.Require().Len(engine.RootObjects(), 1)
	s.Equal(0, qt.QApplication_Exec())
	s.Equal("ok", engine.RootObjects()[0].Property("outcome").ToString())
}

func (s *ControlsSuite) TestExplicitRolesNeverPromoteDestructiveActions() {
	if runQtTestSubprocess(s.T()) {
		return
	}
	s.T().Setenv("XDG_CONFIG_HOME", s.T().TempDir())
	s.T().Setenv("QT_QUICK_BACKEND", "software")
	s.T().Setenv("QT_QUICK_CONTROLS_STYLE", "Basic")
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	app := qt.NewQApplication([]string{"action-host-test", "-platform", "offscreen"})
	defer app.Delete()
	engine := qml.NewQQmlApplicationEngine()
	appearance, err := uitest.InstallAppearance(s.T(), engine)
	s.Require().NoError(err)
	defer appearance.Delete()
	defer engine.Delete()
	s.Require().NoError(shared.Install(engine))
	engine.LoadData([]byte(`import QtQuick
import QtQuick.Window
Window {
    id: window
    visible: true
    width: 640; height: 480
    property string outcome: "pending"
    property string actionInteraction: "list"
    property string actionContextKey: "one"
    property bool contextualInputAllowed: true
    property var rawContextActions: [
        {id: "delete", semantic: "delete", group: "Maintenance", enabled: true, destructive: true},
        {id: "preview", role: "secondary", enabled: true},
        {id: "open", role: "primary", enabled: false, actionRevision: 1}
    ]
    property var actionsPanel: panel
    property var actionHost: runixActionHostComponent.createObject(contentItem, {host: window})
    property var footer: runixActionFooterComponent.createObject(contentItem, {
        actionHost: actionHost, actions: Qt.binding(function() { return actionHost.actions })})
    property var performed: []
    Item { id: panel; property bool opened: false }
    function executeContextAction(current, captured) { performed.push(current.id); return true }
    function fail(message) { outcome = message; Qt.quit() }
    Timer {
        interval: 60; running: true
        onTriggered: {
            if (window.footer.primaryAction.id !== "open" || window.actionHost.invokeRole("primary")
                    || window.performed.length) { window.fail("disabled Primary promoted Delete"); return }
            if (window.actionHost.actions[0].shortcut !== "Enter"
                    || window.actionHost.actions[2].icon !== "runix-icon:trash-2"
                    || window.actionHost.actions[1].shortcut !== "Ctrl+Enter") {
                window.fail("list hints differ from role bindings"); return
            }
            if (!window.actionHost.invokeRole("secondary") || window.performed.join() !== "preview") {
                window.fail("explicit Secondary invoked wrong action"); return
            }
            window.actionInteraction = "form"
            if (window.footer.primaryShortcut !== "Ctrl+Enter"
                    || window.actionHost.actions[1].shortcut !== "Ctrl+Shift+Enter") {
                window.fail("form hints differ from role bindings"); return
            }
            const stale = window.actionHost.actions[0]
            window.rawContextActions = [
                {id: "delete", enabled: true, destructive: true},
                {id: "open", role: "primary", enabled: true, actionRevision: 2}
            ]
            if (window.actionHost.dispatch(stale, "one")
                    || window.actionHost.dispatch(window.actionHost.actions[0], "old-screen")) {
                window.fail("stale captured operation executed"); return
            }
            panel.opened = true
            if (window.actionHost.invokeRole("primary")) { window.fail("popup leaked Primary"); return }
            panel.opened = false
            if (!window.actionHost.invokeRole("primary") || window.performed.join() !== "preview,open") {
                window.fail("current explicit Primary did not execute exactly once"); return
            }
            window.rawContextActions = [
                {id: "delete", enabled: true, destructive: true},
                {id: "open", role: "primary", visible: false, enabled: true}
            ]
            if (window.footer.primaryAction || window.actionHost.invokeRole("primary")) {
                window.fail("hidden Primary promoted Delete"); return
            }
            window.rawContextActions = [{id: "delete", enabled: true, destructive: true}]
            if (window.footer.primaryAction || window.actionHost.invokeRole("primary")
                    || window.performed.join() !== "preview,open") {
                window.fail("absent Primary promoted Delete"); return
            }
            window.outcome = "ok"
            Qt.quit()
        }
    }
    Timer { interval: 3000; running: true; onTriggered: window.fail("timeout") }
}`))
	s.Require().Len(engine.RootObjects(), 1)
	s.Equal(0, qt.QApplication_Exec())
	s.Equal("ok", engine.RootObjects()[0].Property("outcome").ToString())
}

func (s *ControlsSuite) TestFooterPointerPreservesEditorAndSkipsTab() {
	if runQtTestSubprocess(s.T()) {
		return
	}
	s.T().Setenv("XDG_CONFIG_HOME", s.T().TempDir())
	s.T().Setenv("QT_QUICK_BACKEND", "software")
	s.T().Setenv("QT_QUICK_CONTROLS_STYLE", "Basic")
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	app := qt.NewQApplication([]string{"footer-test", "-platform", "offscreen"})
	defer app.Delete()
	engine := qml.NewQQmlApplicationEngine()
	appearance, err := uitest.InstallAppearance(s.T(), engine)
	s.Require().NoError(err)
	defer appearance.Delete()
	defer engine.Delete()
	s.Require().NoError(shared.Install(engine))
	engine.LoadData([]byte(`import QtQuick
import QtQuick.Controls
ApplicationWindow {
    id: window
    visible: true; width: 520; height: 360
    property string outcome: "pending"
    property int stage: 0
    property int calls: 0
    property int toggles: 0
    property var exits: []
    property var idleGeometry: null
    property int detailsOpened: 0
    property int sourceCalls: 0
    property var events: null
    Loader { id: first; width: 200; sourceComponent: runixTextFieldComponent }
    Loader { id: next; y: 50; width: 200; sourceComponent: runixTextFieldComponent }
    Loader {
        id: footer
        anchors.bottom: parent.bottom; width: parent.width
        sourceComponent: runixActionFooterComponent
        onLoaded: {
            item.contextLabel = "A long screen identity that must yield to the action hints"
            item.backAvailable = true
            item.screenIdentity = 17
            item.actions = [{id: "save", role: "primary", label: "Save", shortcut: "Ctrl+Enter", enabled: true}]
            item.triggered.connect(function() {
                if (!first.item.activeFocus || first.item.selectedText !== "draft")
                    fail("Primary lost editor selection")
                calls++
            })
            item.toggleRequested.connect(function() {
                if (!first.item.activeFocus || first.item.selectedText !== "draft")
                    fail("Actions lost editor selection")
                toggles++
            })
            item.backRequested.connect(function(screen) { exits.push(screen) })
            item.notificationOpened.connect(function() { window.detailsOpened++ })
            item.notificationTriggered.connect(function() { window.sourceCalls++ })
        }
    }
    function fail(message) { outcome = message; Qt.quit() }
    function click(target, right) {
        events.mouseClick(target, right ? target.width - 6 : 12, target.height / 2,
            Qt.LeftButton, Qt.NoModifier, 0)
    }
    Timer {
        interval: 60; running: true; repeat: true
        onTriggered: {
            switch (window.stage++) {
            case 0:
                window.events = Qt.createQmlObject('import QtTest; TestEvent {}', window.contentItem)
                first.item.text = "draft value"
                first.item.forceActiveFocus()
                first.item.select(5, 0)
                click(footer.item.primaryControl, false)
                click(footer.item.primaryControl, true)
                click(footer.item.actionsControl, false)
                click(footer.item.actionsControl, true)
                if (window.calls !== 2 || window.toggles !== 2) { fail("Incomplete action click targets"); return }
                events.keyClick(Qt.Key_Tab, Qt.NoModifier, 0)
                break
            case 1:
                if (!next.item.activeFocus) { fail("Tab did not reach next working field"); return }
                events.keyClick(Qt.Key_Tab, Qt.NoModifier, 0)
                break
            case 2:
                if (!first.item.activeFocus) { fail("Footer entered Tab order"); return }
                events.keyClick(Qt.Key_Tab, Qt.ShiftModifier, 0)
                break
            case 3:
                if (!next.item.activeFocus) { fail("Footer entered Shift+Tab order"); return }
                click(footer.item.backControl, false)
                const backColor = String(footer.item.backControl.contentItem.item.color)
                footer.item.backPending = true
                click(footer.item.backControl, false)
                footer.item.backControl.clicked()
                if (window.exits.join() !== "17" || footer.item.backControl.enabled
                        || String(footer.item.backControl.contentItem.item.color) !== backColor) {
                    fail("Pending Back changed its icon color or admitted navigation"); return
                }
                footer.item.backPending = false
                click(footer.item.backControl, false)
                footer.item.backAllowed = false
                click(footer.item.backControl, false)
                if (window.exits.join() !== "17,17") { fail("Back lost screen identity or bypassed guard"); return }
                window.idleGeometry = [footer.y, footer.height, footer.item.footerHeight,
                    footer.item.statusHeight, footer.item.backControl.y, footer.item.primaryControl.y]
                footer.item.notificationEntry = {id: 1, action_revision: 1, severity: "info",
                    title: "A long notification title that must not replace the screen identity", message: "Details"}
                footer.item.notificationAction = {id: "cancel", label: "Cancel Operation", enabled: true}
                break
            case 4:
                if (!footer.item.notificationPresented || !next.item.activeFocus) {
                    fail("Notification arrival lost presentation or editor focus"); return
                }
                const source = footer.item.statusControl.children.find(child =>
                    child !== footer.item.notificationControl)
                if (!source || !source.visible) { fail("Source action was not presented"); return }
                click(source, false)
                if (window.sourceCalls !== 1 || !next.item.activeFocus) {
                    fail("Source action lost pointer dispatch or editor focus"); return
                }
                events.mousePress(footer.item.notificationControl, 30, 12, Qt.LeftButton, Qt.NoModifier, 0)
                footer.item.notificationEntry = {id: 1, action_revision: 2, severity: "progress",
                    title: "Updating fixture", message: "Preparing"}
                footer.item.notificationProgress = 0.5
                events.mouseRelease(footer.item.notificationControl, 30, 12, Qt.LeftButton, Qt.NoModifier, 0)
                if (window.detailsOpened !== 0) { fail("Status click opened a replacement revision"); return }
                click(footer.item.notificationControl, false)
                if (window.detailsOpened !== 1) { fail("Current status could not open Details"); return }
                footer.item.notificationEntry = {id: 2, action_revision: 1, severity: "error",
                    title: "Could not update fixture", message: "Try again"}
                break
            case 5:
                const currentGeometry = [footer.y, footer.height, footer.item.footerHeight,
                    footer.item.statusHeight, footer.item.backControl.y, footer.item.primaryControl.y]
                if (JSON.stringify(currentGeometry) !== JSON.stringify(window.idleGeometry)) {
                    fail("Notification changed content or footer geometry"); return
                }
                footer.width = 180
                break
            case 6:
                if (footer.item.statusControl.children.some(child =>
                        child !== footer.item.notificationControl && child.visible)) {
                    fail("Narrow status retained optional source action"); return
                }
                footer.width = window.width
                footer.item.notificationEntry = null
                break
            case 7:
                if (footer.item.notificationPresented || footer.y !== window.idleGeometry[0]
                        || footer.height !== window.idleGeometry[1] || !next.item.activeFocus) {
                    fail("Notification dismissal changed geometry or focus"); return
                }
                footer.item.actions = [{id: "save", role: "primary", label: "Save", enabled: true, busy: true}]
                break
            case 8:
                const primary = footer.item.primaryControl
                if (primary.enabled || !primary.presentationEnabled || primary.showBusy || primary.text !== "Save") {
                    fail("Short operation flashed progress or allowed input"); return
                }
                footer.item.actions = []
                footer.item.actions = [{id: "sync", role: "primary", label: "Sync", enabled: true,
                    busy: true, busyLabel: "Syncing…"}]
                interval = 1150
                break
            case 9:
                if (!footer.item.primaryControl.showBusy || footer.item.primaryControl.text !== "Syncing…") {
                    fail("Long operation did not show progress"); return
                }
                footer.item.screenIdentity = 18
                if (footer.item.primaryControl.showBusy || footer.item.primaryControl.text !== "Sync") {
                    fail("New screen inherited progress"); return
                }
                footer.item.actions = [{id: "sync", role: "primary", label: "Sync", enabled: true}]
                interval = 60
                break
            case 10:
                if (!footer.item.primaryControl.enabled || footer.item.primaryControl.showBusy) {
                    fail("Finished operation retained busy state"); return
                }
                window.outcome = "ok"
                Qt.quit()
            }
        }
    }
    Timer { interval: 3000; running: true; onTriggered: window.fail("timeout") }
}`))
	s.Require().Len(engine.RootObjects(), 1)
	s.Equal(0, qt.QApplication_Exec())
	s.Equal("ok", engine.RootObjects()[0].Property("outcome").ToString())
}
