package product

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/suite"
	"runix/internal/shortcuts"
)

type actionsSuite struct{ suite.Suite }

func TestActionsSuite(t *testing.T) { suite.Run(t, new(actionsSuite)) }

func (s *actionsSuite) TestRootDispatchPreservesInputPriority() {
	if runQtTestSubprocess(s.T()) {
		return
	}
	root, err := os.MkdirTemp("", "runix-actions-")
	s.Require().NoError(err)
	s.T().Cleanup(func() { _ = os.RemoveAll(root) })
	for _, name := range []string{"CONFIG", "DATA", "STATE", "CACHE"} {
		s.T().Setenv("XDG_"+name+"_HOME", filepath.Join(root, name))
	}
	s.T().Setenv("XDG_DATA_DIRS", root)
	s.T().Setenv("XDG_CONFIG_DIRS", root)
	s.T().Setenv("QT_QUICK_BACKEND", "software")
	s.T().Setenv("QT_QUICK_CONTROLS_STYLE", "Basic")
	ctx := context.Background()
	content, err := shortcuts.Open(ctx, shortcuts.Environment{DataHome: filepath.Join(root, "DATA")})
	s.Require().NoError(err)
	_, err = content.Create(ctx, shortcuts.Shortcut{
		Name: "Aaa Deletefixture " + strings.Repeat("long shortcut name ", 20), URL: "https://example.test/",
	})
	s.Require().NoError(err)
	s.Require().NoError(content.Close(ctx))
	// Run the real product composition. This in-window driver has no production hook,
	// fake provider or duplicate implementation of the dispatch/guard policy.
	original := document
	defer func() { document = original }()
	body := bytes.TrimSpace(original)
	driver := strings.ReplaceAll(actionsDriver, "MISSING_THEME_FIXTURE", filepath.Join(root, "missing-theme.json"))
	document = append(append([]byte(nil), body[:len(body)-1]...), []byte(driver)...)
	err = Run([]string{"actions-test", "-platform", "offscreen"}, Options{
		ActivationSocket: filepath.Join(root, "activation.sock"),
		Scale:            ScaleOptions{Percent: 100, EffectivePercent: 100},
	})
	s.Require().NoError(err, "the QML driver asserts rejected dispatch and unchanged context before quitting")
}

