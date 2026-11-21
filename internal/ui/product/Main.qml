import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import QtQuick.Window

ApplicationWindow {
    id: window
    // Hosts only: the engine-owned controls retain native focus and editing.
    component Action: Loader {
        id: action
        property string text: ""
        property bool busy: false
        property bool primary: false
        property bool destructive: false
        signal clicked()
        sourceComponent: runixButtonComponent
        onLoaded: {
            item.text = Qt.binding(function() { return action.text })
            item.busy = Qt.binding(function() { return action.busy })
            item.font.bold = Qt.binding(function() { return action.primary })
            item.destructive = Qt.binding(function() { return action.destructive })
            item.clicked.connect(action.clicked)
        }
    }
    component Notice: RowLayout {
        id: notice
        property string text: ""
        property string hue: "blue"
        Layout.fillWidth: true
        visible: text.length > 0
        spacing: runixControlStyle.spacing
        Label {
            text: ({red: "!", yellow: "⚠", green: "✓", blue: "i"})[notice.hue] || "i"
            color: runixControlStyle.hueIcon(notice.hue)
            Layout.alignment: Qt.AlignTop
        }
        Label {
            Layout.fillWidth: true
            text: notice.text
            textFormat: Text.PlainText
            color: runixControlStyle.text
            wrapMode: Text.Wrap
        }
    }
    visible: false
    title: "runix"
    flags: Qt.Window | Qt.FramelessWindowHint
    onClosing: { updateConfirmationAvailability(false); Qt.quit() }
    property var launchInfo: ({busy: false})
    property bool shortcutStarted: false
    property bool shortcutStartupResolved: false
    property int searchResetSignal: 0
    property bool settingsOpen: false
    property bool onboarding: false
    property bool historyOpen: false
    property int historyRequestEpoch: -1
    property var pendingDesktopNotification: null
    function canRequestDesktopNotification() {
        return !onboarding && !shortcutInfo.recording && !confirmationActive && !nativePopupActive
            && !shortcutFormOpen && !launchInfo.busy && !notificationFocused
            && !(actionPanel.item && actionPanel.item.opened)
    }
    function requestDesktopNotification(id, revision) {
        if (!canRequestDesktopNotification()) return false
        const request = {id: id, revision: revision, epoch: actionEpoch}
        if (window.visible) {
            return notifications.item && notifications.item.openDesktopDetails(id, revision)
        }
        pendingDesktopNotification = request
        return true
    }
    function completeDesktopNotification() {
        const request = pendingDesktopNotification
        pendingDesktopNotification = null
        if (!request || request.epoch !== actionEpoch || !window.visible
                || !canRequestDesktopNotification()) return false
        return notifications.item && notifications.item.openDesktopDetails(request.id, request.revision)
    }

    readonly property var historyInfo: historyPanel.item ? historyPanel.item.info : ({})
    function canOpenHistory() {
        return window.visible && !historyOpen && !onboarding && !shortcutInfo.recording
            && !confirmationActive && !nativePopupActive && !shortcutFormOpen && !notificationFocused
    }
    function openNotificationsHistoryFromCommand() {
        if (!canOpenHistory() || historyRequestEpoch >= 0 && historyRequestEpoch !== actionEpoch) return false
        historyRequestEpoch = -1
        settingsOpen = false
        historyOpen = true
        return true
    }
    function requestNotificationsHistory() {
        if (!window.visible || historyOpen || onboarding || shortcutInfo.recording
                || confirmationActive || nativePopupActive || launchInfo.busy) return false
        if (notifications.item && notifications.item.expanded) notifications.item.closeDetails()
        if (shortcutFormOpen) return leaveShortcutForm("notifications-history")
        if (!canOpenHistory()) return false
        historyRequestEpoch = actionEpoch
        launchRepeater.itemAt(0).send({action: "notifications-history"})
        return true
    }
    function backFromHistory() {
        historyOpen = false
    }
    onHistoryOpenChanged: {
        actionEpoch++
        Qt.callLater(window.restoreFormOrSearchFocus)
    }
    property var shortcutInfo: ({busy: true, onboarding: false, available: false})
    property var searchContext: null
    property var calculatorContext: null
    property var selectedTarget: ({kind: "launchable"})
    readonly property var searchInfo: searchContext ? searchContext.info : ({})
    readonly property var calculatorInfo: calculatorContext && calculatorContext.state
        ? JSON.parse(calculatorContext.state.snapshot) : ({visible: false})
    readonly property var shortcutContext: shortcutPanel.count ? shortcutPanel.itemAt(0) : null
    readonly property var shortcutFormInfo: shortcutForm.item ? shortcutForm.item.info : ({active: false})
    readonly property bool shortcutFormOpen: !!shortcutFormInfo.active
    readonly property var shortcutDeletion: shortcutFormInfo.deletion || ({active: false, busy: false})
    readonly property string shortcutFormLabel: shortcutFormInfo.editing ? "Edit shortcut" : "Create shortcut"
    property var confirmationInfo: ({active: false})
    readonly property bool confirmationActive: !!confirmationInfo.active
        || !!confirmationDialog.item && confirmationDialog.item.active
    readonly property bool confirmationBlocked: onboarding || !!shortcutInfo.recording || notificationFocused
        || nativePopupActive && !confirmationActive
    property Item confirmationInvokingFocus: null
    property bool confirmationRestorePending: false
    property int confirmationFocusEpoch: 0
    onConfirmationBlockedChanged: updateConfirmationAvailability()
    onConfirmationActiveChanged: {
        updateConfirmationAvailability()
        if (!confirmationActive) Qt.callLater(function() {
            window.applySettingsRoute()
            window.restoreConfirmationFocus()
        })
    }
    function updateConfirmationAvailability(visible) {
        const bridge = confirmationBridge.itemAt(0)
        if (bridge) bridge.send({action: "availability",
            visible: visible === undefined ? window.visible : visible,
            allowed: !confirmationBlocked})
    }
    function usableFocus(item) {
        if (!item || item.Window.window !== window) return false
        for (let owner = item; owner; owner = owner.parent)
            if (!owner.visible || !owner.enabled) return false
        return true
    }
    function restoreConfirmationFocus() {
        if (!confirmationRestorePending || !window.visible || confirmationActive || nativePopupActive
                || shortcutInfo.recording || onboarding) return
        const target = usableFocus(confirmationInvokingFocus) ? confirmationInvokingFocus : null
        confirmationRestorePending = false
        confirmationInvokingFocus = null
        if (target) target.forceActiveFocus(Qt.TabFocusReason)
        else restoreFormOrSearchFocus()
    }
    function presentConfirmation() {
        if (!confirmationDialog.item) return
        if (!confirmationInfo.active || !window.visible) { confirmationDialog.item.dismiss(); return }
        if (confirmationDialog.item.inspect().id === confirmationInfo.id && confirmationDialog.item.active) return
        if (actionPanel.item && actionPanel.item.opened) actionPanel.item.close(true)
        confirmationInvokingFocus = window.activeFocusItem
        confirmationRestorePending = true
        confirmationFocusEpoch++
        confirmationDialog.item.present(confirmationInfo)
        launcher.query = confirmationDialog.item.cancelControl
    }
    function openShortcutFormFromCommand() {
        if (!window.visible || historyOpen || settingsOpen || onboarding || shortcutFormOpen || confirmationActive
                || nativePopupActive || !shortcutForm.item) return false
        shortcutForm.item.request("open")
        return shortcutFormOpen
    }
    function leaveShortcutForm(route) {
        if (confirmationActive || confirmationBlocked) return false
        if (actionPanel.item && actionPanel.item.opened) actionPanel.item.close(true)
        updateConfirmationAvailability()
        if (!shortcutFormOpen || shortcutFormInfo.busy) return false
        return shortcutForm.item.request("leave", {navigation: route || "back"})
    }
    function restoreFormOrSearchFocus() {
        launcher.query = confirmationActive && confirmationDialog.item ? confirmationDialog.item.cancelControl
            : shortcutFormOpen && shortcutForm.item ? shortcutForm.item.focusControl
            : historyOpen && historyPanel.item ? historyPanel.item.focusControl
            : settingsOpen ? backButton.item : searchContext ? searchContext.queryControl : null
        if (window.visible && !confirmationActive && !nativePopupActive && usableFocus(launcher.query))
            launcher.query.forceActiveFocus()
    }
    onShortcutFormOpenChanged: {
        actionEpoch++
        Qt.callLater(window.restoreFormOrSearchFocus)
    }
    property int actionEpoch: 0
    readonly property string actionSurface: notificationFocused ? "notification-details"
        : shortcutFormOpen ? "create-shortcut" : historyOpen ? "notifications-history"
        : settingsOpen ? (onboarding || settingsTab === "shortcut" ? "shortcut" : settingsTab) : "search"
    // Modal scrims opt into the guard; they remain above this nonmodal overlay.
    Overlay.modal: Rectangle {
        property bool runixModalGuard: true
        color: runixControlStyle.scrim
    }
    readonly property bool modalActive: {
        const children = Overlay.overlay ? Overlay.overlay.children : []
        for (const child of children) if (child.visible && child.runixModalGuard) return true
        return false
    }
    readonly property bool nativePopupActive: {
        const children = Overlay.overlay ? Overlay.overlay.children : []
        for (const child of children) if (child.visible) return true
        return false
    }
    readonly property bool notificationFocused: !!notifications.item
        && !!notifications.item.expanded
    readonly property bool actionInputAllowed: window.visible && !nativePopupActive && !notificationFocused
        && !confirmationActive && !shortcutInfo.recording
    readonly property bool contextualInputAllowed: window.visible && !nativePopupActive
        && !confirmationActive && !shortcutInfo.recording
    readonly property string actionContextKey: actionSurface + ":" + actionEpoch + ":" + (actionSurface === "notification-details"
        ? JSON.stringify([notifications.item.expanded.id, notifications.item.expanded.action_revision])
        : actionSurface === "search"
        ? JSON.stringify(selectedTarget.kind === "calculator"
            ? ["calculator", calculatorInfo.input_revision, calculatorInfo.result_revision]
            : ["launchable", searchInfo.selected_id, searchInfo.generation,
                searchInfo.applied_generation, searchInfo.loading])
        : actionSurface === "create-shortcut" ? JSON.stringify([shortcutFormInfo.instance,
            shortcutFormInfo.revision, shortcutFormInfo.busy, shortcutFormInfo.private_supported])
        : actionSurface === "notifications-history" ? (historyPanel.item ? historyPanel.item.actionRevision : "")
        : actionSurface === "general" ? (networkSettings.item ? networkSettings.item.actionRevision : "")
        : actionSurface === "appearance" ? (appearanceSettings.item ? appearanceSettings.item.actionRevision : "")
        : actionSurface === "calculator" ? (calculatorSettings.item ? calculatorSettings.item.actionRevision : "")
        : actionSurface === "shortcut" ? JSON.stringify([onboarding, shortcutInfo.saved, shortcutInfo.candidate,
                                                         shortcutInfo.can_save, shortcutInfo.recording]) : "")
    function action(id, label, enabled, busy, destructive, shortcut) {
        return {id: id, label: label, enabled: !!enabled, busy: !!busy, destructive: !!destructive,
                shortcut: shortcut || "", context: actionContextKey,
                busyLabel: actionSurface !== "search" ? "Working…"
                    : selectedTarget.kind === "calculator" ? "Updating…" : "Opening…"}
    }
    function notificationActions(entry, details, sourcesOnly) {
        if (!notifications.item || !entry) return []
        return notifications.item.actionsFor(entry, details).filter(function(value) {
            return !sourcesOnly || !!value.sourceActionID
        }).map(function(value) {
            return Object.assign({}, value, {id: "notification:" + entry.id + ":" + value.id,
                group: "Notifications", context: actionContextKey, notificationRevision: value.revision,
                notificationAction: value})
        })
    }
    readonly property var contextActions: {
        if (notificationFocused) return notificationActions(notifications.item.expanded, true, false)
        const values = baseContextActions
        if (historyOpen && historyPanel.item)
            return values.concat(notificationActions(historyPanel.item.selectedEntry, false, true))
        if (!onboarding && notifications.item)
            return values.concat(notificationActions(notifications.item.currentEntry, false, false))
        return values
    }
    readonly property var footerNotificationAction: {
        if (!notifications.item || notificationFocused || historyOpen) return null
        const values = notificationActions(notifications.item.currentEntry, false, true)
        return values.find(value => value.enabled && !value.busy) || null
    }
    readonly property var baseContextActions: {
        if (actionSurface === "notifications-history" && historyPanel.item)
            return historyPanel.item.contextActions.map(function(value) {
                return Object.assign({}, value, {context: actionContextKey, historyAction: value})
            })
        if (actionSurface === "create-shortcut")
            return [action("submit", "Submit", !shortcutFormInfo.busy
                && (!shortcutFormInfo.private || shortcutFormInfo.private_supported),
                shortcutFormInfo.busy, false, "Shift+Enter")]
        if (actionSurface === "search") {
            if (selectedTarget.kind === "calculator" && calculatorInfo.visible) {
                const eligible = calculatorInfo.copyable && calculatorContext
                const values = eligible ? [action("copy", "Copy answer", true, false, false, "↵"),
                    action("copy-expression", "Copy expression and answer", true),
                    action("put-answer", "Put answer in search", true)] : []
                if (calculatorInfo.currency) values.push(action("refresh-rates", "Update exchange rates",
                    !calculatorInfo.refresh_busy, !!calculatorInfo.refresh_busy))
                return values
            }
            if (!searchInfo.selected_id) return []
            const ready = searchInfo.activation_enabled && !searchInfo.loading
            const values = [action("primary", searchInfo.primary_action || "Open item",
                ready, launchInfo.busy, false, "↵")]
            if (searchInfo.selected_provider === "shortcut") {
                values.push(action("edit-shortcut", "Edit shortcut", ready,
                    launchInfo.busy || shortcutDeletion.busy))
                values.push(action("delete-shortcut", "Delete shortcut…", ready,
                    launchInfo.busy || shortcutDeletion.busy, true))
            }
            return values
        }
        if (actionSurface === "general" && networkSettings.item)
            return networkSettings.item.contextActions.map(function(value) {
                return Object.assign({}, value, {context: actionContextKey})
            })
        if (actionSurface === "appearance" && appearanceSettings.item)
            return appearanceSettings.item.contextActions.map(function(value) {
                return Object.assign({}, value, {context: actionContextKey})
            })
        if (actionSurface === "calculator" && calculatorSettings.item)
            return calculatorSettings.item.contextActions.map(function(value) {
                return Object.assign({}, value, {context: actionContextKey})
            })
        if (actionSurface === "shortcut" && shortcutContext) {
            const info = shortcutInfo, ready = !info.busy && !info.recording
            const values = [action("apply", onboarding ? "Save and continue" : "Save",
                ready && info.can_save, info.busy)]
            if (info.saved) values.push(action("remove", "Remove", ready, info.busy, true))
            values.push(action("check", "Check again", ready && info.check_again, info.busy))
            values.push(action("leave", onboarding ? "Not now" : "Back to applications", ready, false))
            return values
        }
        return [] // Browser settings commit immediately; there is no Submit transaction.
    }
    function dispatchContextAction(captured, key) {
        if (!captured || !contextualInputAllowed || key !== actionContextKey || captured.context !== key) return false
        const current = contextActions.find(function(value) { return value.id === captured.id })
        if (!current || !current.enabled || current.busy) return false
        if (captured.notificationAction) {
            if (!notifications.item || !current.notificationAction) return false
            const entry = notificationFocused ? notifications.item.expanded
                : historyOpen && historyPanel.item ? historyPanel.item.selectedEntry : notifications.item.currentEntry
            return notifications.item.dispatchFor(captured.notificationAction, entry)
        }
        if (actionSurface === "search" && selectedTarget.kind === "calculator") {
            if (onboarding || settingsOpen || !searchContext || !calculatorContext
                    || !calculatorInfo.visible) return false
            const operation = ({copy: "copy", "copy-expression": "copy-expression",
                "put-answer": "put-answer", "refresh-rates": "refresh-rates"})[current.id]
            if (!operation) return false
            calculatorContext.state.command = JSON.stringify({action: operation,
                input_revision: calculatorInfo.input_revision, result_revision: calculatorInfo.result_revision})
        } else if (actionSurface === "search") {
            if (onboarding || !searchContext) return false
            if (current.id === "primary")
                searchContext.activatePrimary({id: searchInfo.selected_id, generation: searchInfo.applied_generation})
            else if (shortcutForm.item && (current.id === "edit-shortcut" || current.id === "delete-shortcut")) {
                shortcutForm.item.request(current.id === "edit-shortcut" ? "open-edit" : "open-delete",
                    {target_id: searchInfo.selected_id, generation: searchInfo.applied_generation})
            } else return false
        } else if (actionSurface === "create-shortcut" && shortcutForm.item) {
            shortcutForm.item.submit()
        } else if (actionSurface === "notifications-history" && historyPanel.item) {
            return historyPanel.item.dispatchCaptured(captured.historyAction)
        } else if (actionSurface === "general" && networkSettings.item) {
            return networkSettings.item.dispatchAction(current.id)
        } else if (actionSurface === "appearance" && appearanceSettings.item) {
            return appearanceSettings.item.dispatchAction(current.id)
        } else if (actionSurface === "calculator" && calculatorSettings.item) {
            return calculatorSettings.item.dispatchAction(current.id)
        } else if (actionSurface === "shortcut") {
            if (current.id === "leave") {
                shortcutRequest("cancel")
                if (onboarding) shortcutRequest("skip")
                else settingsOpen = false
            } else shortcutRequest(current.id)
        } else return false
        return true
    }
    function toggleActions() {
        if (actionPanel.item && contextualInputAllowed && !onboarding && contextActions.length)
            actionPanel.item.toggle()
    }
    Shortcut {
        sequence: "Alt+A"
        context: Qt.WindowShortcut
        autoRepeat: false
        enabled: window.contextualInputAllowed && !window.onboarding && window.contextActions.length > 0
        onActivated: window.toggleActions()
    }
    Shortcut {
        sequences: ["Shift+Return", "Shift+Enter"]
        context: Qt.WindowShortcut
        autoRepeat: false
        enabled: window.shortcutFormOpen && window.actionInputAllowed
            && !(actionPanel.item && actionPanel.item.opened)
        onActivated: window.dispatchContextAction(window.contextActions[0], window.actionContextKey)
    }
    function shortcutRequest(action) {
        const panel = shortcutPanel.itemAt(0)
        if (panel) panel.request(action)
    }
    function startShortcutSetup() {
        if (shortcutStarted) return
        shortcutStarted = true
        shortcutRequest("startup")
    }
    function openSettingsFromCommand() {
        if (historyOpen || shortcutFormOpen || confirmationActive || nativePopupActive) return false
        if (!window.visible || window.settingsOpen || window.onboarding) return false
        window.settingsOpen = true
        window.shortcutRequest("refresh")
        return true
    }
    property string pendingSettingsRoute: ""
    property bool focusScaleOnLoad: false
    function requestSettingsRoute(section) {
        if (!["settings", "general", "appearance", "shortcut", "browser", "calculator"].includes(section)
                || window.shortcutInfo.recording
                || confirmationActive || nativePopupActive) return false
        if (window.shortcutStartupResolved && window.onboarding) return false
        if (shortcutFormOpen) return leaveShortcutForm(section)
        pendingSettingsRoute = section === "settings" ? "general" : section
        applySettingsRoute()
        return true
    }
    function applySettingsRoute() {
        if (!pendingSettingsRoute || !shortcutStartupResolved || onboarding || confirmationActive) return
        if (pendingSettingsRoute === "notifications-history" && nativePopupActive) return
        const section = pendingSettingsRoute
        pendingSettingsRoute = ""
        if (section === "notifications-history") {
            requestNotificationsHistory()
            return
        }
        shortcutRequest("cancel")
        historyOpen = false
        settingsTab = section
        focusScaleOnLoad = section === "appearance"
        settingsOpen = true
        shortcutRequest("refresh")
        Qt.callLater(function() {
            if (!window.confirmationActive && window.visible && section === "appearance" && appearanceSettings.item) {
                focusScaleOnLoad = false
                appearanceSettings.item.focusScale()
            }
        })
    }
    onShortcutStartupResolvedChanged: Qt.callLater(window.applySettingsRoute)
    onOnboardingChanged: { actionEpoch++; Qt.callLater(window.applySettingsRoute) }
    function backFromSettings() {
        if (!window.onboarding) window.searchResetSignal++
        window.settingsOpen = false
    }
    property string settingsTab: "general"
    onSettingsOpenChanged: { actionEpoch++; if (!settingsOpen) shortcutRequest("cancel") }
    onSettingsTabChanged: { actionEpoch++; if (settingsTab !== "shortcut") shortcutRequest("cancel") }
    onNativePopupActiveChanged: if (!nativePopupActive) Qt.callLater(window.applySettingsRoute)
    onVisibleChanged: {
        if (visible) Qt.callLater(window.completeDesktopNotification)
        if (!visible) { shortcutRequest("cancel"); confirmationInvokingFocus = null }
        if (!visible && pendingSettingsRoute === "notifications-history") pendingSettingsRoute = ""
        updateConfirmationAvailability()
        if (!visible && confirmationDialog.item) confirmationDialog.item.dismiss()
    }
    Repeater {
        id: launchRepeater
        model: launchState
        delegate: Item {
            readonly property var info: JSON.parse(model.snapshot)
            onInfoChanged: {
                window.launchInfo = info
                if (!info.busy) window.historyRequestEpoch = -1
            }
            function send(command) { model.command = JSON.stringify(command) }
            Connections {
                target: window
                function onVisibleChanged() { send({action: "visibility", visible: window.visible}) }
            }
        }
    }
    readonly property color themeForeground: activeAppearance.foregrounds.primary
    readonly property color themeSurface: activeAppearance.surfaces.b0
    palette.window: themeSurface
    palette.windowText: themeForeground
    palette.text: themeForeground
    palette.buttonText: themeForeground
    palette.placeholderText: activeAppearance.foregrounds.placeholder
    palette.base: activeAppearance.surfaces.b1
    palette.button: themeSurface
    palette.highlight: activeAppearance.surfaces.selection
    palette.highlightedText: activeAppearance.foregrounds["selected-text"]
    background: Rectangle {
        gradient: Gradient {
            GradientStop { position: 0; color: activeAppearance.surfaces.b0 }
            GradientStop { position: 0.7; color: activeAppearance.surfaces.b1 }
            GradientStop { position: 1; color: activeAppearance.surfaces.b1 }
        }
    }
    Component.onCompleted: {
        const geometry = geometryCommands.itemAt(0).info
        windowPolicy.compositorPlacement = geometry.compositor_placement
        windowPolicy.savedSize = Qt.size(geometry.width, geometry.height)
        windowPolicy.attach(window)
        launcher.window = window
        if (!launcherStartHidden) window.show()
        Qt.callLater(window.startShortcutSetup)
    }
    function requestVisibility(command) { visibilityCommand.itemAt(0).request(command) }
    Repeater {
        id: visibilityCommand
        model: launcherCommands
        delegate: Item { function request(command) { model.command = command } }
    }
    Shortcut {
        sequence: "Escape"
        autoRepeat: false
        enabled: !window.shortcutInfo.recording && !window.nativePopupActive && !window.confirmationActive
        onActivated: {
            if (window.shortcutInfo.recording) return
            if (actionPanel.item && actionPanel.item.opened) { actionPanel.item.close(); return }
            if (notifications.item && notifications.item.closeFocusedDetails()) return
            if (window.historyOpen) { window.backFromHistory(); return }
            if (window.shortcutFormOpen) { window.leaveShortcutForm(null); return }
            if (window.settingsOpen && !window.onboarding) {
                window.backFromSettings()
                return
            }
            window.requestVisibility("hide")
        }
    }
    Repeater {
        id: geometryCommands
        model: windowGeometry
        delegate: Item {
            readonly property var info: JSON.parse(model.snapshot)
            property size rememberedSize: Qt.size(info.width, info.height)
            property bool placementPending: false
            function request(action) {
                model.command = JSON.stringify({action: action,
                    width: action === "reset" ? 640 : action === "place"
                        ? windowPolicy.constrainedSize.width : window.width,
                    height: action === "reset" ? 420 : action === "place"
                        ? windowPolicy.constrainedSize.height : window.height,
                    visible: window.visible})
            }
            onInfoChanged: {
                if (info.reset > 0) {
                    rememberedSize = Qt.size(640, 420)
                    windowPolicy.savedSize = Qt.size(640, 420)
                    windowPolicy.applySize()
                }
            }
            Connections {
                target: window
                function onVisibleChanged() {
                    if (!window.visible) return
                    windowPolicy.savedSize = rememberedSize
                    windowPolicy.applySize()
                    placementPending = true
                }
                // Before mapping, QWindow can still report the screen's rounded DPR.
                function onFrameSwapped() {
                    if (!placementPending || !window.visible) return
                    placementPending = false
                    request("place")
                }
            }
            Timer {
                interval: 500
                running: window.visible && !placementPending
                repeat: true
                onTriggered: {
                    rememberedSize = Qt.size(window.width, window.height)
                    request("observe")
                }
            }
        }
    }
    ColumnLayout {
        anchors.fill: parent
        anchors.margins: 16
        spacing: 8
        RowLayout {
            visible: window.historyOpen || window.shortcutFormOpen || window.settingsOpen || window.onboarding
            // History and shortcut forms retain the invoking search; ordinary Settings resets it.
            Label {
                text: window.historyOpen ? "Notifications History"
                    : window.shortcutFormOpen ? window.shortcutFormLabel
                    : window.onboarding ? "Shortcut setup" : "Settings"
                font.pixelSize: 20
                Layout.fillWidth: true
                MouseArea { anchors.fill: parent; onPressed: windowPolicy.startMove() }
            }
            Action {
                text: "Back"
                id: backButton
                objectName: "settings-back"
                visible: window.historyOpen || window.shortcutFormOpen || (window.settingsOpen && !window.onboarding)
                enabled: !window.shortcutFormOpen || !window.shortcutFormInfo.busy
                onClicked: window.historyOpen ? window.backFromHistory()
                    : window.shortcutFormOpen ? window.leaveShortcutForm(null) : window.backFromSettings()
            }
        }
        GridLayout {
            visible: window.settingsOpen && !window.onboarding
            Layout.fillWidth: true
            columns: width >= 800 ? 2 : 1
            Flow {
                Layout.fillWidth: true
                spacing: runixControlStyle.spacing
                Action {
                    objectName: "settings-general"
                    text: "General"
                    primary: window.settingsTab === "general"
                    onClicked: window.settingsTab = "general"
                }
                Action {
                    objectName: "settings-appearance"
                    text: "Appearance"
                    primary: window.settingsTab === "appearance"
                    onClicked: window.settingsTab = "appearance"
                }
                Action {
                    objectName: "settings-shortcut"
                    text: "Keyboard shortcut"
                    primary: window.settingsTab === "shortcut"
                    onClicked: window.settingsTab = "shortcut"
                }
                Action {
                    objectName: "settings-browser"
                    text: "Browser"
                    primary: window.settingsTab === "browser"
                    onClicked: window.settingsTab = "browser"
                }
                Action {
                    objectName: "settings-calculator"
                    text: "Calculator"
                    primary: window.settingsTab === "calculator"
                    onClicked: window.settingsTab = "calculator"
                }
            }
            Action {
                objectName: "settings-window-reset"
                Layout.alignment: Qt.AlignRight
                text: "Reset window layout"
                onClicked: geometryCommands.itemAt(0).request("reset")
            }
        }
        Loader {
            id: historyPanel
            objectName: "notifications-history-panel"
            Layout.fillWidth: true
            Layout.fillHeight: true
            visible: window.historyOpen
            sourceComponent: runixHistoryComponent
            onLoaded: {
                item.interactionActive = Qt.binding(function() { return window.visible && window.historyOpen })
                item.inputAllowed = Qt.binding(function() { return window.actionInputAllowed })
                item.detailsRequested.connect(function(entry, control) {
                    if (window.actionInputAllowed && notifications.item)
                        notifications.item.openDetails(entry, control)
                })
            }
        }
        Loader {
            id: networkSettings
            objectName: "settings-network-panel"
            Layout.fillWidth: true
            Layout.fillHeight: true
            visible: window.settingsOpen && !window.onboarding && window.settingsTab === "general"
            sourceComponent: visible ? runixNetworkSettingsComponent : null
            onItemChanged: window.actionEpoch++
            onLoaded: {
                item.footerControl = Qt.binding(function() {
                    return contextFooter.item ? contextFooter.item.primaryControl : null
                })
                item.interactionActive = Qt.binding(function() { return window.visible && networkSettings.visible })
            }
        }
        Loader {
            id: appearanceSettings
            objectName: "settings-appearance-panel"
            Layout.fillWidth: true
            Layout.fillHeight: true
            visible: window.settingsOpen && !window.onboarding && window.settingsTab === "appearance"
            sourceComponent: visible ? runixAppearanceSettingsComponent : null
            onItemChanged: window.actionEpoch++
            onLoaded: {
                item.footerControl = Qt.binding(function() {
                    return contextFooter.item ? contextFooter.item.primaryControl : null
                })
                if (window.focusScaleOnLoad) {
                    window.focusScaleOnLoad = false
                    Qt.callLater(function() {
                        if (window.visible && !window.confirmationActive && appearanceSettings.item)
                            appearanceSettings.item.focusScale()
                    })
                }
            }
        }
        Loader {
            id: browserSettings
            objectName: "settings-browser-panel"
            Layout.fillWidth: true
            Layout.fillHeight: true
            visible: window.settingsOpen && !window.onboarding && window.settingsTab === "browser"
            sourceComponent: visible ? runixBrowserSettingsComponent : null
        }
        Loader {
            id: calculatorSettings
            objectName: "settings-calculator-panel"
            Layout.fillWidth: true
            Layout.fillHeight: true
            visible: window.settingsOpen && !window.onboarding && window.settingsTab === "calculator"
            sourceComponent: visible ? runixCalculatorSettingsComponent : null
            onLoaded: {
                item.calculatorInfo = Qt.binding(function() { return window.calculatorInfo.settings })
                item.availabilityStatus = Qt.binding(function() {
                    return window.calculatorInfo.availability ? window.calculatorInfo.availability.Status : "not-loaded"
                })
                item.footerControl = Qt.binding(function() {
                    return contextFooter.item ? contextFooter.item.primaryControl : null
                })
                item.request.connect(function(operation, interval) {
                    calculatorContext.state.command = JSON.stringify({
                        action: operation === "refresh-rates" ? "settings-refresh-rates" : operation,
                        interval: interval, settings_revision: window.calculatorInfo.settings.revision})
                })
            }
            onVisibleChanged: updateActive()
            function updateActive() {
                if (calculatorContext && calculatorContext.state)
                    calculatorContext.state.command = JSON.stringify({action: "settings-active",
                        active: visible && window.visible})
            }
            Connections {
                target: window
                function onVisibleChanged() { calculatorSettings.updateActive() }
            }
        }
        Loader {
            id: shortcutForm
            objectName: "shortcut-form-panel"
            Layout.fillWidth: true
            Layout.fillHeight: true
            visible: window.shortcutFormOpen
            sourceComponent: runixShortcutFormComponent
            onLoaded: {
                item.footerControl = Qt.binding(function() {
                    return contextFooter.item ? contextFooter.item.primaryControl : null
                })
                item.interactionActive = Qt.binding(function() {
                    return window.visible && shortcutForm.visible && !window.confirmationActive && !window.nativePopupActive
                })
                item.navigationRequested.connect(function(route) {
                    if (route === "back") return
                    if (route === "notifications-history") {
                        window.pendingSettingsRoute = route
                        window.applySettingsRoute()
                        return
                    }
                    window.pendingSettingsRoute = route === "settings" ? "general" : route
                    window.applySettingsRoute()
                })
            }
            onVisibleChanged: {
                if (visible && item) Qt.callLater(window.restoreFormOrSearchFocus)
            }
        }
        Repeater {
            id: shortcutPanel
            model: shortcutState
            delegate: ColumnLayout {
                id: shortcuts
                Layout.fillWidth: true
                Layout.fillHeight: true
                spacing: runixControlStyle.spacing
                visible: window.settingsOpen && (window.onboarding || window.settingsTab === "shortcut")
                readonly property var info: JSON.parse(model.snapshot)
                readonly property var focusControl: window.onboarding ? onboardingSkip.item : backButton.item
                function record() { request(info.recording ? "cancel" : "record") }
                function request(action) { model.command = JSON.stringify({action: action}) }
                function savedStatus(value) {
                    switch (value) {
                    case "active": return "Ready to use"
                    case "inactive": return "Saved, but not active"
                    case "unassigned": return "No shortcut saved"
                    case "conflict": return "Also used by another shortcut"
                    case "degraded": return "Could not check the shortcut"
                    default: return "Checking..."
                    }
                }
                function candidateStatus(value) {
                    return value === "owned" || value === "active" ? "Assigned to runix" : "Recorded; checked when you save"
                }
                onInfoChanged: {
                    const wasOnboarding = window.onboarding
                    window.shortcutInfo = info
                    if (window.shortcutStarted && !info.busy) window.shortcutStartupResolved = true
                    window.onboarding = !!info.onboarding
                    if (window.onboarding) window.settingsOpen = true
                    if (info.completed && !info.onboarding && wasOnboarding) {
                        window.settingsOpen = false
                    }
                }
                ScrollView {
                    id: shortcutScroll
                    Layout.fillWidth: true
                    Layout.fillHeight: true
                    ScrollBar.vertical: runixScrollBarComponent.createObject(null)
                    background: Item {}
                    clip: true
                    contentWidth: availableWidth
                    contentHeight: shortcutContent.implicitHeight + runixControlStyle.spacing
                ColumnLayout {
                    id: shortcutContent
                    x: 4
                    y: 4
                    width: Math.max(0, shortcutScroll.availableWidth - 8)
                    spacing: runixControlStyle.formRowSpacing
                    Label {
                        text: window.onboarding ? "Set up your shortcut" : "Keyboard shortcut"
                        font.pixelSize: runixControlStyle.headingSize
                    }
                    Label {
                        Layout.fillWidth: true
                        text: "Show or hide runix"
                        font.bold: true
                    }
                    Label {
                        Layout.fillWidth: true
                        text: "Saved: " + (shortcuts.info.saved_label || "Not assigned")
                            + " · " + shortcuts.savedStatus(shortcuts.info.status)
                        textFormat: Text.PlainText
                        wrapMode: Text.Wrap
                    }
                    Notice {
                        text: shortcuts.info.error || ""
                        hue: "red"
                    }
                    Label {
                        Layout.fillWidth: true
                        text: "The shortcut works while runix is running, even with the window hidden. "
                            + "Quit disables it until you start runix again."
                        color: runixControlStyle.secondary
                        wrapMode: Text.Wrap
                    }
                    Loader {
                        objectName: "shortcut-autostart"
                        Layout.fillWidth: true
                        sourceComponent: runixCheckBoxComponent
                        onLoaded: {
                            item.text = "Start at login"
                            item.checked = Qt.binding(function() {
                                return !!shortcuts.info.autostart && shortcuts.info.autostart.enabled
                            })
                            item.enabled = Qt.binding(function() { return !shortcuts.info.busy && !shortcuts.info.recording })
                            item.toggled.connect(function() {
                                shortcuts.request(item.checked ? "autostart-on" : "autostart-off")
                            })
                        }
                    }
                    Label {
                        Layout.fillWidth: true
                        text: "Start runix hidden through XDG autostart. Your session must run XDG autostart entries. "
                            + "Saving a shortcut does not enable this. Remove duplicate runix startup lines yourself."
                        color: runixControlStyle.secondary
                        wrapMode: Text.Wrap
                    }
                    Notice {
                        text: shortcuts.info.autostart ? shortcuts.info.autostart.error || "" : ""
                        hue: "red"
                    }
                    Pane {
                        Layout.fillWidth: true
                        padding: 10
                        background: Item {
                            Rectangle {
                                anchors.fill: parent
                                radius: runixControlStyle.radius
                                color: runixControlStyle.button
                                border.width: 1
                                border.color: shortcuts.info.recorder_error || shortcuts.info.candidate_error
                                    ? runixControlStyle.error : runixControlStyle.separator
                            }
                            Rectangle {
                                anchors.fill: parent
                                anchors.margins: -2
                                radius: runixControlStyle.radius + 2
                                color: "transparent"
                                border.width: shortcuts.info.recording ? 2 : 0
                                border.color: runixControlStyle.focus
                            }
                        }
                        Label {
                            width: parent.width
                            text: shortcuts.info.recording ? "Press a key combination. Press Escape to cancel."
                                : shortcuts.info.candidate ? "New shortcut: " + shortcuts.info.candidate_label
                                    + " · " + shortcuts.candidateStatus(shortcuts.info.candidate_status)
                                : "Press Record shortcut, then press a key. You can hold Ctrl, Alt, Shift, or Super."
                            textFormat: Text.PlainText
                            color: runixControlStyle.text
                            wrapMode: Text.Wrap
                        }
                    }
                    Action {
                        objectName: "shortcut-record"
                        text: shortcuts.info.recording ? "Cancel recording" : "Record shortcut"
                        enabled: shortcuts.info.recording || (!shortcuts.info.busy && shortcuts.info.available)
                        onClicked: shortcuts.record()
                        onLoaded: item.activeFocusChanged.connect(function() {
                            if (!item.activeFocus) return
                            const view = shortcutScroll.contentItem
                            const point = item.mapToItem(view.contentItem, 0, 0)
                            view.contentY = Math.max(0, Math.min(point.y,
                                Math.max(0, view.contentHeight - view.height)))
                        })
                    }
                    Notice {
                        text: shortcuts.info.recorder_error || shortcuts.info.candidate_error || ""
                        hue: "red"
                    }
                    Label {
                        Layout.fillWidth: true
                        text: "Shortcuts use key symbols, not physical positions. The compositor decides how they match "
                            + "across layouts. Recording uses the active layout's unshifted symbol. "
                            + "Other apps' bindings that bypass shortcut inhibition cannot be suppressed."
                        color: runixControlStyle.secondary
                        wrapMode: Text.Wrap
                    }
                    Label {
                        visible: !!shortcuts.info.busy
                        text: "◌ Checking or saving shortcut..."
                        color: runixControlStyle.loader
                    }
                }
                }
                // Onboarding owns its input guard; it is not a background form Actions context.
                RowLayout {
                    visible: window.onboarding
                    Layout.fillWidth: true
                    Action {
                        text: "Save and continue"
                        busy: shortcuts.info.busy
                        enabled: !shortcuts.info.busy && !shortcuts.info.recording && shortcuts.info.can_save
                        onClicked: window.dispatchContextAction(window.contextActions[0], window.actionContextKey)
                    }
                    Item { Layout.fillWidth: true }
                    Action {
                        id: onboardingSkip
                        text: "Not now"
                        enabled: !shortcuts.info.busy && !shortcuts.info.recording
                        onClicked: {
                            const action = window.contextActions.find(function(value) { return value.id === "leave" })
                            window.dispatchContextAction(action, window.actionContextKey)
                        }
                    }
                }
            }
        }
        Repeater {
            model: catalogState
            delegate: ColumnLayout {
                id: catalog
                Layout.fillWidth: true
                Layout.fillHeight: true
                visible: window.actionSurface === "search"
                readonly property bool loading: model.loading
                Repeater {
                    model: searchState
                    delegate: ColumnLayout {
                        id: search
                        objectName: "search-state"
                        Layout.fillWidth: true
                        Layout.fillHeight: true
                        readonly property var info: JSON.parse(model.snapshot)
                        Component.onCompleted: window.searchContext = search
                        Component.onDestruction: { if (window.searchContext === search) window.searchContext = null }
                        property int consumedReplacementRevision: 0
                        property int consumedInitialResultRevision: -1
                        property int deliberateMoveRevision: -1
                        function observeCalculator() {
                            const info = window.calculatorInfo
                            if (info.replacement_revision > consumedReplacementRevision) {
                                consumedReplacementRevision = info.replacement_revision
                                const replacement = info.replacement_text || ""
                                search.submitQuery(replacement)
                                if (query.item) query.item.cursorPosition = replacement.length
                                return
                            }
                            if (info.visible && info.initial_selection
                                    && consumedInitialResultRevision !== info.result_revision) {
                                consumedInitialResultRevision = info.result_revision
                                if (deliberateMoveRevision !== calculatorInputRevision)
                                    window.selectedTarget = {kind: "calculator"}
                            } else if (!info.visible && info.status !== "loading"
                                    && window.selectedTarget.kind === "calculator") {
                                window.selectedTarget = {kind: "launchable"}
                                if (results.item && results.item.info.selected_index < 0) results.item.select(0)
                            }
                        }
                        property int calculatorInputRevision: 0
                        readonly property bool calculatorActive: window.visible && catalog.visible
                            && window.actionSurface === "search" && !window.onboarding
                        onCalculatorActiveChanged: updateCalculatorActive()
                        function submitQuery(text) {
                            calculatorInputRevision++
                            window.selectedTarget = {kind: "launchable"}
                            if (calculatorContext && calculatorContext.state)
                                calculatorContext.state.command = JSON.stringify({action: "query", text: text,
                                    input_revision: calculatorInputRevision})
                            model.command = JSON.stringify({op: "query", text: text})
                        }
                        function moveSelection(delta) {
                            if (!window.actionInputAllowed) return
                            deliberateMoveRevision = calculatorInputRevision
                            markSelectionMoved()
                            if (selectedTarget.kind === "calculator") {
                                if (delta > 0) {
                                    window.selectedTarget = {kind: "launchable"}
                                    if (results.item) results.item.select(0)
                                }
                            } else if (results.item) results.item.move(delta)
                        }
                        function markSelectionMoved() {
                            if (!calculatorContext || !calculatorContext.state) return
                            calculatorContext.state.command = JSON.stringify({action: "selection-moved",
                                input_revision: calculatorInputRevision,
                                result_revision: calculatorInfo.result_revision})
                        }
                        function updateCalculatorActive() {
                            if (!calculatorContext || !calculatorContext.state) return
                            calculatorContext.state.command = JSON.stringify({action: "active",
                                active: calculatorActive})
                        }
                        Connections {
                            target: window
                            function onCalculatorInfoChanged() { search.observeCalculator() }
                            function onCalculatorContextChanged() { search.updateCalculatorActive() }
                            function onVisibleChanged() { search.updateCalculatorActive() }
                            function onActionSurfaceChanged() { search.updateCalculatorActive() }
                            function onOnboardingChanged() { search.updateCalculatorActive() }
                        }
                        function activatePrimary(target) {
                            if (selectedTarget.kind === "calculator") {
                                if (actionInputAllowed && calculatorContext && calculatorInfo.copyable
                                        && calculatorInfo.input_revision === calculatorInputRevision)
                                    calculatorContext.state.command = JSON.stringify({action: "copy",
                                        input_revision: calculatorInfo.input_revision,
                                        result_revision: calculatorInfo.result_revision})
                                else if (actionInputAllowed && calculatorInfo.visible && !calculatorInfo.copyable
                                        && contextActions.length)
                                    window.dispatchContextAction(contextActions[0], actionContextKey)
                            } else if (actionInputAllowed && results.item) results.item.activate(target)
                        }
                        function activateCalculator(captured) {
                            if (!captured || !actionInputAllowed || selectedTarget.kind !== "calculator" || !calculatorContext
                                    || !calculatorInfo.visible || !calculatorInfo.copyable
                                    || captured.input_revision !== calculatorInfo.input_revision
                                    || captured.input_revision !== calculatorInputRevision
                                    || captured.result_revision !== calculatorInfo.result_revision) return
                            calculatorContext.state.command = JSON.stringify({action: "copy",
                                input_revision: captured.input_revision, result_revision: captured.result_revision})
                        }
                        readonly property Item queryControl: query.item
                        Item {
                            Layout.fillWidth: true
                            implicitHeight: runixControlStyle.spacing
                            MouseArea {
                                anchors.fill: parent
                                onPressed: windowPolicy.startMove()
                            }
                        }
                        function resetSearch() {
                            model.command = JSON.stringify({op: "reset"})
                            calculatorInputRevision++
                            window.selectedTarget = {kind: "launchable"}
                            if (calculatorContext && calculatorContext.state)
                                calculatorContext.state.command = JSON.stringify({action: "query", text: "",
                                    input_revision: calculatorInputRevision})
                        }
                        Loader {
                            id: query
                            objectName: "search-query"
                            Layout.fillWidth: true
                            sourceComponent: runixTextFieldComponent
                            onLoaded: {
                                item.search = true
                                item.placeholderText = "Search applications, shortcuts and commands…"
                                item.Accessible.name = "Search applications, shortcuts and commands"
                                item.text = Qt.binding(function() { return search.info.query || "" })
                                item.textEdited.connect(function() { search.submitQuery(item.text) })
                                item.Keys.upPressed.connect(function(event) {
                                    search.moveSelection(-1)
                                    event.accepted = true
                                })
                                item.Keys.downPressed.connect(function(event) {
                                    search.moveSelection(1)
                                    event.accepted = true
                                })
                                function activate(event) {
                                    if (!event.isAutoRepeat) search.activatePrimary()
                                    event.accepted = true
                                }
                                item.Keys.returnPressed.connect(activate)
                                item.Keys.enterPressed.connect(activate)
                                item.Keys.pressed.connect(function(event) {
                                    if (!results.item) return
                                    if (event.key === Qt.Key_PageDown || event.key === Qt.Key_PageUp) {
                                        search.moveSelection(event.key === Qt.Key_PageDown ? 6 : -6)
                                        event.accepted = true
                                    }
                                })
                                updateFocus()
                            }
                            function updateFocus() {
                                launcher.query = window.confirmationActive && confirmationDialog.item
                                    ? confirmationDialog.item.cancelControl
                                    : window.shortcutFormOpen && shortcutForm.item ? shortcutForm.item.focusControl
                                    : window.historyOpen && historyPanel.item ? historyPanel.item.focusControl
                                    : window.settingsOpen ? (window.onboarding && shortcutPanel.itemAt(0)
                                        ? shortcutPanel.itemAt(0).focusControl : backButton.item) : item
                                if (window.visible && !window.confirmationActive && !window.nativePopupActive
                                        && window.usableFocus(launcher.query)) launcher.query.forceActiveFocus()
                            }
                            Connections {
                                target: window
                                function onSearchResetSignalChanged() { search.resetSearch() }
                                function onSettingsOpenChanged() { query.updateFocus() }
                                function onHistoryOpenChanged() { query.updateFocus() }
                                function onOnboardingChanged() { query.updateFocus() }
                            }
                        }
                        Repeater {
                            model: calculatorState
                            delegate: Loader {
                                id: calculatorCard
                                objectName: "calculator-card"
                                Layout.fillWidth: true
                                visible: !!window.calculatorInfo.visible
                                sourceComponent: runixCalculatorCardComponent
                                onLoaded: {
                                    item.state = model
                                    item.selected = Qt.binding(function() { return window.selectedTarget.kind === "calculator" })
                                    item.moved.connect(search.moveSelection)
                                    item.activated.connect(search.activateCalculator)
                                    item.selectionRequested.connect(function() {
                                        search.deliberateMoveRevision = search.calculatorInputRevision
                                        search.markSelectionMoved()
                                        window.selectedTarget = {kind: "calculator"}
                                    })
                                    window.calculatorContext = {state: model}
                                    search.updateCalculatorActive()
                                }
                                Component.onDestruction: {
                                    if (window.calculatorContext && window.calculatorContext.state === model)
                                        window.calculatorContext = null
                                }
                            }
                        }
                        Loader {
                            id: results
                            objectName: "search-results"
                            Layout.fillWidth: true
                            Layout.fillHeight: true
                            sourceComponent: resultListComponent
                            onLoaded: {
                                item.state = model
                                item.visible = Qt.binding(function() {
                                    return !window.calculatorInfo.visible || results.item.info.count > 0
                                })
                                item.providerLoading = Qt.binding(function() { return catalog.loading })
                                item.selectionVisible = Qt.binding(function() {
                                    return window.selectedTarget.kind === "launchable"
                                })
                                item.onMoveBoundary = function(delta) {
                                    if (delta < 0 && calculatorInfo.visible) {
                                        search.deliberateMoveRevision = search.calculatorInputRevision
                                        search.markSelectionMoved()
                                        window.selectedTarget = {kind: "calculator"}
                                        return true
                                    }
                                    return false
                                }
                                item.onPointerSelection = function() {
                                    search.deliberateMoveRevision = search.calculatorInputRevision
                                    search.markSelectionMoved()
                                    window.selectedTarget = {kind: "launchable"}
                                }
                            }
                        }
                    }
                }
            }
        }
        Loader {
            id: contextFooter
            objectName: "context-footer"
            Layout.fillWidth: true
            Layout.preferredHeight: 36
            sourceComponent: runixActionFooterComponent
            onLoaded: {
                item.notificationEntry = Qt.binding(function() {
                    return notifications.item ? notifications.item.currentEntry : null
                })
                item.notificationProgress = Qt.binding(function() {
                    return notifications.item ? notifications.item.progress : -1
                })
                item.notificationAllowed = Qt.binding(function() {
                    return !!notifications.item && notifications.item.toastAllowed
                })
                item.reducedMotion = Qt.binding(function() {
                    return !!notifications.item && notifications.item.reducedMotion
                })
                item.notificationOpened.connect(function() { if (notifications.item) notifications.item.focusNotifications() })
                item.notificationReadingChanged.connect(function(reading) {
                    if (notifications.item) notifications.item.reading(reading)
                })
                item.contextLabel = Qt.binding(function() {
                    return window.shortcutFormOpen ? window.shortcutFormLabel : ""
                })
                item.contextIcon = Qt.binding(function() {
                    return window.shortcutFormOpen ? shortcutFormIcon : ""
                })
                item.actions = Qt.binding(function() { return window.notificationFocused ? [] : window.baseContextActions })
                item.actionsAvailable = Qt.binding(function() { return window.contextActions.length > 0 })
                item.notificationAction = Qt.binding(function() { return window.footerNotificationAction })
                item.notificationTriggered.connect(function(action) {
                    window.dispatchContextAction(action, action.context)
                })
                item.allowed = Qt.binding(function() { return window.actionInputAllowed && !window.onboarding })
                item.toggleAllowed = Qt.binding(function() { return window.contextualInputAllowed && !window.onboarding })
                item.primaryObjectName = Qt.binding(function() {
                    return window.actionSurface === "search" ? "search-primary-action" : "context-primary-action"
                })
                item.triggered.connect(function(action) { window.dispatchContextAction(action, action.context) })
                item.toggleRequested.connect(window.toggleActions)
            }
        }
    }
    Loader {
        id: actionPanel
        objectName: "context-actions-panel"
        anchors.fill: parent
        z: 50
        sourceComponent: runixActionPanelComponent
        onLoaded: {
            item.actions = Qt.binding(function() { return window.contextActions })
            item.contextKey = Qt.binding(function() { return window.actionContextKey })
            item.allowed = Qt.binding(function() { return window.contextualInputAllowed && !window.onboarding })
            item.fallbackFocus = Qt.binding(function() {
                return window.actionSurface === "general" && networkSettings.item
                    ? networkSettings.item.actionFocusControl
                    : window.actionSurface === "appearance" && appearanceSettings.item
                        ? appearanceSettings.item.actionFocusControl
                    : window.actionSurface === "calculator" && calculatorSettings.item
                        ? calculatorSettings.item.actionFocusControl : launcher.query
            })
            item.bottomInset = Qt.binding(function() { return contextFooter.height + 16 })
            item.triggered.connect(window.dispatchContextAction)
        }
    }
    Repeater {
        id: confirmationBridge
        model: confirmationState
        delegate: Item {
            readonly property var info: JSON.parse(model.snapshot)
            function send(command) { model.command = JSON.stringify(command) }
            onInfoChanged: { window.confirmationInfo = info; window.presentConfirmation() }
            Component.onCompleted: window.updateConfirmationAvailability()
        }
    }
    Loader {
        id: confirmationDialog
        objectName: "confirmation-dialog"
        sourceComponent: runixConfirmationDialogComponent
        onLoaded: {
            item.hostWindow = window
            item.reducedMotion = Qt.binding(function() {
                return !!notifications.item && notifications.item.reducedMotion
            })
            item.decided.connect(function(id, outcome) {
                const bridge = confirmationBridge.itemAt(0)
                if (bridge) bridge.send({action: "resolve", id: id, outcome: outcome})
            })
            item.closed.connect(function() {
                const epoch = window.confirmationFocusEpoch
                Qt.callLater(function() {
                    if (epoch === window.confirmationFocusEpoch) window.restoreConfirmationFocus()
                })
            })
            window.presentConfirmation()
        }
    }
    Loader {
        id: notifications
        objectName: "notifications"
        anchors.fill: parent
        z: actionPanel.item && actionPanel.item.opened ? 40 : 100
        sourceComponent: runixNotificationsComponent
        onLoaded: {
            item.hostWindow = window
            item.searchControl = Qt.binding(function() { return launcher.query })
            item.footerControl = Qt.binding(function() { return contextFooter.item })
            item.guarded = Qt.binding(function() {
                return window.onboarding || window.confirmationActive || window.nativePopupActive
                    || !!actionPanel.item && actionPanel.item.opened
            })
            item.recording = Qt.binding(function() { return !!window.shortcutInfo.recording })
            item.historyAvailable = Qt.binding(function() {
                return !window.historyOpen && !window.onboarding && !window.launchInfo.busy
            })
            item.historyRequested.connect(window.requestNotificationsHistory)
            item.settingsRequested.connect(function(section) {
                if (notifications.item.expanded) notifications.item.closeDetails()
                window.requestSettingsRoute(section)
            })
            if (window.visible) Qt.callLater(window.completeDesktopNotification)
        }
    }
}