const actionsDriver = `
    Timer {
        id: driver
        interval: 30
        running: true
        repeat: true
        property int stage: 0
        property int ticks: 0
        property var captured: null
        property var settings: null
        property var dialog: null
        property var previousInfo: null
        function fail(message) {
            console.error("Actions guard regression at stage " + stage + ": " + message)
            Qt.exit(20 + stage)
        }
        function importEditor(item) {
            if (item.objectName === "appearance-import-json") return item.item
            for (const child of item.children || []) {
                const found = importEditor(child)
                if (found) return found
            }
            return null
        }
        function formField(name) {
            const children = [shortcutForm.item]
            while (children.length) {
                const item = children.pop()
                if (item.objectName === name) return item.item || item
                children.push(...(item.children || []))
            }
            return null
        }
        onTriggered: {
            if (++ticks > 200) { fail("timed out at stage " + stage); return }
            switch (stage) {
            case 0:
                if (!window.shortcutStartupResolved) return
                if (window.onboarding) {
                    if (window.requestDesktopNotification(1, 1)) {
                        fail("desktop activation bypassed onboarding"); return
                    }
                    window.toggleActions()
                    if (actionPanel.item.opened) { fail("onboarding opened background Actions"); return }
                    window.shortcutRequest("skip")
                    return
                }
                if (window.searchInfo.loading || !window.contextActions.length) return
                const pointer = Qt.createQmlObject('import QtTest; TestEvent {}', window.contentItem)
                const target = contextFooter.item.actionsControl
                pointer.mouseClick(target, 12, target.height / 2, Qt.LeftButton, Qt.NoModifier, 0)
                pointer.destroy()
                if (!actionPanel.item.opened) { fail("footer pointer did not open launcher Actions"); return }
                window.closeActions()
                previousInfo = window.shortcutInfo
                window.shortcutInfo = Object.assign({}, previousInfo, {recording: true})
                if (window.requestDesktopNotification(1, 1)) {
                    fail("desktop activation bypassed recording guard"); return
                }
                window.shortcutInfo = previousInfo
                if (window.requestDesktopNotification(1, 1)) {
                    fail("stale desktop activation opened details"); return
                }
                const notificationView = notifications.item
                const existingDetails = notificationView.expanded
                notificationView.expanded = {id: 123, action_revision: 1}
                if (window.canRequestDesktopNotification()
                        || window.requestDesktopNotification(456, 1)
                        || notificationView.expanded.id !== 123) {
                    fail("rejected desktop activation retargeted existing Details"); return
                }
                notificationView.expanded = existingDetails
                captured = window.contextActions[0]
                window.searchContext.resetSearch()
                if (window.dispatchContextAction(captured, captured.context)) {
                    fail("a stale query action executed"); return
                }
                if (window.settingsOpen) { fail("stale Settings action navigated"); return }
                if (!window.openSettingsFromCommand()) { fail("could not open Settings"); return }
                if (!window.requestSettingsRoute("appearance")) {
                    fail("could not route Settings to Appearance"); return
                }
                stage++
                settings = window.settingsWindow
                break
            case 1:
                if (!settings.currentPanel) return
                captured = settings.contextActions.find(value => value.id === "settings-scale-restart")
                if (settings.actionFooter.primaryAction || settings.actionHost.invokeRole("primary")) {
                    fail("ordinary autosaving Settings invented a primary action"); return
                }
                if (captured.enabled || settings.dispatchContextAction(captured, captured.context)) {
                    fail("disabled restart action executed"); return
                }
                if (!settings.requestNavigation({action: "route", route: {page: "appearance", object: "import"}})) {
                    fail("import editor route was rejected"); return
                }
                importEditor(settings.currentPanel).text = "{}"
                captured = settings.contextActions.find(value => value.id === "appearance-import-cancel")
                if (!captured.enabled) { fail("cancel action is not available for guard checks"); return }
                settings.actionsPanel.open()
                dialog = runixPopupComponent.createObject(settings.contentItem,
                    {parent: settings.Overlay.overlay, modalScrim: true, width: 200, height: 100})
                if (!dialog) { fail("could not create the real modal popup"); return }
                dialog.open()
                stage++
                break
            case 2:
                if (!dialog.opened) return
                if (!settings.nativePopupActive || settings.inputAllowed || settings.actionsPanel.opened) {
                    fail("modal did not invalidate Settings Actions"); return
                }
                if (window.requestDesktopNotification(1, 1)) {
                    fail("desktop activation bypassed modal guard"); return
                }
                if (settings.dispatchContextAction(captured, captured.context)) {
                    fail("Settings action passed through modal"); return
                }
                dialog.close()
                stage++
                break
            case 3:
                if (settings.nativePopupActive) return
                dialog.destroy()
                dialog = runixComboBoxComponent.createObject(settings.contentItem, {width: 200})
                dialog.model = ["First", "Second"]
                dialog.popup.open()
                stage++
                break
            case 4:
                if (!dialog.popup.opened) return
                settings.toggleActions()
                if (!settings.nativePopupActive || settings.actionsPanel.opened
                        || settings.dispatchContextAction(captured, captured.context)) {
                    fail("native nonmodal dropdown allowed Settings Actions"); return
                }
                dialog.popup.close()
                stage++
                break
            case 5:
                if (settings.nativePopupActive) return
                previousInfo = window.shortcutInfo
                window.shortcutInfo = Object.assign({}, previousInfo, {recording: true})
                settings.actionsPanel.open()
                if (settings.inputAllowed || settings.actionsPanel.opened
                        || settings.dispatchContextAction(captured, captured.context)) {
                    fail("recording state allowed Settings Actions"); return
                }
                window.shortcutInfo = previousInfo
                if (!settings.visible) { fail("launcher dismissal hid Settings"); return }
                dialog.destroy()
                importEditor(settings.currentPanel).text = ""
                settings.requestNavigation({action: "close"})
                stage++
                break
            case 6:
                if (window.searchInfo.loading) return
                if (!window.openShortcutFormFromCommand()) { fail("creation form did not open"); return }
                captured = window.contextActions[0]
                formField("shortcut-form-name").text = "Draft"
                if (window.dispatchContextAction(captured, captured.context)) {
                    fail("stale form action executed after editing"); return
                }
                shortcutForm.item.submit()
                stage++
                break
            case 7:
                if (window.shortcutFormInfo.first_invalid !== "url"
                        || !formField("shortcut-form-url").activeFocus) {
                    fail("invalid submission did not reveal and focus URL"); return
                }
                window.requestSettingsRoute("appearance")
                stage++
                break
            case 8:
                if (!window.settingsOpen) return
                if (!window.shortcutFormOpen || window.confirmationActive
                        || window.shortcutFormInfo.name !== "Draft") {
                    fail("independent Settings replaced the shortcut draft"); return
                }
                settings.requestNavigation({action: "close"})
                stage++
                break
            case 9:
                if (window.settingsOpen || window.nativePopupActive || window.confirmationActive) return
                formField("shortcut-form-name").text = ""
                window.requestScreenExit(window.currentScreen.id)
                if (window.shortcutFormOpen || window.settingsOpen || window.nativePopupActive) {
                    fail("unchanged draft did not return directly to search"); return
                }
                window.width = 480
                window.height = 360
                if (!window.openShortcutFormFromCommand()) { fail("creation form did not reopen"); return }
                stage++
                break
            case 10:
                if (!window.shortcutFormOpen || window.shortcutFormInfo.private_hint.indexOf("Checking") >= 0) return
                formField("shortcut-form-private").checked = true
                formField("shortcut-form-private").forceActiveFocus()
                stage++
                break
            case 11:
                const hint = formField("shortcut-private-guidance")
                const point = hint.mapToItem(shortcutForm.item, 0, 0)
                if (!window.shortcutFormInfo.private || !hint.visible || point.y < 0
                        || point.y + hint.height > shortcutForm.item.height + 0.5
                        || point.x + hint.width > shortcutForm.item.width
                            - shortcutForm.item.effectiveScrollBarWidth + 0.5) {
                    fail("focused Private guidance was clipped by the form viewport"); return
                }
                formField("shortcut-form-private").checked = false
                window.requestScreenExit(window.currentScreen.id)
                stage++
                break
            case 12:
                if (window.searchInfo.loading || window.searchInfo.selected_provider !== "shortcut") return
                captured = window.contextActions.find(function(value) { return value.id === "edit-shortcut" })
                if (!window.dispatchContextAction(captured, captured.context)
                        || !window.shortcutFormInfo.editing || window.shortcutFormInfo.dirty
                        || window.shortcutFormInfo.name.indexOf("Aaa Deletefixture") !== 0) {
                    fail("Edit did not open the exact saved unchanged record"); return
                }
                window.leaveShortcutForm()
                stage++
                break
            case 13:
                if (window.shortcutFormOpen || window.searchInfo.loading) return
                captured = window.contextActions.find(function(value) { return value.id === "delete-shortcut" })
                if (!window.dispatchContextAction(captured, captured.context)) {
                    fail("Delete did not open confirmation"); return
                }
                stage++
                break
            case 14:
                if (!confirmationDialog.item.active) return
                const buttons = confirmationDialog.item
                const cancelPoint = buttons.cancelControl.mapToItem(window.contentItem, 0, 0)
                if (!buttons.cancelControl.activeFocus || !window.modalActive
                        || cancelPoint.y < 0 || cancelPoint.y + buttons.cancelControl.height > window.height
                        || window.dispatchContextAction(captured, captured.context)) {
                    fail("long-name delete confirmation lost safe focus, bounds or modal priority"); return
                }
                buttons.cancelControl.clicked()
                stage++
                break
            case 15:
                if (window.confirmationActive || window.shortcutDeletion.active) return
                if (window.shortcutDeletion.active || window.shortcutFormOpen
                        || window.searchInfo.selected_provider !== "shortcut") {
                    fail("Cancel did not retain the shortcut search context"); return
                }
                if (!window.openShortcutFormFromCommand()) { fail("could not open another draft"); return }
                formField("shortcut-form-name").text = "Captured draft"
                window.requestScreenExit(window.currentScreen.id)
                stage++
                break
            case 16:
                if (!confirmationDialog.item.active || !confirmationDialog.item.cancelControl.activeFocus) return
                // A real owner revision change must invalidate even an already displayed decision.
                formField("shortcut-form-name").text = "Newer draft"
                stage++
                break
            case 17:
                if (window.confirmationActive) return
                if (!window.shortcutFormOpen || window.settingsOpen || window.shortcutFormInfo.name !== "Newer draft") {
                    fail("a stale navigation discarded a newer draft"); return
                }
                window.requestScreenExit(window.currentScreen.id)
                stage++
                break
            case 18:
                if (!confirmationDialog.item.active || !confirmationDialog.item.cancelControl.activeFocus) return
                confirmationDialog.item.confirmControl.clicked()
                stage++
                break
            case 19:
                if (window.confirmationActive || window.shortcutFormOpen) return
                if (window.currentScreen.type !== "search") {
                    fail("confirmed discard did not return to the captured caller"); return
                }
                if (!window.openShortcutFormFromCommand()) { fail("could not open hide draft"); return }
                formField("shortcut-form-name").text = "Retained hidden draft"
                window.leaveShortcutForm()
                stage++
                break
            case 20:
                if (!window.confirmationActive) return
                window.hide()
                stage++
                break
            case 21:
                if (window.confirmationActive) return
                window.show()
                stage++
                break
            case 22:
                if (window.confirmationActive || !window.shortcutFormOpen
                        || window.shortcutFormInfo.name !== "Retained hidden draft") {
                    fail("hide/show lost the draft or restored its decision"); return
                }
                formField("shortcut-form-name").text = ""
                window.requestScreenExit(window.currentScreen.id)
                stage++
                break
            case 23:
                if (window.searchInfo.loading || window.shortcutFormOpen) return
                captured = window.contextActions.find(function(value) { return value.id === "delete-shortcut" })
                if (!window.dispatchContextAction(captured, captured.context)) {
                    fail("could not request deletion before hide"); return
                }
                stage++
                break
            case 24:
                if (!confirmationDialog.item.active) return
                window.hide()
                stage++
                break
            case 25:
                if (window.confirmationActive || window.shortcutDeletion.active) return
                window.show()
                stage++
                break
            case 26:
                if (window.searchInfo.loading) return
                if (window.confirmationActive || window.shortcutDeletion.completed !== 0) {
                    fail("hide resurrected or executed deletion"); return
                }
                captured = window.contextActions.find(function(value) { return value.id === "delete-shortcut" })
                if (!window.dispatchContextAction(captured, captured.context)) {
                    fail("fresh delete request was rejected"); return
                }
                stage++
                break
            case 27:
                if (!confirmationDialog.item.active || !confirmationDialog.item.cancelControl.activeFocus) return
                confirmationDialog.item.confirmControl.clicked()
                confirmationDialog.item.confirmControl.clicked()
                window.hide()
                stage++
                break
            case 28:
                if (window.shortcutDeletion.busy || window.shortcutDeletion.completed !== 1) return
                if (window.confirmationInfo.active || !confirmationDialog.item.inspect().resolving
                        || window.shortcutDeletion.active) {
                    fail("authorized deletion retained a confirmation"); return
                }
                window.show()
                stage++
                break
            case 29:
                if (window.confirmationActive) return
                if (window.shortcutDeletion.completed !== 1 || window.shortcutDeletion.active) {
                    fail("show replayed an authorized delete"); return
                }
                window.searchContext.submitQuery("notifications history")
                stage++
                break
            case 30:
                if (window.searchInfo.loading || !window.searchInfo.activation_enabled) return
                previousInfo = Object.assign({}, window.searchInfo)
                window.searchContext.activatePrimary()
                stage++
                break
            case 31:
                if (!window.historyOpen) return
                if (window.openNotificationsHistoryFromCommand()
                        || window.searchInfo.query !== previousInfo.query
                        || window.searchInfo.selected_id !== previousInfo.selected_id) {
                    fail("history navigation repeated or changed the invoking search"); return
                }
                window.requestScreenExit(window.currentScreen.id)
                stage++
                break
            case 32:
                if (!window.searchContext.queryControl.activeFocus) return
                if (window.searchInfo.query !== previousInfo.query
                        || window.searchInfo.selected_id !== previousInfo.selected_id) {
                    fail("history Back reset the invoking search"); return
                }
                if (!window.requestNotificationsHistory() || window.requestNotificationsHistory()) {
                    fail("history action did not use once-only acknowledged activation"); return
                }
                stage++
                break
            case 33:
                if (!window.historyOpen || window.launchInfo.busy) return
                window.requestScreenExit(window.currentScreen.id)
                if (!window.openShortcutFormFromCommand()) { fail("history blocked a later form"); return }
                formField("shortcut-form-name").text = "History route draft"
                window.requestNotificationsHistory()
                stage++
                break
            case 34:
                if (!window.historyOpen || window.launchInfo.busy) return
                if (window.confirmationActive || window.shortcutFormInfo.name !== "History route draft"
                        || !window.shortcutFormInfo.active) {
                    fail("History entry discarded the form caller"); return
                }
                window.requestScreenExit(window.currentScreen.id)
                stage = 37
                break
            case 37:
                if (!window.shortcutFormOpen || window.confirmationActive) return
                if (window.shortcutFormInfo.name !== "History route draft"
                        || window.searchInfo.query !== previousInfo.query
                        || window.searchInfo.selected_id !== previousInfo.selected_id) {
                    fail("History return lost the retained form/search context"); return
                }
                formField("shortcut-form-name").text = ""
                window.requestScreenExit(window.currentScreen.id)
                activeAppearance.importFile("MISSING_THEME_FIXTURE")
                stage++
                break
            case 38:
                if (!notifications.item.currentEntry || window.searchInfo.loading) return
                if (notifications.item.currentEntry.title !== "Could not import the appearance") {
                    notifications.item.request("dismiss", notifications.item.currentEntry.id)
                    return
                }
                if (window.contextActions[0].id !== "primary" || contextFooter.item.primaryAction.id !== "primary") {
                    fail("notification replaced the selected result primary action"); return
                }
                captured = window.contextActions.find(value => value.notificationAction
                    && value.notificationAction.sourceActionID)
                if (!captured) { fail("real appearance failure has no Settings action"); return }
                previousInfo = {key: window.actionContextKey}
                window.toggleActions()
                activeAppearance.importFile("MISSING_THEME_FIXTURE")
                stage++
                break
            case 39:
                const latest = window.contextActions.find(value => value.id === captured.id)
                if (!latest || latest.notificationAction.revision === captured.notificationAction.revision) return
                if (!actionPanel.item.opened || window.actionContextKey !== previousInfo.key
                        || window.dispatchContextAction(captured, captured.context)) {
                    fail("notification update closed unrelated Actions or executed a stale action"); return
                }
                if (!actionPanel.item.invoke(latest) || actionPanel.item.opened) {
                    fail("Settings action did not close Actions before dispatch"); return
                }
                stage++
                break
            case 40:
                if (!window.settingsOpen || window.settingsWindow.page !== "appearance") return
                window.useFeedbackHost(window.settingsWindow)
                const settingsHost = window.settingsWindow
                const source = settingsHost.contextActions.find(value => value.notificationAction
                    && value.notificationAction.sourceActionID)
                if (!source || settingsHost.actionFooter.notificationAction.id !== source.id
                        || source.context !== settingsHost.actionContextKey) {
                    fail("Settings status lost its own captured source action"); return
                }
                if (settingsHost.dispatchContextAction(captured, captured.context)) {
                    fail("Settings accepted the launcher's captured notification action"); return
                }
                if (!settingsHost.dispatchContextAction(source, source.context)) {
                    fail("Settings rejected its current notification source action"); return
                }
                settings.requestNavigation({action: "close"})
                notifications.item.openDetails(notifications.item.currentEntry, window.searchContext.queryControl)
                stage++
                break
            case 41:
                if (!notifications.item.expanded || !notifications.item.expanded.metadata) return
                window.toggleActions()
                if (!actionPanel.item.opened || window.actionInputAllowed
                        || window.contextActions.some(value => !value.notificationAction)) {
                    fail("Details Actions lost input priority or exposed background actions"); return
                }
                captured = window.contextActions.find(value => value.notificationAction.id === "close")
                if (!actionPanel.item.invoke(captured) || notifications.item.expanded || actionPanel.item.opened) {
                    fail("Details close did not use shared Actions"); return
                }
                stage++
                break
            case 42:
                if (!window.searchContext.queryControl.activeFocus) return
                stage++
                break
            case 43:
                window.searchContext.submitQuery("Settings")
                stage++
                break
            case 44:
                if (window.searchInfo.loading || window.searchInfo.selected_provider !== "runix") return
                captured = window.contextActions.find(value => value.id === "configure-settings")
                if (!captured || !captured.enabled) return
                actionPanel.item.open()
                if (!actionPanel.item.opened) { fail("Settings Actions did not open"); return }
                stage++
                break
            case 45:
                window.searchContext.submitQuery("Settings stale target")
                stage++
                break
            case 46:
                if (window.searchInfo.loading) return
                if (window.dispatchContextAction(captured, captured.context) || window.settingsOpen) {
                    fail("stale Settings Configure action navigated"); return
                }
                window.searchContext.submitQuery("Settings")
                stage++
                break
            case 47:
                if (window.searchInfo.loading || window.searchInfo.selected_provider !== "runix") return
                captured = window.contextActions.find(value => value.id === "configure-settings")
                if (!captured) return
                actionPanel.item.open()
                if (!actionPanel.item.invoke(captured) || actionPanel.item.opened) {
                    fail("Settings Configure did not close Actions before navigation"); return
                }
                stage++
                break
            case 48:
                if (!window.settingsOpen) return
                if (window.settingsWindow.page !== "general") {
                    fail("Settings Configure did not resolve to General"); return
                }
                Qt.quit()
            }
        }
    }
}
`
