import Runix.Input 1.0
import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import QtQuick.Window
import QtQml.Models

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
        Loader {
            Layout.preferredWidth: 16
            Layout.preferredHeight: 16
            Layout.alignment: Qt.AlignTop
            sourceComponent: runixIconComponent
            onLoaded: {
                item.name = Qt.binding(function() {
                    return ({red: "circle-x", yellow: "triangle-alert", green: "circle-check", blue: "info"})[notice.hue] || "info"
                })
                item.color = Qt.binding(function() { return runixControlStyle.hueIcon(notice.hue) })
            }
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
    color: "transparent"
    onClosing: function(close) {
        close.accepted = false
        requestScreenExit(currentScreen.id)
    }
    property var launchInfo: ({busy: false})
    property bool dataEditingPaused: false
    readonly property bool dataEditorsBusy: !!favoriteInfo.pending || !!aliasInfo.pending
        || !!shortcutFormInfo.busy || !!shortcutDeletion.busy || !!aliasFormInfo.busy
        || !!shortcutGroupFormInfo.busy
        || !!groupDeletion.busy
        || !!shortcutInfo.busy || !!shortcutInfo.recording
        || !!notesInfo.busy || !!notesInfo.trashBusy || !!notesInfo.retentionBusy || !!notesInfo.imageBusy || inputComposing
        || activeAppearance.mutationBusy || !!(settingsWindow && (settingsWindow.dataEditorsBusy
            || settingsWindow.contentLanguageInfo.pending || settingsWindow.formattingLocaleInfo.pending))
    readonly property bool dataEditorsReady: !dataEditingPaused && !dataEditorsBusy
        && !(shortcutFormInfo.active && shortcutFormInfo.dirty)
        && !(aliasFormInfo.active && aliasFormInfo.dirty)
        && !(shortcutGroupFormInfo.active && shortcutGroupFormInfo.dirty)
    function pauseDataEditors() {
        if (dataEditorsBusy) return false
        if (notesInfo.state === "save_error") return false
        dataEditingPaused = true
        return true
    }
    property bool shortcutStarted: false
    property bool shortcutStartupResolved: false
    property int searchResetSignal: 0
    property var settingsWindow: runixSettingsWindowComponent.createObject(window, {owner: window})
    readonly property bool settingsOpen: !!settingsWindow && settingsWindow.visible
    property var feedbackHost: window
    property var decisionHost: null
    readonly property var feedbackFooter: feedbackHost === settingsWindow && settingsWindow ? settingsWindow.actionFooter : contextFooter.item
    function useFeedbackHost(host) {
        if (confirmationActive || notificationFocused) return
        feedbackHost = host && host.visible ? host : settingsWindow && settingsWindow.visible ? settingsWindow : window
    }
    function updateNotificationVisibility() {
        if (notifications.item) notifications.item.presentationVisible = window.visible || settingsOpen
    }
    function prepareConfirmation(host) {
        if (!confirmationActive) decisionHost = host
        updateConfirmationAvailability()
    }
    function confirmationCommand(command) {
        const bridge = confirmationBridge.itemAt(0)
        if (bridge) bridge.send(command)
    }
    function resetLauncherLayout() { geometryCommands.itemAt(0).request("reset") }
    function closeNotificationDetails() { return notifications.item && notifications.item.closeFocusedDetails() }
    function bindNotificationFooter(footer, host) {
        footer.notificationEntry = Qt.binding(function() { return notifications.item ? notifications.item.currentEntry : null })
        footer.notificationProgress = Qt.binding(function() { return notifications.item ? notifications.item.progress : -1 })
        footer.notificationAllowed = Qt.binding(function() {
            return feedbackHost === host && !!notifications.item && notifications.item.toastAllowed
        })
        footer.reducedMotion = Qt.binding(function() { return !!notifications.item && notifications.item.reducedMotion })
        footer.notificationAction = Qt.binding(function() { return host.footerNotificationAction })
        footer.notificationTriggered.connect(function(action) {
            host.dispatchContextAction(action, action.context)
        })
        footer.notificationOpened.connect(function() { if (notifications.item) notifications.item.focusNotifications() })
        footer.notificationReadingChanged.connect(function(reading) {
            if (feedbackHost === host && notifications.item) notifications.item.reading(reading)
        })
    }
    onActiveChanged: {
        if (active) useFeedbackHost(window)
        updateConfirmationAvailability()
    }
    property bool onboarding: false
    property var screenStack: [{id: 1, type: "search", state: null}]
    property int nextScreenInstance: 2
    readonly property var currentScreen: screenStack.length
        ? {id: screenStack[screenStack.length - 1].id, type: screenStack[screenStack.length - 1].type,
            domainInstance: screenStack[screenStack.length - 1].domainInstance || ""}
        : {id: 0, type: "search"}
    readonly property bool notesOpen: currentScreen.type === "notes-list" || currentScreen.type === "notes-editor"
        || currentScreen.type === "notes-trash"
    readonly property string shortcutGroupID: currentScreen.type === "shortcuts-search"
        ? String(currentScreen.domainInstance || "") : ""
    property var shortcutGroupInfo: ({id: "", title: "", icon: ""})
    readonly property var notesInfo: notesPanel.item ? notesPanel.item.info : ({id: "", busy: false})
    readonly property string notesIcon: notesScreenIcon
    readonly property string screenTitle: currentScreen.type === "translate-comparison" ? "Compare Translations"
        : currentScreen.type === "translate" ? "Translate"
        : currentScreen.type === "notes-list" ? "Search Notes"
        : currentScreen.type === "notes-editor" ? "Note"
        : currentScreen.type === "notes-trash" ? "Recently Deleted"
        : currentScreen.type === "notifications-history" ? "Notifications History"
        : currentScreen.type === "application-preview" ? "Application Details"
        : currentScreen.type === "hotkey-recovery" ? "Review Global Hotkeys"
        : currentScreen.type === "applications-search" ? "Search Applications"
        : currentScreen.type === "commands-search" ? "Search Commands"
        : currentScreen.type === "shortcuts-search" ? shortcutGroupID ? shortcutGroupInfo.title || "Shortcuts"
            : "Search Shortcuts"
		: currentScreen.type === "shortcut-groups" ? "Manage Shortcut Groups"
        : currentScreen.type === "shortcut-form" ? shortcutFormLabel
		: currentScreen.type === "shortcut-group-form" ? groupFormLabel
        : currentScreen.type === "alias-editor" ? aliasFormLabel : onboarding ? "Shortcut setup" : "Search"
    readonly property string screenIcon: translateOpen ? translateScreenIcon : historyOpen ? historyScreenIcon
        : applicationPreviewOpen ? applicationPreviewInfo.preview ? applicationPreviewInfo.preview.icon : ""
        : notesOpen ? notesScreenIcon : currentScreen.type === "hotkey-recovery" ? "runix-icon:keyboard"
        : currentScreen.type === "applications-search" ? applicationsScreenIcon
        : currentScreen.type === "commands-search" ? commandsScreenIcon
        : currentScreen.type === "shortcuts-search" ? shortcutGroupID ? shortcutGroupInfo.icon : shortcutFormIcon
        : currentScreen.type === "shortcut-group-form" ? "runix-icon:" + shortcutGroupFormInfo.icon
        : currentScreen.type === "shortcut-groups" ? "runix-icon:folder"
        : shortcutFormOpen ? shortcutFormIcon : searchScreenIcon
    readonly property bool historyOpen: currentScreen.type === "notifications-history"
    property int historyRequestEpoch: -1
    readonly property bool translateOpen: currentScreen.type === "translate" || currentScreen.type === "translate-comparison"
    readonly property var translateInfo: translatePanel.item ? translatePanel.item.info : ({active: false})
    readonly property bool translationPopupActive: !!translatePanel.item && translatePanel.item.popupOpen
    property var pendingScreenRestore: null
    property bool replacingSession: false
    property int retiringRoot: 0
    function searchScope(type) {
        return type === "applications-search" ? "applications"
            : type === "commands-search" ? "commands"
            : type === "shortcuts-search" ? "shortcuts"
            : type === "search" ? "all" : ""
    }
    function activateSearchSession(screen) {
        const scope = screen ? screen.type === "shortcuts-search" && screen.domainInstance
            ? "shortcuts-group:" + screen.domainInstance : searchScope(screen.type) : ""
        if (!scope || !searchContext) return false
        selectedTarget = {kind: "launchable"}
        searchContext.stateModel.command = JSON.stringify({op: "session", id: String(screen.id), scope: scope})
        return true
    }
    function retireSearchSession(screen) {
        if (!screen || !searchScope(screen.type) || !searchContext) return false
        searchContext.stateModel.command = JSON.stringify({op: "retire-session", id: String(screen.id)})
        return true
    }
    function rootTargetAllowed(destination, type, domainInstance) {
        if (!screenEntryAllowed("", true) || inputComposing || dataEditingPaused
                || shortcutFormInfo.busy || shortcutGroupFormInfo.busy || aliasFormInfo.busy || notesInfo.busy
                || notesInfo.imageBusy || notesInfo.trashBusy || notesInfo.retentionBusy) return false
        if (type === "shortcut-form" && !shortcutForm.item
                || type === "translate" && !translatePanel.item
                || type === "notifications-history" && !historyPanel.item
                || type === "shortcut-group-form" && !shortcutGroupForm.item
                || type.indexOf("notes-") === 0 && !notesPanel.item) return false
        if (!window.visible) return true
        if (currentScreen.type !== type) return true
        const current = screenStack[screenStack.length - 1]
        if (type === "notes-editor")
            return String(current.domainInstance || notesInfo.id || "") !== String(domainInstance || "")
                && current.destination !== destination
        if (type === "shortcuts-search")
            return String(current.domainInstance || "") !== String(domainInstance || "")
        return false
    }
    function beginRootReplacement() {
        replacingSession = true
        closeActions()
        pendingScreenRestore = null
    }
    function installNavigationRoot(destination, type, domainInstance) {
        const old = screenStack
        for (const entry of old) retireSearchSession(entry)
        if (old.some(entry => entry.type === "translate") && translatePanel.item)
            translatePanel.item.request("end")
        if (old.some(entry => entry.type === "application-preview") && applicationPreviewBridge.count)
            applicationPreviewBridge.itemAt(0).send({action: "clear"})
        for (const entry of old)
            if (entry.type === "hotkey-recovery") recoveryRequest("recovery-exit", null, String(entry.id))
        if (type === "translate") translatePanel.item.request("open", {text: ""})
        if (type === "notifications-history") resetHistoryEntry()
        const instance = nextScreenInstance++
        screenStack = [{id: instance, type: type,
            domainInstance: type === "shortcut-form" ? Number(domainInstance) : domainInstance,
            destination: destination, state: null}]
        activateSearchSession(screenStack[0])
        replacingSession = false
        retiringRoot = 0
        historyRequestEpoch = -1
        actionEpoch++
        useFeedbackHost(window)
        scheduleScreenRestore(null)
        return true
    }
    function resetHistoryEntry() {
        if (!historyPanel.item) return
        historyPanel.item.editQuery("")
        historyPanel.item.editFilter("All")
        historyPanel.item.focusTarget = historyPanel.item.searchField
    }
    function resetEmptySession() {
        if (screenStack.length) return
        screenStack = [{id: nextScreenInstance++, type: "search", state: null}]
        activateSearchSession(screenStack[0])
        pendingScreenRestore = null
        actionEpoch++
    }
    function screenEntryAllowed(type, allowHidden, domainInstance) {
		if (dataEditingPaused && (type === "shortcut-form" || type === "shortcut-group-form"
				|| type === "alias-editor" || type.indexOf("notes-") === 0)) return false
        return (window.visible || allowHidden === true) && !onboarding && !confirmationActive && !nativePopupActive
            && !translationPopupActive && !notificationFocused && !shortcutInfo.recording
            && !(settingsWindow && settingsWindow.nativePopupActive)
            && !(currentScreen.type === "shortcut-form" && shortcutFormInfo.busy)
            && !(currentScreen.type === "alias-editor" && aliasFormInfo.busy)
			&& !(currentScreen.type === "shortcut-group-form" && shortcutGroupFormInfo.busy)
            && !(currentScreen.type === "notes-editor" && notesInfo.busy)
            && !screenStack.some(entry => entry.type === type && (type !== "shortcuts-search"
                || String(entry.domainInstance || "") === String(domainInstance || "")))
    }
    function currentFocusControl() {
        if (applicationPreviewOpen && applicationPreviewPanel.item) return applicationPreviewPanel.item.focusControl
        return aliasFormOpen && aliasForm.item ? aliasForm.item.focusControl
            : notesOpen && notesPanel.item ? notesPanel.item.focusControl
            : shortcutFormOpen && shortcutForm.item ? shortcutForm.item.focusControl
			: shortcutGroupFormOpen && shortcutGroupForm.item ? shortcutGroupForm.item.focusControl
			: shortcutGroupsOpen && groupManagementPanel.item ? groupManagementPanel.item.focusControl
            : translateOpen && translatePanel.item ? translatePanel.item.focusControl
            : historyOpen && historyPanel.item ? historyPanel.item.focusControl
            : currentScreen.type === "hotkey-recovery" && recoveryPanel.item ? recoveryPanel.item.focusControl
            : onboarding && onboardingShortcut.item ? onboardingShortcut.item.actionFocusControl
            : searchContext ? searchContext.queryControl : null
    }
    readonly property Item transientFallbackFocus: currentFocusControl()
    function captureScreenState() {
        closeActions()
        const focus = usableFocus(window.activeFocusItem) ? window.activeFocusItem : currentFocusControl()
        const scroll = []
        for (let item = focus; item && item !== window.contentItem; item = item.parent)
            if (item.contentY !== undefined && item.contentX !== undefined)
                scroll.push({item: item, x: item.contentX, y: item.contentY})
        const state = {focus: focus, scroll: scroll,
            editor: focus && focus.cursorPosition !== undefined
                ? {cursor: focus.cursorPosition, start: focus.selectionStart, end: focus.selectionEnd} : null}
        if (searchScope(currentScreen.type) && resultsItem()) {
            const list = resultsItem()
            state.search = {query: searchInfo.query, selected: searchInfo.selected_id,
                index: searchInfo.selected_index, anchor: list.captureViewport(), target: selectedTarget}
        } else if (translateOpen && translatePanel.item) {
            state.translation = translatePanel.item.captureViewState()
        } else if (historyOpen && historyPanel.item) {
            state.history = historyPanel.item.captureViewState()
        } else if (currentScreen.type === "notes-list" && notesPanel.item) {
            state.notes = notesPanel.item.captureViewState()
        } else if (currentScreen.type === "hotkey-recovery" && recoveryPanel.item) {
            state.recovery = recoveryPanel.item.captureViewState()
        } else if (shortcutGroupsOpen && groupManagementPanel.item) {
            state.groups = groupManagementPanel.item.captureViewState()
        }
        return state
    }
    function resultsItem() {
        if (!searchContext) return null
        const loader = searchContext.children.find(child => child.objectName === "search-results")
        return loader ? loader.item : null
    }
    function restoreScreenState(instanceID, state) {
        if (!window.visible || currentScreen.id !== instanceID || confirmationActive || nativePopupActive
                || notificationFocused || settingsWindow && settingsWindow.active) return
        if (state && state.search && searchInfo.loading) {
            pendingScreenRestore = {id: instanceID, state: state}
            return
        }
        pendingScreenRestore = null
        restoreFormOrSearchFocus()
        if (!state) return
        if (state.search && resultsItem() && state.search.query === searchInfo.query) {
            const saved = state.search
            const index = searchInfo.row_ids.indexOf(saved.selected)
            const nearest = index >= 0 ? index : Math.min(Math.max(0, saved.index), searchInfo.row_ids.length - 1)
            if (nearest >= 0) resultsItem().select(nearest)
            selectedTarget = currentScreen.type === "search" && saved.target.kind === "calculator" && calculatorInfo.visible
                ? saved.target : {kind: "launchable"}
            resultsItem().restoreViewport(saved.anchor)
        }
        if (state.recovery && recoveryPanel.item) recoveryPanel.item.restoreViewState(state.recovery)
        if (state.groups && groupManagementPanel.item) groupManagementPanel.item.restoreViewState(state.groups)
        if (state.history && historyPanel.item) historyPanel.item.restoreViewState(state.history)
        if (state.notes && notesPanel.item) notesPanel.item.restoreViewState(state.notes)
        if (state.translation && translatePanel.item) translatePanel.item.restoreViewState(state.translation)
        const focus = usableFocus(state.focus) ? state.focus : currentFocusControl()
        if (focus && usableFocus(focus)) {
            focus.forceActiveFocus(Qt.OtherFocusReason)
            if (state.editor && focus === state.focus) {
                const editor = state.editor
                if (editor.start !== undefined && editor.start !== editor.end)
                    focus.select(editor.cursor === editor.start ? editor.end : editor.start,
                        editor.cursor === editor.start ? editor.start : editor.end)
                else focus.cursorPosition = editor.cursor
            }
        }
        for (const scroll of state.scroll)
            if (scroll.item) { scroll.item.contentX = scroll.x; scroll.item.contentY = scroll.y }
    }
    function scheduleScreenRestore(state) {
        const instance = currentScreen.id
        Qt.callLater(function() { window.restoreScreenState(instance, state) })
    }
    onSearchInfoChanged: {
        validateRootHotkeyCaller()
        if (pendingScreenRestore && !searchInfo.loading) {
            const pending = pendingScreenRestore
            pendingScreenRestore = null
            Qt.callLater(function() { window.restoreScreenState(pending.id, pending.state) })
        }
    }
    function setScreenDestination(destination) {
        const entries = screenStack.slice()
        if (!entries.length) return false
        entries[entries.length - 1] = Object.assign({}, entries[entries.length - 1], {destination: destination})
        screenStack = entries
        return true
    }
    function openApplicationsSearchFromCommand() {
        return pushScreen("applications-search") !== 0
    }
    function openCommandsSearchFromCommand() {
        return pushScreen("commands-search") !== 0
    }
    function openShortcutsSearchFromCommand(groupID) {
        return pushScreen("shortcuts-search", groupID || "") !== 0
    }
    function openShortcutGroupsFromCommand() {
        return pushScreen("shortcut-groups") !== 0
    }
    function openGroupForm(groupID, groupRevision) {
        if (!shortcutGroupForm.item || shortcutGroupFormInfo.active || !dataEditorsReady
                || !screenEntryAllowed("shortcut-group-form")) return false
        const action = groupID ? "open-edit" : "open"
        if (groupID && groupRevision === undefined) {
            const panel = groupManagementPanel.item
            const row = panel && (panel.info.rows || []).find(value => value.id === groupID)
            if (!row) return false
            groupRevision = row.revision
        }
        return shortcutGroupForm.item.request(action, groupID
            ? {group_id: groupID, group_revision: groupRevision} : {})
    }
    function activateManagedGroup(id, generation) {
        const panel = groupManagementPanel.item
        if (!panel || !panel.inputAllowed || !actionInputAllowed || launchInfo.busy || !launchRepeater.count) return false
        const info = panel.info
        const row = (info.rows || []).find(value => value.id === id)
        if (info.status !== "ready" || info.generation !== generation || !row) return false
        closeActions()
        launchRepeater.itemAt(0).send({action: "runix-command", id: "shortcuts-group:" + id})
        return true
    }
    function retireUnavailableGroups(ids) {
        const removed = screenStack.filter(entry => entry.type === "shortcuts-search"
            && entry.domainInstance && !ids.includes(String(entry.domainInstance)))
        if (!removed.length) return false
        closeActions()
        pendingScreenRestore = null
        const previous = currentScreen.id
        for (const entry of removed) retireSearchSession(entry)
        const survivors = screenStack.filter(entry => !removed.some(value => value.id === entry.id))
        if (!survivors.length && window.visible) {
            // Hide the unavailable root before constructing the next ordinary session.
            retiringRoot = previous
            requestVisibility("hide")
            return true
        }
        screenStack = survivors
        actionEpoch++
        if (!survivors.length) resetEmptySession()
        else if (currentScreen.id !== previous) {
            activateSearchSession(survivors[survivors.length - 1])
            scheduleScreenRestore(survivors[survivors.length - 1].state)
        }
        return true
    }
    function pushScreen(type, domainInstance) {
        if (!["notifications-history", "shortcut-form", "alias-editor", "translate", "translate-comparison",
                "shortcut-groups", "shortcut-group-form", "applications-search", "commands-search",
                "shortcuts-search", "notes-list", "notes-editor", "notes-trash", "application-preview",
                "hotkey-recovery"].includes(type) || !screenEntryAllowed(type, false, domainInstance)) return 0
        const callerState = captureScreenState()
        const entries = screenStack.slice()
        entries[entries.length - 1] = Object.assign({}, entries[entries.length - 1], {state: callerState})
        const instance = nextScreenInstance++
        entries.push({id: instance, type: type, domainInstance: domainInstance, state: null})
        pendingScreenRestore = null
        screenStack = entries
        activateSearchSession(entries[entries.length - 1])
        actionEpoch++
        scheduleScreenRestore(null)
        return instance
    }
    function popScreen(instanceID) {
        if (!screenStack.length || currentScreen.id !== instanceID) return false
        const removed = currentScreen
        if (screenStack.length === 1 && window.visible) {
            retiringRoot = instanceID
            requestVisibility("hide")
            return true
        }
        screenStack = screenStack.slice(0, -1)
        retireSearchSession(removed)
        activateSearchSession(screenStack[screenStack.length - 1])
        actionEpoch++
        if (removed.type === "translate" && translatePanel.item) translatePanel.item.request("end")
        if (removed.type === "hotkey-recovery") recoveryRequest("recovery-exit", null, String(removed.id))
        if (removed.type === "application-preview" && applicationPreviewBridge.count)
            applicationPreviewBridge.itemAt(0).send({action: "clear"})
        if (screenStack.length) scheduleScreenRestore(screenStack[screenStack.length - 1].state)
        return true
    }
    function syncFormScreen(type, info) {
        if (replacingSession) return
        const entry = screenStack.find(screen => screen.type === type)
        if (info.active) {
            if (!entry) pushScreen(type, info.instance)
            return
        }
        if (!entry || entry.domainInstance !== info.instance) return
        if (currentScreen.id === entry.id) popScreen(entry.id)
        else screenStack = screenStack.filter(screen => screen.id !== entry.id)
    }
    function requestScreenExit(instanceID) {
        if (instanceID !== undefined && instanceID !== currentScreen.id || !window.visible
                || onboarding || confirmationActive || notificationFocused || shortcutInfo.recording) return false
        if (shortcutGroupFormOpen && shortcutGroupForm.item && shortcutGroupForm.item.popupOpened
                && shortcutGroupForm.item.closePicker()) return true
        if (confirmationBlocked || nativePopupActive || translationPopupActive) return false
        if (actionPanel.item && actionPanel.item.opened) { actionPanel.item.close(); return true }
        if (currentScreen.type === "alias-editor") return leaveAliasForm()
        if (currentScreen.type === "shortcut-form") return leaveShortcutForm()
        if (currentScreen.type === "shortcut-group-form") return leaveShortcutGroupForm()
        if (currentScreen.type === "notes-editor") return notesPanel.item && (notesPanel.item.closeFind() || notesPanel.item.leave())
        if (currentScreen.type === "notes-trash") return popScreen(currentScreen.id)
        if (currentScreen.type === "search") { requestVisibility("hide"); return true }
        return popScreen(currentScreen.id)
    }
    function openTranslationComparison(run) {
        return currentScreen.type === "translate" && run > 0 && pushScreen("translate-comparison", run) !== 0
    }
    function openHotkeyRecovery() {
        if (!window.visible) {
            pendingHotkeyRecoveryOpen = true
            requestVisibility("show")
            return true
        }
        if (onboarding || shortcutInfo.recording || confirmationActive || nativePopupActive
                || translationPopupActive || launchInfo.busy || shortcutFormInfo.busy && shortcutFormOpen
                || aliasFormInfo.busy && aliasFormOpen) return false
        if (notifications.item && notifications.item.expanded) {
            notifications.item.closeDetails()
            Qt.callLater(window.openHotkeyRecovery)
            return true
        }
        closeActions()
        if (currentScreen.type === "hotkey-recovery") {
            recoveryNoticePending = false
            return true
        }
        const existing = screenStack.findIndex(entry => entry.type === "hotkey-recovery")
        if (existing >= 0) {
            screenStack = screenStack.slice(0, existing + 1)
            actionEpoch++
            recoveryNoticePending = false
            scheduleScreenRestore(screenStack[screenStack.length - 1].state)
            return true
        }
        const instance = pushScreen("hotkey-recovery")
        if (!instance) return false
        recoveryNoticePending = false
        useFeedbackHost(window)
        return true
    }
    property bool recoveryNoticePending: false
    property bool pendingHotkeyRecoveryOpen: false
    function recoveryCommandCurrent(instance) {
        return window.visible && currentScreen.type === "hotkey-recovery"
            && String(currentScreen.id) === String(instance)
    }
    function queryRecovery(text) {
        const bridge = shortcutPanel.itemAt(0)
        if (!bridge || !recoveryCommandCurrent(String(currentScreen.id))) return
        bridge.request("recovery-query", undefined, {source_instance: String(currentScreen.id), query: text})
    }
    function recoveryRequest(action, row, sourceInstance) {
        const instance = sourceInstance === undefined ? String(currentScreen.id) : String(sourceInstance)
        const bridge = shortcutPanel.itemAt(0)
        if (!bridge || action !== "recovery-exit"
                && (!recoveryCommandCurrent(instance) || shortcutInfo.busy)) return false
        const capture = {source_instance: instance}
        if (row) {
            if (!recoveryPanel.item || !recoveryPanel.item.rows.some(value => String(value.id) === String(row.id)
                    && Number(value.source_generation || 0) === Number(row.source_generation || 0))) return false
            capture.source_generation = Number(row.source_generation || 0)
        } else if (action !== "recovery-exit") {
            capture.source_generation = Number(shortcutInfo.backend_generation || 0)
        }
        if (action !== "recovery-exit") prepareConfirmation(window)
        bridge.request(action, row ? row.target : undefined, capture)
        return true
    }
    function retryRecovery(row) {
        return !shortcutInfo.busy && row && row.can_retry && recoveryRequest("recovery-check", row)
    }
    function changeRecovery(row) {
        if (!row || shortcutInfo.busy || shortcutInfo.recording
                || !recoveryCommandCurrent(String(currentScreen.id))) return false
        const target = row.target || ({})
        if (target.kind === "toggle" || target.action === "toggle") return requestSettingsRoute("general#toggle-shortcut")
        const choice = {id: String(row.id), identity: String(row.id), title: String(row.title || "Shortcut"),
            target: target, source_generation: Number(row.source_generation || 0)}
        rootHotkeyCaller = {instance: currentScreen.id, state: captureScreenState(), choice: choice,
            recovery: true, token: String(currentScreen.id)}
        return rootHotkeyRequest("record-item")
    }
    function closeActions() {
        if (actionPanel.item && actionPanel.item.opened) actionPanel.item.close(window.visible)
    }
    function openTranslateFromCommand(initialText) {
        if (!translatePanel.item || !screenEntryAllowed("translate")) return false
        const instance = pushScreen("translate")
        if (!instance) return false
        useFeedbackHost(window)
        translatePanel.item.request("open", {text: initialText || ""})
        if (translatePanel.item.info.active) return true
        popScreen(instance)
        return false
    }
    function openNotesTrash() {
        if (!notesPanel.item || !screenEntryAllowed("notes-trash")) return false
        closeActions()
        const instance = pushScreen("notes-trash")
        if (!instance) return false
        notesPanel.item.request("trash-open")
        return true
    }
    function canOpenNotesFromCommand(destination) {
        if (!notesPanel.item || screenStack.some(entry => entry.type === "notes-editor")) return false
        const type = destination === "notes-search" ? "notes-list" : "notes-editor"
        return screenEntryAllowed(type)
    }
    function openPreparedNotes(type, id) {
        if (!screenEntryAllowed(type)) return false
        useFeedbackHost(window)
        return pushScreen(type, id || "") !== 0
    }
    function requestNoteOpen(id) {
        if (!id || !actionInputAllowed || launchInfo.busy
                || screenStack.some(entry => entry.type === "notes-editor")) return false
        closeActions()
        launchRepeater.itemAt(0).send({action: "note", id: id})
        return true
    }
    function requestNotesCommand(command) {
        if (!command || !actionInputAllowed || launchInfo.busy) return false
        if (command.indexOf("note:") === 0) return requestNoteOpen(command.slice(5))
        closeActions()
        launchRepeater.itemAt(0).send({action: command})
        return true
    }
    function requestNoteAlias(id, remove) {
        if (!notesOpen || !id || !actionInputAllowed || aliasInfo.pending) return false
        closeActions()
        aliasBridge.itemAt(0).send({action: remove ? "remove-note" : "open-note", id: id,
            operation: aliasInfo.operation})
        return true
    }
    function canRequestDesktopNotification() {
        return !onboarding && !aliasFormOpen && !shortcutInfo.recording && !confirmationActive && !nativePopupActive
            && !shortcutFormOpen && !launchInfo.busy && !notificationFocused && !translationPopupActive
            && !(actionPanel.item && actionPanel.item.opened)
            && !(settingsWindow && settingsWindow.nativePopupActive)
            && !(settingsWindow && settingsWindow.actionsPanel && settingsWindow.actionsPanel.opened)
    }
    function requestDesktopNotification(id, revision) {
        if (!canRequestDesktopNotification()) return false
        const request = {id: id, revision: revision, epoch: actionEpoch}
        useFeedbackHost(settingsOpen ? settingsWindow : window)
        if (feedbackHost.visible) return notifications.item && notifications.item.openDesktopDetails(id, revision)
        pendingDesktopNotification = request
        return true
    }
    function completeDesktopNotification() {
        const request = pendingDesktopNotification
        pendingDesktopNotification = null
        if (!request || request.epoch !== actionEpoch || !feedbackHost.visible || !canRequestDesktopNotification())
            return false
        return notifications.item && notifications.item.openDesktopDetails(request.id, request.revision)
    }

    property var pendingDesktopNotification: null
    

    readonly property var historyInfo: historyPanel.item ? historyPanel.item.info : ({})
    function openNotificationsHistoryFromCommand() {
        if (historyRequestEpoch >= 0 && historyRequestEpoch !== actionEpoch) return false
        historyRequestEpoch = -1
        if (!screenEntryAllowed("notifications-history")) return false
        resetHistoryEntry()
        useFeedbackHost(window)
        return pushScreen("notifications-history") !== 0
    }
    function requestNotificationsHistory() {
        if (!window.visible || historyOpen || onboarding || shortcutInfo.recording || confirmationActive
                || nativePopupActive || translationPopupActive || launchInfo.busy
                || shortcutFormInfo.busy && shortcutFormOpen || aliasFormInfo.busy && aliasFormOpen) return false
        if (notifications.item && notifications.item.expanded) notifications.item.closeDetails()
        if (!screenEntryAllowed("notifications-history")) return false
        closeActions()
        historyRequestEpoch = actionEpoch
        launchRepeater.itemAt(0).send({action: "notifications-history"})
        return true
    }
    property var shortcutInfo: ({busy: true, onboarding: false, available: false})
    property var rootHotkeyCaller: null
    property int rootHotkeySequence: 0
    property var rootHotkeyRecorder: null
    function rootHotkeyRequest(action) {
        const caller = rootHotkeyCaller
        const bridge = shortcutPanel.itemAt(0)
        if (!caller || !bridge) return false
        bridge.request(action, caller.choice.target, {source_instance: caller.token,
            source_generation: caller.choice.source_generation || 0})
        return true
    }
    function validateRootHotkeyCaller() {
        if (!rootHotkeyCaller) return true
        const current = rootHotkeyCaller.recovery
            ? window.recoveryCommandCurrent(String(rootHotkeyCaller.instance))
            : window.visible && currentScreen.id === rootHotkeyCaller.instance
                && searchScope(currentScreen.type) !== "" && searchInfo.query === rootHotkeyCaller.state.search.query
        if (current) return true
        rootHotkeyRequest("cancel")
        return false
    }
    function syncRootHotkeyRecorder() {
        const caller = rootHotkeyCaller
        if (!caller) return
        const owns = shortcutInfo.recorder_source_instance === caller.token
        if (owns && shortcutInfo.recording) {
            if (!rootHotkeyRecorder) {
                rootHotkeyRecorder = runixHotkeyRecorderComponent.createObject(window.contentItem,
                    {parent: window.Overlay.overlay})
                rootHotkeyRecorder.cancelled.connect(function() { window.rootHotkeyRequest("cancel") })
                rootHotkeyRecorder.confirmed.connect(function() {
                    if (window.validateRootHotkeyCaller()) window.rootHotkeyRequest("confirm")
                })
            }
            rootHotkeyRecorder.title = shortcutInfo.recorder_title || "Assign Hotkey"
            rootHotkeyRecorder.itemTitle = shortcutInfo.recorder_item_title || caller.choice.title
            rootHotkeyRecorder.label = shortcutInfo.recorder_label || ""
            rootHotkeyRecorder.phase = shortcutInfo.recorder_phase || "waiting"
            rootHotkeyRecorder.error = shortcutInfo.recorder_error || ""
            rootHotkeyRecorder.waitingForSystem = !!shortcutInfo.external_dialog
            rootHotkeyRecorder.systemManaged = shortcutInfo.capabilities.Ownership === 2
            if (!rootHotkeyRecorder.visible) rootHotkeyRecorder.open()
        } else if (!shortcutInfo.busy && !shortcutInfo.pending && !shortcutInfo.recording) {
            if (rootHotkeyRecorder && rootHotkeyRecorder.visible) rootHotkeyRecorder.dismiss()
            rootHotkeyCaller = null
            Qt.callLater(function() { window.restoreScreenState(caller.instance, caller.state) })
        }
    }
    function openRootHotkey(action, choice) {
        if (rootHotkeyCaller || !choice || shortcutInfo.busy || shortcutInfo.recording) return false
        rootHotkeyCaller = {instance: currentScreen.id, state: captureScreenState(), choice: choice,
            token: "root-hotkey:" + currentScreen.id + ":" + (++rootHotkeySequence)}
        useFeedbackHost(window)
        if (action === "remove-item") prepareConfirmation(window)
        return rootHotkeyRequest(action)
    }
    onCurrentScreenChanged: validateRootHotkeyCaller()
    property var searchContext: null
    property var calculatorContext: null
    property var selectedTarget: ({kind: "launchable"})
    property var calculatorPresentation: ({visible: false})
    property string presentedTargetKind: "launchable"
    property var searchFooterActions: []

    readonly property var searchInfo: searchContext ? searchContext.info : ({})
    readonly property bool shortcutCollection: currentScreen.type === "shortcuts-search"
    readonly property bool shortcutCreationAllowed: shortcutCollection && !!resultsItem()
        && !resultsItem().providerLoading && !resultsItem().providerUnavailable
        && !dataEditingPaused && !shortcutFormInfo.active && !shortcutDeletion.busy && !launchInfo.busy
    property var favoriteInfo: ({known: false, pending: false, operation: 0})
    property var aliasInfo: ({known: false, pending: false, operation: 0})
    property var rankingResetInfo: ({known: false, pending: false, operation: 0, revision: 0, error: ""})
    readonly property bool applicationPreviewOpen: currentScreen.type === "application-preview"
    property var applicationPreviewInfo: ({sequence: 0, preview: null})
    Repeater {
        id: applicationPreviewBridge
        model: applicationPreviewState
        delegate: Item {
            readonly property var info: JSON.parse(model.snapshot)
            function send(value) { model.command = JSON.stringify(value) }
            onInfoChanged: window.applicationPreviewInfo = info
            Component.onCompleted: window.applicationPreviewInfo = info
        }
    }
    function openApplicationPreview() {
        if (!screenEntryAllowed("application-preview") || !applicationPreviewBridge.count
                || searchInfo.selected_provider !== "desktop" || searchInfo.loading) return false
        const sequence = applicationPreviewInfo.sequence
        applicationPreviewBridge.itemAt(0).send({action: "open", id: searchInfo.selected_id,
            generation: searchInfo.applied_generation})
        if (applicationPreviewInfo.sequence === sequence || !applicationPreviewInfo.preview) return false
        if (pushScreen("application-preview", applicationPreviewInfo.sequence)) return true
        applicationPreviewBridge.itemAt(0).send({action: "clear"})
        return false
    }
    function copyApplicationPreview(id, sequence) {
        const page = screenStack[screenStack.length - 1]
        if (!applicationPreviewOpen || !page || page.domainInstance !== sequence
                || applicationPreviewInfo.sequence !== sequence || !applicationPreviewBridge.count) return false
        applicationPreviewBridge.itemAt(0).send({action: "copy", id: id, generation: sequence})
        return true
    }
    function operateApplicationPreview(action, sequence) {
        const page = screenStack[screenStack.length - 1]
        if (!applicationPreviewOpen || !page || page.domainInstance !== sequence
                || applicationPreviewInfo.sequence !== sequence || !applicationPreviewBridge.count) return false
        applicationPreviewBridge.itemAt(0).send({action: action, generation: sequence, instance: page.id})
        return true
    }
    Repeater {
        id: aliasBridge
        model: aliasState
        delegate: Item {
            readonly property var info: JSON.parse(model.snapshot)
            onInfoChanged: window.aliasInfo = info
            Component.onCompleted: window.aliasInfo = info
            function send(value) { model.command = JSON.stringify(value) }
        }
    }
    Repeater {
        id: favoriteBridge
        model: favoriteState
        delegate: Item {
            readonly property var info: JSON.parse(model.snapshot)
            onInfoChanged: window.favoriteInfo = info
            Component.onCompleted: window.favoriteInfo = info
            function send(value) { model.command = JSON.stringify(value) }
        }
    }
    Repeater {
        id: shortcutCopyBridge
        model: shortcutCopyState
        delegate: Item { function send(value) { model.command = JSON.stringify(value) } }
    }
    Repeater {
        id: rankingResetBridge
        model: rankingResetState
        delegate: Item {
            readonly property var info: JSON.parse(model.snapshot)
            onInfoChanged: window.rankingResetInfo = info
            Component.onCompleted: window.rankingResetInfo = info
            function send(value) { model.command = JSON.stringify(value) }
        }
    }
    function requestGlobalRankingReset(operation) {
        const bridge = rankingResetBridge.itemAt(0)
        if (!bridge) return false
        bridge.send({action: "reset-all", operation: operation, id: searchInfo.selected_id || ""})
        return true
    }
    readonly property var calculatorInfo: calculatorContext && calculatorContext.state
        ? JSON.parse(calculatorContext.state.snapshot) : ({visible: false, settings: {}})
    readonly property bool calculatorPending: currentScreen.type === "search" && !!searchContext
        && (calculatorInfo.input_revision !== searchContext.calculatorInputRevision || calculatorInfo.status === "loading")
    readonly property bool searchPresentationPending: !!searchInfo.loading
        || (calculatorPending && presentedTargetKind === "calculator"
            && searchContext.deliberateMoveRevision !== searchContext.calculatorInputRevision)
    function updateResultPresentation() {
        if (!searchContext) return
        // Each producer commits its own complete display; actions still use the live snapshots.
        if (!calculatorPending) calculatorPresentation = calculatorInfo
        if (searchPresentationPending) return
        presentedTargetKind = selectedTarget.kind
        searchFooterActions = baseContextActions
    }
    onSearchPresentationPendingChanged: updateResultPresentation()
    onCalculatorInfoChanged: updateResultPresentation()
    onSelectedTargetChanged: updateResultPresentation()
    onBaseContextActionsChanged: updateResultPresentation()
    readonly property var shortcutContext: shortcutPanel.count ? shortcutPanel.itemAt(0) : null
    readonly property var shortcutFormInfo: shortcutForm.item ? shortcutForm.item.info : ({active: false})
    readonly property var aliasFormInfo: aliasForm.item ? aliasForm.item.info : ({active: false})
    readonly property bool aliasFormOpen: currentScreen.type === "alias-editor"
    readonly property bool shortcutFormOpen: currentScreen.type === "shortcut-form"
    onAliasFormInfoChanged: syncFormScreen("alias-editor", aliasFormInfo)
    onShortcutFormInfoChanged: syncFormScreen("shortcut-form", shortcutFormInfo)
    readonly property var shortcutDeletion: shortcutFormInfo.deletion || ({active: false, busy: false})
    readonly property string shortcutFormLabel: shortcutFormInfo.editing ? "Edit shortcut" : "Create shortcut"
    readonly property string aliasFormLabel: aliasFormInfo.editing ? "Edit Alias" : "Assign Alias"
	readonly property var shortcutGroupFormInfo: shortcutGroupForm.item
		? shortcutGroupForm.item.info : ({active: false, instance: 0, revision: 0, dirty: false, busy: false})
	readonly property bool shortcutGroupsOpen: currentScreen.type === "shortcut-groups"
    readonly property var groupDeletion: groupManagementPanel.item
        ? groupManagementPanel.item.info.deletion || ({active: false, busy: false}) : ({active: false, busy: false})
	readonly property bool shortcutGroupFormOpen: currentScreen.type === "shortcut-group-form"
	readonly property string groupFormLabel: shortcutGroupFormInfo.editing ? "Edit Shortcut Group" : "Create Shortcut Group"
	onShortcutGroupFormInfoChanged: {
		syncFormScreen("shortcut-group-form", shortcutGroupFormInfo)
	}
    property var confirmationInfo: ({active: false})
    readonly property bool confirmationActive: !!confirmationInfo.active
        || !!confirmationDialog.item && confirmationDialog.item.active
    readonly property bool confirmationBlocked: onboarding || !!shortcutInfo.recording || notificationFocused
        || translationPopupActive
        || (nativePopupActive || settingsWindow && settingsWindow.nativePopupActive) && !confirmationActive
    property Item confirmationInvokingFocus: null
    property var confirmationEditor: null
    property var confirmationScroll: []
    property bool confirmationRestorePending: false
    property string confirmationSettingsRoute: ""
    property int confirmationFocusEpoch: 0
    onConfirmationBlockedChanged: updateConfirmationAvailability()
    onConfirmationActiveChanged: {
        updateConfirmationAvailability()
        if (!confirmationActive && launchRepeater.count) launchRepeater.itemAt(0).send({action: "navigation-ready"})
        if (!confirmationActive) Qt.callLater(function() {
            window.applySettingsRoute()
            window.restoreConfirmationFocus()
        })
    }
    function updateConfirmationAvailability(visible) {
        const bridge = confirmationBridge.itemAt(0)
        if (bridge) bridge.send({action: "availability",
            visible: visible === undefined ? window.visible || settingsOpen : visible,
            allowed: !confirmationBlocked})
    }
    function usableFocus(item, host) {
        if (host && !host.visible) return false
        if (!item || !item.Window || item.Window.window !== (host || window)) return false
        for (let owner = item; owner; owner = owner.parent)
            if (!owner.visible || !owner.enabled) return false
        return true
    }
    function restoreConfirmationFocus() {
        const host = decisionHost || window
        if (!confirmationRestorePending) return
        if (!host.visible) {
            confirmationRestorePending = false
            confirmationInvokingFocus = null
            decisionHost = null
            return
        }
        if (confirmationActive || nativePopupActive
                || settingsWindow && settingsWindow.nativePopupActive || shortcutInfo.recording || onboarding) return
        const route = host === settingsWindow && settingsWindow.navigation.current
            ? JSON.stringify(settingsWindow.navigation.current.route) : ""
        const target = route === confirmationSettingsRoute && usableFocus(confirmationInvokingFocus, host)
            ? confirmationInvokingFocus : null
        confirmationRestorePending = false
        confirmationInvokingFocus = null
        if (target) {
            target.forceActiveFocus(Qt.TabFocusReason)
            if (confirmationEditor) {
                const editor = confirmationEditor
                if (editor.start !== editor.end)
                    target.select(editor.cursor === editor.start ? editor.end : editor.start,
                        editor.cursor === editor.start ? editor.start : editor.end)
                else target.cursorPosition = editor.cursor
            }
            for (const scroll of confirmationScroll)
                if (scroll.item) { scroll.item.contentX = scroll.x; scroll.item.contentY = scroll.y }
        }
        else if (host === settingsWindow)
            settingsWindow.restoreView()
        else restoreFormOrSearchFocus()
        confirmationEditor = null
        confirmationScroll = []
        decisionHost = null
    }
    function presentConfirmation() {
        if (!confirmationDialog.item) return
        if (!confirmationInfo.active) { confirmationDialog.item.dismiss(); return }
        if (!decisionHost) decisionHost = settingsWindow && settingsWindow.active ? settingsWindow : window
        if (!decisionHost.visible) { confirmationDialog.item.dismiss(); return }
        if (confirmationDialog.item.inspect().id === confirmationInfo.id && confirmationDialog.item.active) return
        if (actionPanel.item && actionPanel.item.opened) actionPanel.item.close(true)
        if (settingsWindow && settingsWindow.actionsPanel && settingsWindow.actionsPanel.opened)
            settingsWindow.actionsPanel.close(true)
        confirmationInvokingFocus = decisionHost.activeFocusItem
        const editor = confirmationInvokingFocus
        confirmationEditor = editor && editor.cursorPosition !== undefined
            ? {cursor: editor.cursorPosition, start: editor.selectionStart, end: editor.selectionEnd} : null
        const scroll = []
        for (let item = editor; item; item = item.parent)
            if (item.contentY !== undefined && item.contentX !== undefined)
                scroll.push({item: item, x: item.contentX, y: item.contentY})
        confirmationScroll = scroll
        confirmationSettingsRoute = decisionHost === settingsWindow && settingsWindow.navigation.current
            ? JSON.stringify(settingsWindow.navigation.current.route) : ""
        confirmationRestorePending = true
        confirmationFocusEpoch++
        confirmationDialog.item.hostWindow = decisionHost
        confirmationDialog.item.present(confirmationInfo)
        if (decisionHost === window) launcher.query = confirmationDialog.item.cancelControl
    }
    function openShortcutFormFromCommand(groupID) {
        if (!shortcutForm.item || shortcutFormInfo.active || !screenEntryAllowed("shortcut-form")) return false
        shortcutForm.item.request("open", {group_id: groupID || "general"})
        return shortcutFormOpen
    }
    function leaveShortcutForm() {
        if (!shortcutFormOpen || shortcutFormInfo.busy || confirmationActive || confirmationBlocked) return false
        closeActions()
        prepareConfirmation(window)
        updateConfirmationAvailability()
        return shortcutForm.item.request("leave", {navigation: "back"})
    }
    function leaveShortcutGroupForm() {
        if (!shortcutGroupFormOpen || shortcutGroupFormInfo.busy || confirmationActive || confirmationBlocked) return false
        closeActions()
        prepareConfirmation(window)
        updateConfirmationAvailability()
        return shortcutGroupForm.item.request("leave")
    }
    function leaveAliasForm() {
        if (!aliasFormOpen || aliasFormInfo.busy || confirmationActive || confirmationBlocked) return false
        closeActions()
        prepareConfirmation(window)
        updateConfirmationAvailability()
        return aliasForm.item && aliasForm.item.cancel()
    }
    function restoreFormOrSearchFocus() {
        launcher.query = confirmationActive && confirmationDialog.item ? confirmationDialog.item.cancelControl
            : currentFocusControl()
        if (window.visible && !confirmationActive && !nativePopupActive && !notificationFocused
                && !shortcutInfo.recording && !(settingsWindow && (settingsWindow.nativePopupActive || settingsWindow.active))
                && usableFocus(launcher.query)) launcher.query.forceActiveFocus()
    }
    property int actionEpoch: 0
    property var actionHost: runixActionHostComponent.createObject(contentItem, {
        host: window, copyQuery: Qt.binding(() => window.actionSurface === "search" && window.searchContext
            ? window.searchContext.queryControl : null)
    })
    readonly property var actionsPanel: actionPanel.item
    readonly property string actionInteraction: notificationFocused || applicationPreviewOpen ? "detail"
        : aliasFormOpen || shortcutFormOpen || shortcutGroupFormOpen || currentScreen.type === "translate"
            || currentScreen.type === "notes-editor" ? "form" : "list"
    readonly property var contextActions: actionHost ? actionHost.actions : []
    readonly property var baseContextActions: actionHost ? actionHost.compose(rawBaseContextActions.map(value =>
        dataEditingPaused && dataMutationAction(value.id) ? Object.assign({}, value, {enabled: false}) : value)) : []
    function dataMutationAction(id) {
        if (notesOpen) return ["copy-markdown", "copy-plain", "mode", "recently-deleted"].indexOf(id) < 0
        if (aliasFormOpen || shortcutFormOpen || shortcutGroupFormOpen)
            return id !== "cancel-alias" && id !== "cancel-group-form"
        if (shortcutGroupsOpen) return ["create-group", "edit-group", "delete-group"].includes(id)
        return ["create-shortcut", "create-group", "edit-group", "pin", "unpin", "assign-alias", "edit-alias", "remove-alias", "edit-shortcut", "delete-shortcut",
            "assign-hotkey", "change-hotkey", "remove-hotkey", "recovery-check", "recovery-retry-all",
            "recovery-skip-session", "recovery-disable", "recovery-remove", "review-hotkey-recovery"].indexOf(id) >= 0
    }
    readonly property string actionSurface: notificationFocused ? "notification-details"
        : onboarding ? "shortcut"
        : currentScreen.type === "shortcut-form" ? "create-shortcut"
        : currentScreen.type === "translate-comparison" ? "translate"
        : searchScope(currentScreen.type) ? "search"
        : currentScreen.type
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
    readonly property bool groupPickerActive: shortcutGroupFormOpen && !!shortcutGroupForm.item
        && shortcutGroupForm.item.popupOpened
    readonly property bool nativePopupActive: {
        if (groupPickerActive) return true
        const children = Overlay.overlay ? Overlay.overlay.children : []
        for (const child of children)
            if (child.visible && !(child.children || []).some(item => item.runixTooltipContent)) return true
        return false
    }
    readonly property bool notificationFocused: !!notifications.item
        && !!notifications.item.expanded
    readonly property bool inputComposing: !!activeFocusItem && activeFocusItem.inputMethodComposing === true
    readonly property bool actionInputAllowed: window.visible && !nativePopupActive && !translationPopupActive && !notificationFocused
        && !confirmationActive && !shortcutInfo.recording && !inputComposing
    readonly property bool contextualInputAllowed: (window.visible || notificationFocused && feedbackHost === settingsWindow && settingsOpen)
        && !nativePopupActive && !(settingsWindow && settingsWindow.nativePopupActive)
        && !translationPopupActive
        && !confirmationActive && !shortcutInfo.recording && !inputComposing
    readonly property string actionContextKey: currentScreen.id + ":" + actionSurface + ":" + actionEpoch
        + ":" + dataEditingPaused + ":" + (actionSurface === "notification-details"
        ? JSON.stringify([notifications.item.expanded.id, notifications.item.expanded.action_revision])
        : actionSurface === "search"
        ? JSON.stringify(selectedTarget.kind === "calculator"
            ? ["calculator", calculatorInfo.input_revision, calculatorInfo.result_revision,
                searchInfo.generation, searchInfo.loading]
            : ["launchable", searchInfo.selected_id, searchInfo.generation,
                shortcutCreationAllowed,
                searchInfo.applied_generation, searchInfo.loading, searchInfo.selected_pinned,
                favoriteInfo.known, favoriteInfo.pending, favoriteInfo.operation,
                rankingResetInfo.known, rankingResetInfo.pending, rankingResetInfo.operation,
                aliasInfo.known, aliasInfo.pending, aliasInfo.operation,
                (aliasInfo.aliases || {})[searchInfo.selected_id], shortcutInfo.selected_target,
                shortcutInfo.choices, shortcutInfo.busy, shortcutInfo.recording, shortcutInfo.revision,
                shortcutInfo.backend_generation, shortcutInfo.target_revision])
        : actionSurface === "alias-editor" ? JSON.stringify([aliasFormInfo.instance,
            aliasFormInfo.revision, aliasFormInfo.busy, aliasFormInfo.submit_sequence])
        : actionSurface === "create-shortcut" ? JSON.stringify([shortcutFormInfo.instance,
            shortcutFormInfo.revision, shortcutFormInfo.busy, shortcutFormInfo.private_supported,
            shortcutFormInfo.groups_ready, shortcutFormInfo.group_hint])
        : actionSurface === "shortcut-group-form" ? JSON.stringify([shortcutGroupFormInfo.instance,
            shortcutGroupFormInfo.revision, shortcutGroupFormInfo.busy, shortcutGroupFormInfo.can_submit,
            shortcutGroupFormInfo.submit_sequence])
        : actionSurface === "shortcut-groups" && groupManagementPanel.item ? JSON.stringify([
			groupManagementPanel.item.info.generation, groupManagementPanel.item.selectedId,
			groupManagementPanel.item.query, dataEditorsReady, groupManagementPanel.item.info.status])
        : actionSurface === "notifications-history" ? (historyPanel.item ? historyPanel.item.actionRevision : "")
        : actionSurface === "translate" ? (translatePanel.item ? translatePanel.item.contextKey : "")
        : notesOpen && notesPanel.item ? notesPanel.item.contextKey
        : actionSurface === "hotkey-recovery" && recoveryPanel.item ? JSON.stringify([shortcutInfo.revision,
            shortcutInfo.backend_generation, shortcutInfo.target_revision,
            recoveryPanel.item.selectedKey, recoveryPanel.item.queryText,
            recoveryPanel.item.rows.map(row => [row.id, row.source_generation, row.state, row.can_retry, row.skipped])])
        : actionSurface === "shortcut" ? JSON.stringify([onboarding, shortcutInfo.saved, shortcutInfo.candidate,
            shortcutInfo.can_save, shortcutInfo.recording, shortcutInfo.capabilities, shortcutInfo.revision,
            shortcutInfo.backend_generation, shortcutInfo.target_revision, shortcutInfo.pending]) : "")
    readonly property var actionSemantics: ({
        "create-group": "create", "open-group": "folder", "edit-group": "edit", "delete-group": "delete",
        "submit-group": "save", "submit-alias": "save", "cancel-alias": "dismiss", submit: "save",
        "recovery-check": "refresh", "recovery-retry-all": "refresh", "recovery-change": "hotkey",
        "recovery-skip-session": "dismiss", "recovery-disable": "disable", "recovery-remove": "removeHotkey",
        copy: "copy", "copy-expression": "copy", "put-answer": "use", "refresh-rates": "refresh",
        "configure-calculator": "configure", "create-shortcut": "create", "manage-shortcut-groups": "folder",
        "review-hotkey-recovery": "hotkey", "preview-application": "details", pin: "favorite", unpin: "unfavorite",
        "edit-alias": "alias", "assign-alias": "alias", "remove-alias": "removeAlias", "reset-ranking": "reset",
        "configure-settings": "configure", "edit-shortcut": "edit", "delete-shortcut": "delete", "copy-url": "copy",
        "assign-hotkey": "hotkey", "change-hotkey": "hotkey", "remove-hotkey": "removeHotkey", leave: "dismiss"
    })
    readonly property var actionGroups: ({
        pin: "Quick Access", unpin: "Quick Access", "edit-alias": "Quick Access", "assign-alias": "Quick Access",
        "remove-alias": "Quick Access", "assign-hotkey": "Quick Access", "change-hotkey": "Quick Access",
        "remove-hotkey": "Quick Access", "refresh-rates": "Configuration", "configure-calculator": "Configuration",
        "reset-ranking": "Maintenance", "delete-shortcut": "Maintenance", "delete-group": "Maintenance",
        "create-group": "Collection", "create-shortcut": "Collection", "manage-shortcut-groups": "Collection",
        "recovery-retry-all": "Collection", "review-hotkey-recovery": "Runix"
    })
    readonly property var actionChords: ({
        "preview-application": "details", "edit-shortcut": "edit", "edit-group": "edit",
        "copy-url": "copy", copy: "copy", "copy-expression": "extended"
    })
    function primarySemantic(command) {
        switch (command) {
        case "notes-create": case "create-shortcut": return "create"
        case "notes-search": case "applications-search": case "commands-search": case "shortcuts-search": return "search"
        case "notifications-history": return "history"
        case "shortcuts-groups-manage": return "folder"
        default: return "open"
        }
    }
    function action(id, label, enabled, busy, destructive, role) {
        return {id: id, label: label, enabled: !!enabled, busy: !!busy, destructive: !!destructive,
                semantic: id === "primary" ? primarySemantic(searchInfo.selected_command) : actionSemantics[id],
                group: actionGroups[id] || "", chord: actionChords[id] || "",
                role: role || "", context: actionContextKey,
                busyLabel: actionSurface !== "search" ? "Working…"
                    : selectedTarget.kind === "calculator" ? "Updating…" : "Opening…"}
    }
    function notificationActions(entry, details, sourcesOnly, contextKey) {
        if (!notifications.item || !entry) return []
        return notifications.item.actionsFor(entry, details).filter(function(value) {
            return !sourcesOnly || !!value.sourceActionID
        }).map(function(value) {
            return Object.assign({}, value, {id: "notification:" + entry.id + ":" + value.id,
                role: details && value.id === "copy-message" ? "primary" : "",
                group: "Notifications", context: contextKey === undefined ? actionContextKey : contextKey,
                notificationRevision: value.revision,
                notificationAction: value})
        })
    }
    function dispatchNotificationAction(captured, entry) {
        return !!notifications.item && notifications.item.dispatchFor(captured, entry)
    }
    readonly property var rawContextActions: {
        if (notificationFocused) return notificationActions(notifications.item.expanded, true, false)
        const values = baseContextActions
        if (historyOpen && historyPanel.item)
            return values.concat(notificationActions(historyPanel.item.selectedEntry, false, true))
        if (!onboarding && !aliasFormOpen && notifications.item)
            return values.concat(notificationActions(notifications.item.currentEntry, false, false))
        return values
    }
    readonly property var footerNotificationAction: {
        if (!notifications.item || aliasFormOpen || notificationFocused || historyOpen) return null
        const values = notificationActions(notifications.item.currentEntry, false, true)
        return values.find(value => value.enabled && !value.busy) || null
    }
    readonly property var rawBaseContextActions: {
        if (applicationPreviewOpen && applicationPreviewPanel.item)
            return applicationPreviewPanel.item.actions.map(value => Object.assign({}, value, {context: actionContextKey}))
        if (notesOpen && notesPanel.item)
            return notesPanel.item.actions.map(value => Object.assign({}, value, {context: actionContextKey}))
        if (actionSurface === "translate" && translatePanel.item)
            return translatePanel.item.actions.map(function(value) {
                return Object.assign({}, value, {context: actionContextKey})
            })
        if (actionSurface === "notifications-history" && historyPanel.item)
            return historyPanel.item.contextActions.map(function(value) {
                return Object.assign({}, value, {context: actionContextKey, historyAction: value})
            })
        if (actionSurface === "shortcut-groups" && groupManagementPanel.item) {
            const panel = groupManagementPanel.item
            const values = [action("create-group", "Create Shortcut Group",
                dataEditorsReady && panel.info.status === "ready", false)]
            const target = panel.captureTarget(panel.selectedId)
            if (target) {
                const open = action("open-group", "Open Shortcut Group", !launchInfo.busy
                    && panel.info.status === "ready", launchInfo.busy, false, "primary")
                open.groupTarget = target
                values.unshift(open)
				const edit = action("edit-group", "Edit Shortcut Group", dataEditorsReady && panel.info.status === "ready", false)
                edit.groupTarget = target
                values.push(edit)
                if (target.id !== "general") {
                    const remove = action("delete-group", "Delete Shortcut Group…", !dataEditingPaused && !dataEditorsBusy
                        && panel.info.status === "ready" && !launchInfo.busy, groupDeletion.busy, true)
                    remove.groupTarget = target
                    values.push(remove)
                }
            }
            return values
        }
        if (actionSurface === "shortcut-group-form")
            return [action("submit-group", shortcutGroupFormInfo.editing ? "Save Changes" : "Create Shortcut Group",
                !dataEditingPaused && shortcutGroupFormInfo.can_submit && !shortcutGroupFormInfo.busy,
                shortcutGroupFormInfo.busy, false, "primary")]
        if (actionSurface === "alias-editor")
            return [action("submit-alias", "Save", !aliasFormInfo.busy, aliasFormInfo.busy, false, "primary"),
                action("cancel-alias", "Cancel", !aliasFormInfo.busy, aliasFormInfo.busy)]
        if (actionSurface === "create-shortcut")
            return [action("submit", "Submit", !shortcutFormInfo.busy
                && shortcutFormInfo.groups_ready && !shortcutFormInfo.group_hint
                && (!shortcutFormInfo.private || shortcutFormInfo.private_supported),
                shortcutFormInfo.busy, false, "primary")]
        if (actionSurface === "hotkey-recovery" && recoveryPanel.item) {
            const row = recoveryPanel.item.selectedRow
            const values = []
            const asksSystem = shortcutInfo.capabilities.Ownership === 2
            if (row) values.push(action("recovery-check", asksSystem ? "Retry…" : "Retry", !!row.can_retry,
                shortcutInfo.busy, false, "primary"))
            const retryable = recoveryPanel.item.rows.some(value => value.can_retry)
            values.push(action("recovery-retry-all", asksSystem ? "Retry All Failed Hotkeys…" : "Retry All Failed Hotkeys", retryable,
                shortcutInfo.busy))
            if (row) {
                values.push(action("recovery-change", "Change Hotkey", true, shortcutInfo.busy))
                values.push(action("recovery-skip-session", "Skip for This Session", !row.skipped, shortcutInfo.busy))
                values.push(action("recovery-disable", "Disable", true, shortcutInfo.busy))
                values.push(action("recovery-remove", "Remove Hotkey", true, shortcutInfo.busy))
            }
            return values
        }
        if (actionSurface === "search") {
            const collectionActions = shortcutCollection
                ? [action("create-shortcut", "Create Shortcut", shortcutCreationAllowed, false),
                    action("manage-shortcut-groups", "Manage Shortcut Groups", !launchInfo.busy, launchInfo.busy)] : []
            if ((shortcutInfo.recovery_rows || []).length || shortcutInfo.repair_required)
                collectionActions.push(action("review-hotkey-recovery", "Review Global Hotkeys", true, false))
            if (selectedTarget.kind === "calculator" && calculatorInfo.visible) {
                const eligible = calculatorInfo.copyable && calculatorContext && !searchInfo.loading
                    && calculatorInfo.input_revision === searchContext.calculatorInputRevision
                const values = calculatorInfo.copyable ? [action("copy", "Copy Answer", eligible, false, false, "primary"),
                    action("copy-expression", "Copy Expression and Answer", eligible),
                    action("put-answer", "Use Answer in Search", eligible, false, false, "secondary")] : []
                if (calculatorInfo.currency) values.push(action("refresh-rates", "Update Exchange Rates",
                    !calculatorInfo.refresh_busy, !!calculatorInfo.refresh_busy))
                values.push(action("configure-calculator", "Configure Calculator", true))
                return values.concat(collectionActions)
            }
            if (!searchInfo.selected_id) return collectionActions
            const ready = searchInfo.activation_enabled && !searchInfo.loading
            const values = [action("primary", searchInfo.primary_action || "Open Item",
                ready, launchInfo.busy, false, "primary")]
            if (searchInfo.selected_provider === "desktop")
                values.push(action("preview-application", "Show Details", ready, launchInfo.busy))
            if (["desktop", "shortcut", "runix", "note"].indexOf(searchInfo.selected_provider) >= 0) {
                const pin = action(searchInfo.selected_pinned ? "unpin" : "pin",
                    searchInfo.selected_pinned ? "Remove from Favorites" : "Add to Favorites",
                    ready && favoriteInfo.known && !shortcutDeletion.busy && !aliasInfo.pending,
                    favoriteInfo.pending || aliasInfo.pending || launchInfo.busy)
                pin.busyLabel = "Saving…"
                values.push(pin)
                if (aliasInfo.known && !aliasInfo.pending) {
                    const hasAlias = !!((aliasInfo.aliases || {})[searchInfo.selected_id])
                    values.push(action(hasAlias ? "edit-alias" : "assign-alias",
                        hasAlias ? "Edit Alias" : "Assign Alias", ready, false))
                    if (hasAlias) values.push(action("remove-alias", "Remove Alias", ready, false))
                }
                const reset = action("reset-ranking", "Reset Ranking…",
                    ready && rankingResetInfo.known && !rankingResetInfo.pending,
                    rankingResetInfo.pending)
                reset.busyLabel = "Resetting…"
                values.push(reset)
            }
            if (searchInfo.selected_command === "settings")
                values.push(action("configure-settings", "Configure General", ready, launchInfo.busy))
            if (searchInfo.selected_provider === "shortcut") {
                values.push(action("copy-url", "Copy URL", ready, launchInfo.busy || shortcutDeletion.busy))
                values.push(action("edit-shortcut", "Edit Shortcut", ready && !aliasInfo.pending,
                    launchInfo.busy || shortcutDeletion.busy || aliasInfo.pending))
                values.push(action("delete-shortcut", "Delete Shortcut…", ready && !aliasInfo.pending,
                    launchInfo.busy || shortcutDeletion.busy || aliasInfo.pending, true))
            }
            const choice = (shortcutInfo.choices || []).find(value => value.identity === searchInfo.selected_id)
            if (choice && (choice.available || choice.assigned)) {
                const available = ready && !shortcutInfo.busy && !shortcutInfo.recording && !rootHotkeyCaller
                const hotkey = action(choice.assigned ? "change-hotkey" : "assign-hotkey",
                    choice.assigned ? "Change Hotkey" : "Assign Hotkey", available, false)
                hotkey.commandChoice = choice
                values.push(hotkey)
                if (choice.assigned) {
                    const remove = action("remove-hotkey", "Remove Hotkey", available, false)
                    remove.commandChoice = choice
                    values.push(remove)
                }
            }
            return values.concat(collectionActions)
        }
        if (actionSurface === "shortcut" && shortcutContext) {
            const info = shortcutInfo, ready = !info.busy && !info.recording
            const values = onboardingShortcut.item ? onboardingShortcut.item.contextActions.slice() : []
            values.push(action("leave", "Not Now", ready, false))
            return values
        }
        return [] // Browser settings commit immediately; there is no Submit transaction.
    }
    function dispatchContextAction(captured, key) {
        return actionHost && actionHost.dispatch(captured, key)
    }
    function executeContextAction(current, captured) {
        if (dataEditingPaused && dataMutationAction(current.id)) return false
        if (captured.notificationAction) {
            if (!notifications.item || !current.notificationAction) return false
            const entry = notificationFocused ? notifications.item.expanded
                : historyOpen && historyPanel.item ? historyPanel.item.selectedEntry : notifications.item.currentEntry
            return notifications.item.dispatchFor(captured.notificationAction, entry)
        }
        if (notesOpen && notesPanel.item) return notesPanel.item.dispatch(current.id)
        if (applicationPreviewOpen && applicationPreviewPanel.item) return applicationPreviewPanel.item.dispatch(current.id)
        if (actionSurface === "hotkey-recovery") {
            if (current.id === "recovery-check") return retryRecovery(recoveryPanel.item.selectedRow)
            if (current.id === "recovery-retry-all") {
                if (!recoveryPanel.item || !recoveryPanel.item.rows.some(value => value.can_retry)) return false
                return recoveryRequest("recovery-retry-all", null)
            }
            const row = recoveryPanel.item ? recoveryPanel.item.selectedRow : null
            if (current.id === "recovery-change") return changeRecovery(row)
            if (row && ["recovery-skip-session", "recovery-disable", "recovery-remove"].includes(current.id))
                return recoveryRequest(current.id, row)
            return false
        }
        if (actionSurface === "shortcut-groups") {
            if (current.id === "create-group")
                return groupManagementPanel.item && groupManagementPanel.item.info.status === "ready"
                    && dataEditorsReady && openGroupForm("")
            if (!["open-group", "edit-group", "delete-group"].includes(current.id) || !groupManagementPanel.item
                    || groupManagementPanel.item.info.status !== "ready") return false
            const target = captured.groupTarget
            const panel = groupManagementPanel.item
            const row = target && panel.info.generation === target.generation
				? panel.visibleRows.find(value => value.id === target.id && value.revision === target.revision) : null
			if (!row) return false
            if (current.id === "open-group") return activateManagedGroup(target.id, target.generation)
            if (current.id === "delete-group") {
                if (dataEditingPaused || dataEditorsBusy || target.id === "general") return false
                prepareConfirmation(window)
                return panel.deleteGroup(target.id, target.revision, String(currentScreen.id))
            }
			return dataEditorsReady && openGroupForm(target.id, target.revision)
        }
        if (actionSurface === "shortcut-group-form" && shortcutGroupForm.item) {
            if (current.id === "submit-group") return !dataEditingPaused && shortcutGroupFormInfo.can_submit
                && shortcutGroupForm.item.submit()
            return false
        }
        if (actionSurface === "search" && current.id === "manage-shortcut-groups") {
            if (searchPresentationPending || launchInfo.busy || !launchRepeater.count) return false
            launchRepeater.itemAt(0).send({action: "runix-command", id: "shortcuts-groups-manage"})
            return true
        }
        if (actionSurface === "search" && current.id === "create-shortcut")
            return shortcutCreationAllowed && openShortcutFormFromCommand(shortcutGroupID)
        if (actionSurface === "search" && current.id === "review-hotkey-recovery")
            return !searchPresentationPending && openHotkeyRecovery()
        if (actionSurface === "search" && searchPresentationPending) return false
        if (actionSurface === "search" && current.id === "configure-settings") {
            if (onboarding || !searchContext || searchInfo.selected_command !== "settings"
                    || searchInfo.loading || !searchInfo.activation_enabled) return false
            return requestSettingsRoute("general")
        } else if (actionSurface === "search" && selectedTarget.kind === "calculator") {
            if (onboarding || !searchContext || !calculatorContext || !calculatorInfo.visible) return false
            if (current.id === "configure-calculator") return requestSettingsRoute("calculator")
            if (searchInfo.loading || calculatorInfo.input_revision !== searchContext.calculatorInputRevision) return false
            const operation = ({copy: "copy", "copy-expression": "copy-expression",
                "put-answer": "put-answer", "refresh-rates": "refresh-rates"})[current.id]
            if (!operation) return false
            calculatorContext.state.command = JSON.stringify({action: operation,
                input_revision: calculatorInfo.input_revision, result_revision: calculatorInfo.result_revision})
        } else if (actionSurface === "search") {
            if (onboarding || !searchContext) return false
            if (current.id === "primary") {
                const list = resultsItem()
                if (!list) return false
                list.activateCaptured({id: searchInfo.selected_id, generation: searchInfo.applied_generation})
            } else if (current.id === "copy-url") {
                const bridge = shortcutCopyBridge.itemAt(0)
                if (!bridge || searchInfo.selected_provider !== "shortcut") return false
                bridge.send({id: searchInfo.selected_id, generation: searchInfo.applied_generation})
            } else if (current.id === "preview-application") {
                return openApplicationPreview()
            } else if (current.id === "pin" || current.id === "unpin") {
                favoriteBridge.itemAt(0).send({id: searchInfo.selected_id,
                    generation: searchInfo.applied_generation, operation: favoriteInfo.operation,
                    pinned: current.id === "pin"})
            } else if (current.id === "reset-ranking") {
                const bridge = rankingResetBridge.itemAt(0)
                if (!bridge) return false
                prepareConfirmation(window)
                bridge.send({id: searchInfo.selected_id, generation: searchInfo.applied_generation,
                    operation: rankingResetInfo.operation})
            } else if (current.id === "edit-alias" || current.id === "assign-alias" || current.id === "remove-alias") {
                if (!aliasForm.item || !aliasBridge.itemAt(0)) return false
                const operation = aliasInfo.operation
                if (current.id === "remove-alias")
                    aliasBridge.itemAt(0).send({action: "remove", id: searchInfo.selected_id,
                        generation: searchInfo.applied_generation, operation: operation})
                else aliasForm.item.request("open", {id: searchInfo.selected_id,
                    generation: searchInfo.applied_generation, operation: operation})
            } else if (shortcutForm.item && (current.id === "edit-shortcut" || current.id === "delete-shortcut")) {
                prepareConfirmation(window)
                shortcutForm.item.request(current.id === "edit-shortcut" ? "open-edit" : "open-delete",
                    {target_id: searchInfo.selected_id, generation: searchInfo.applied_generation})
            } else if (["assign-hotkey", "change-hotkey", "remove-hotkey"].includes(current.id)) {
                const capturedChoice = captured.commandChoice
                const choice = (shortcutInfo.choices || []).find(value => capturedChoice
                    && value.identity === searchInfo.selected_id && value.id === capturedChoice.id
                    && value.identity === capturedChoice.identity
                    && value.source_generation === capturedChoice.source_generation
                    && JSON.stringify(value.target) === JSON.stringify(capturedChoice.target))
                if (!choice || shortcutInfo.busy || shortcutInfo.recording
                        || !searchContext || searchInfo.loading || !searchInfo.activation_enabled) return false
                return openRootHotkey(current.id === "remove-hotkey" ? "remove-item" : "record-item", choice)
            } else return false
        } else if (actionSurface === "alias-editor" && aliasForm.item) {
            if (current.id === "submit-alias") aliasForm.item.submit()
            else if (current.id === "cancel-alias") return leaveAliasForm()
            else return false
        } else if (actionSurface === "create-shortcut" && shortcutForm.item) {
            shortcutForm.item.submit()
        } else if (actionSurface === "translate" && translatePanel.item) {
            return translatePanel.item.request(current.id, {}, captured.contextKey)
        } else if (actionSurface === "notifications-history" && historyPanel.item) {
            prepareConfirmation(window)
            return historyPanel.item.dispatchCaptured(captured.historyAction)
        } else if (actionSurface === "shortcut") {
            if (current.id === "leave") {
                shortcutRequest("cancel")
                if (onboarding) shortcutRequest("skip")
                else return false
            } else shortcutRequest(current.id)
        } else return false
        return true
    }
    function toggleActions() {
        if (shortcutGroupFormOpen && shortcutGroupForm.item && shortcutGroupForm.item.popupOpened
                && shortcutGroupForm.item.closePicker()) return
        if (actionSurface === "search" && searchPresentationPending || onboarding) return
        if (actionHost) actionHost.toggleActions()
    }
    Instantiator {
        model: [
            {sequence: "Ctrl+Shift+C", action: "copy"},
            {sequence: "Ctrl+Shift+P", action: "change-source"},
            {sequence: "Ctrl+P", action: "change-target"},
            {sequence: "Ctrl+S", action: "swap"}
        ]
        delegate: PhysicalShortcut {
            required property var modelData
            sequence: modelData.sequence
            parent: window.contentItem
            enabled: window.currentScreen.type === "translate" && window.actionInputAllowed
                && !(actionPanel.item && actionPanel.item.opened)
            onActivated: {
                const action = window.contextActions.find(value => value.id === modelData.action)
                window.dispatchContextAction(action, window.actionContextKey)
            }
        }
    }
    function shortcutRequest(action, target) {
        if (dataEditingPaused) return
        const panel = shortcutPanel.itemAt(0)
        if (panel) panel.request(action, target)
    }
    function startShortcutSetup() {
        if (shortcutStarted) return
        shortcutStarted = true
        shortcutRequest("startup")
    }
    function openSettingsFromCommand() {
        if (!window.visible || onboarding || shortcutInfo.recording) return false
        return requestSettingsRoute()
    }
    property string pendingSettingsRoute: ""
    property bool pendingSettingsReopen: false
    function requestSettingsRoute(section) {
        const reopen = section === undefined
        if (reopen) section = "general"
        if (!section || shortcutInfo.recording || confirmationActive || nativePopupActive
                || translationPopupActive || settingsWindow && settingsWindow.nativePopupActive
                || shortcutFormOpen && shortcutFormInfo.busy || aliasFormOpen && aliasFormInfo.busy) return false
        if (shortcutStartupResolved && onboarding) return false
        closeActions()
        pendingSettingsRoute = section
        pendingSettingsReopen = reopen
        return applySettingsRoute() || !shortcutStartupResolved
    }
    function applySettingsRoute() {
        if (!pendingSettingsRoute || !shortcutStartupResolved || onboarding || confirmationActive) return false
        const section = pendingSettingsRoute
        const reopen = pendingSettingsReopen
        pendingSettingsRoute = ""
        pendingSettingsReopen = false
        const destination = section.split("#")
        const route = reopen && settingsWindow.navigation.current
            ? settingsWindow.navigation.current.route : {page: destination[0], anchor: destination[1] || ""}
        const accepted = settingsWindow.openRoute(route)
        if (accepted) {
            shortcutRequest("refresh", {action: "toggle"})
            useFeedbackHost(settingsWindow)
            if (settingsWindow.visible) requestVisibility("focus-settings")
        }
        return accepted
    }
    onShortcutStartupResolvedChanged: Qt.callLater(window.applySettingsRoute)
    onOnboardingChanged: { actionEpoch++; Qt.callLater(window.applySettingsRoute) }
    onNativePopupActiveChanged: if (!nativePopupActive) {
        Qt.callLater(function() {
            if (!window.nativePopupActive && launchRepeater.count)
                launchRepeater.itemAt(0).send({action: "navigation-ready"})
        })
        Qt.callLater(window.applySettingsRoute)
        Qt.callLater(window.restoreConfirmationFocus)
    }
    function secretStorageForeground() {
        const bridge = secretStorageCommands.itemAt(0)
        if (bridge) bridge.send()
    }
    Repeater {
        id: secretStorageCommands
        model: networkSettingsState
        delegate: Item {
            function send() { model.command = JSON.stringify({action: "foreground"}) }
            Component.onCompleted: if (window.visible || window.settingsOpen) send()
        }
    }
    onVisibleChanged: {
        if (visible) secretStorageForeground()
        if (visible && pendingHotkeyRecoveryOpen) {
            pendingHotkeyRecoveryOpen = false
            Qt.callLater(window.openHotkeyRecovery)
        }
        if (visible && shortcutInfo.startup_complete && ((shortcutInfo.recovery_rows || []).length || shortcutInfo.repair_required))
            recoveryNoticePending = true
        if (!visible && currentScreen.type === "hotkey-recovery")
            recoveryRequest("recovery-exit", null, String(currentScreen.id))
        if (!visible && rootHotkeyCaller) rootHotkeyRequest("cancel")
        if (!visible && screenStack.length) {
            if (notesPanel.item) notesPanel.item.request("hide")
            const entries = screenStack.slice()
            entries[entries.length - 1] = Object.assign({}, entries[entries.length - 1], {state: captureScreenState()})
            screenStack = entries
        }
        if (!visible && screenStack.some(screen => screen.type === "translate")) {
            screenStack = screenStack.filter(screen => screen.type !== "translate" && screen.type !== "translate-comparison")
            if (!screenStack.length) resetEmptySession()
            actionEpoch++
            pendingScreenRestore = null
            if (translatePanel.item) translatePanel.item.request("end")
        }
        if (!visible && retiringRoot) {
            if (currentScreen.id === retiringRoot) {
                retireSearchSession(currentScreen)
                screenStack = []
            }
            retiringRoot = 0
            resetEmptySession()
        }
        if (visible) {
            resetEmptySession()
            scheduleScreenRestore(screenStack[screenStack.length - 1].state)
        }
        if (visible) Qt.callLater(window.completeDesktopNotification)
        if (!visible && (!settingsWindow || !settingsWindow.active)) shortcutRequest("cancel")
        updateConfirmationAvailability()
        updateNotificationVisibility()
        if (!visible && decisionHost === window && confirmationDialog.item) {
            confirmationInvokingFocus = null
            confirmationDialog.item.dismiss()
        }
        if (!visible && feedbackHost === window) useFeedbackHost(settingsWindow)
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
            Component.onCompleted: send({action: "screen", instance: window.currentScreen.id})
            Connections {
                target: window
                function onVisibleChanged() { send({action: "visibility", visible: window.visible}) }
                function onCurrentScreenChanged() { send({action: "screen", instance: window.currentScreen.id}) }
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
        opacity: activeAppearance.rootOpacity
        gradient: Gradient {
            GradientStop { position: 0; color: activeAppearance.surfaces.root_0 }
            GradientStop { position: 0.25; color: activeAppearance.surfaces.root_25 }
            GradientStop { position: 0.5; color: activeAppearance.surfaces.root_50 }
            GradientStop { position: 0.7; color: activeAppearance.surfaces.root_70 }
            GradientStop { position: 1; color: activeAppearance.surfaces.root_100 }
        }
    }
    Component.onCompleted: {
        contentItem.Keys.priority = Keys.AfterItem
        contentItem.Keys.shortcutOverride.connect(function(event) {
            if (event.key === Qt.Key_Escape && event.modifiers === Qt.NoModifier)
                event.accepted = true
        })
        contentItem.Keys.pressed.connect(function(event) {
            if (window.actionHost && window.actionHost.handleKey(event)) return
            if (event.key !== Qt.Key_Escape || event.modifiers !== Qt.NoModifier || window.inputComposing) return
            event.accepted = true
            if (!event.isAutoRepeat) window.requestScreenExit(window.currentScreen.id)
        })
        const geometry = geometryCommands.itemAt(0).info
        windowPolicy.compositorPlacement = geometry.compositor_placement
        windowPolicy.savedSize = Qt.size(geometry.width, geometry.height)
        windowPolicy.attach(window)
        launcher.window = window
        if (!launcherStartHidden) requestVisibility("show")
        Qt.callLater(window.startShortcutSetup)
    }
    function requestVisibility(command) { visibilityCommand.itemAt(0).request(command) }
    Repeater {
        id: visibilityCommand
        model: launcherCommands
        delegate: Item { function request(command) { model.command = command } }
    }
    PhysicalShortcut {
        sequence: "Ctrl+,"
        enabled: window.visible && !window.onboarding && !window.shortcutInfo.recording
            && !window.confirmationActive && !window.nativePopupActive && !window.notificationFocused && !window.inputComposing
        onActivated: window.requestSettingsRoute()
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
    Repeater {
        id: shortcutPanel
        model: shortcutState
        delegate: Item {
            readonly property var info: JSON.parse(model.snapshot)
            function request(action, target, capture) {
                if (action === "recovery-exit") {
                    model.command = JSON.stringify(Object.assign({action: action}, capture || {}))
                    return
                }
                const request = {action: action, expected_revision: info.revision,
                    expected_generation: info.backend_generation, expected_target_revision: info.target_revision}
                if (target !== undefined && target !== null) request.target = target
                if (capture) Object.assign(request, capture)
                model.command = JSON.stringify(request)
            }
            onInfoChanged: {
                window.shortcutInfo = info
                if (window.shortcutStarted && (!info.busy || info.pending)) window.shortcutStartupResolved = true
                if (window.visible && info.startup_complete
                        && ((info.recovery_rows || []).length || info.repair_required)) window.recoveryNoticePending = true
                else if (info.startup_complete) window.recoveryNoticePending = false
                window.onboarding = !!info.onboarding
                window.validateRootHotkeyCaller()
                window.syncRootHotkeyRecorder()
            }
        }
    }
    ColumnLayout {
        enabled: !window.confirmationActive || !window.decisionHost || window.decisionHost === window
        anchors.fill: parent
        anchors.margins: window.applicationPreviewOpen ? 0 : runixControlStyle.contentInset
        anchors.topMargin: window.actionSurface === "search" || window.applicationPreviewOpen
            || window.shortcutGroupsOpen || window.historyOpen
            || window.currentScreen.type === "hotkey-recovery"
            || window.notesOpen
            ? 0 : runixControlStyle.contentInset
        anchors.bottomMargin: 0
        spacing: window.currentScreen.type === "notes-editor" ? 0 : 8
        Loader {
            id: applicationPreviewPanel
            objectName: "application-preview-panel"
            Layout.fillWidth: true
            Layout.fillHeight: true
            visible: window.applicationPreviewOpen
            sourceComponent: window.applicationPreviewOpen ? runixApplicationPreviewComponent : null
            onLoaded: {
                item.owner = window
                item.sequence = window.applicationPreviewInfo.sequence
                item.preview = Qt.binding(function() { return window.applicationPreviewInfo.preview })
                Qt.callLater(window.restoreFormOrSearchFocus)
            }
        }
        Loader {
            id: notesPanel
            objectName: "notes-panel"
            Layout.fillWidth: true
            Layout.fillHeight: true
            visible: window.notesOpen
            sourceComponent: runixNotesComponent
            onLoaded: item.owner = window
        }
        Loader {
            id: translatePanel
            objectName: "translate-panel"
            Layout.fillWidth: true
            Layout.fillHeight: true
            visible: window.translateOpen
            sourceComponent: runixTranslateComponent
            onLoaded: {
                item.owner = window
            }
        }
        Loader {
            id: historyPanel
            objectName: "notifications-history-panel"
            Layout.fillWidth: true
            Layout.leftMargin: -runixControlStyle.contentInset
            Layout.rightMargin: -runixControlStyle.contentInset
            Layout.fillHeight: true
            visible: window.historyOpen
            sourceComponent: runixHistoryComponent
            onLoaded: {
                item.actionHost = window.actionHost
                item.interactionActive = Qt.binding(function() { return window.visible && window.historyOpen })
                item.inputAllowed = Qt.binding(function() { return window.actionInputAllowed })
                item.detailsRequested.connect(function(entry, control) {
                    if (window.actionInputAllowed && notifications.item)
                        notifications.item.openDetails(entry, control)
                })
            }
        }
        Loader {
            id: recoveryPanel
            objectName: "hotkey-recovery-panel"
            Layout.fillWidth: true
            Layout.leftMargin: -runixControlStyle.contentInset
            Layout.rightMargin: -runixControlStyle.contentInset
            Layout.fillHeight: true
            visible: window.currentScreen.type === "hotkey-recovery"
            sourceComponent: runixHotkeyRecoveryComponent
            onLoaded: {
                item.owner = window
                item.info = Qt.binding(function() { return window.shortcutInfo })
                item.instanceID = Qt.binding(function() { return String(window.currentScreen.id) })
                item.inputAllowed = Qt.binding(function() { return window.actionInputAllowed
                    && !(actionPanel.item && actionPanel.item.opened) })
            }
        }
        Loader {
            id: aliasForm
            objectName: "alias-form-panel"
            Layout.fillWidth: true
            Layout.fillHeight: true
            visible: window.aliasFormOpen
            enabled: !window.dataEditingPaused
            sourceComponent: runixAliasFormComponent
            onLoaded: {
                item.interactionActive = Qt.binding(function() {
                    return window.visible && aliasForm.visible && !window.confirmationActive && !window.nativePopupActive
                        && !window.notificationFocused && !window.shortcutInfo.recording
                        && !(settingsWindow && settingsWindow.nativePopupActive)
                })
            }
        }
        Loader {
            id: groupManagementPanel
            objectName: "shortcut-groups-panel"
            Layout.fillWidth: true
            Layout.leftMargin: -runixControlStyle.contentInset
            Layout.rightMargin: -runixControlStyle.contentInset
            Layout.fillHeight: true
            visible: window.shortcutGroupsOpen
            sourceComponent: runixShortcutGroupsComponent
            onLoaded: {
                item.active = Qt.binding(() => window.shortcutGroupsOpen)
                item.manageAllowed = Qt.binding(() => window.dataEditorsReady)
                item.inputAllowed = Qt.binding(() => window.actionInputAllowed && !window.launchInfo.busy
                    && !(actionPanel.item && actionPanel.item.opened))
                item.groupOpened.connect((id, generation) => window.activateManagedGroup(id, generation))
                item.createRequested.connect(() => window.openGroupForm(""))
				item.editRequested.connect((id, revision) => window.openGroupForm(id, revision))
                item.groupsChanged.connect(ids => window.retireUnavailableGroups(ids))
            }
        }
        Loader {
            id: shortcutForm
            objectName: "shortcut-form-panel"
            Layout.fillWidth: true
            Layout.fillHeight: true
            visible: window.shortcutFormOpen
            enabled: !window.dataEditingPaused
            sourceComponent: runixShortcutFormComponent
            onLoaded: {
                item.interactionActive = Qt.binding(function() {
                    return window.visible && shortcutForm.visible && !window.confirmationActive && !window.nativePopupActive
                })
                item.navigationRequested.connect(function(route) {
                    if (route !== "back") return
                    window.syncFormScreen("shortcut-form", item.info)
                })
            }
        }
        Loader {
            id: shortcutGroupForm
            objectName: "shortcut-group-form-panel"
            Layout.fillWidth: true
            Layout.fillHeight: true
            visible: window.shortcutGroupFormOpen
            enabled: !window.dataEditingPaused
            sourceComponent: runixShortcutGroupFormComponent
            onLoaded: {
                item.overlayParent = window.contentItem
                item.pickerAllowed = Qt.binding(function() {
                    return window.visible && shortcutGroupForm.visible && !window.dataEditingPaused
                        && !window.confirmationActive && !window.notificationFocused && !window.shortcutInfo.recording
                        && !window.launchInfo.busy && !(settingsWindow && settingsWindow.nativePopupActive)
                        && !(actionPanel.item && actionPanel.item.opened)
                })
                item.pickerBottomInset = Qt.binding(function() {
                    return contextFooter.item && contextFooter.visible ? contextFooter.height : 0
                })
                item.interactionActive = Qt.binding(function() {
                    return window.visible && shortcutGroupForm.visible && !window.confirmationActive
                        && (!window.nativePopupActive || window.groupPickerActive)
                        && !window.notificationFocused && !window.shortcutInfo.recording
                        && !(settingsWindow && settingsWindow.nativePopupActive)
                        && !(actionPanel.item && actionPanel.item.opened)
                })
            }
        }
        Loader {
            id: onboardingShortcut
            Layout.fillWidth: true
            Layout.fillHeight: true
            visible: window.onboarding
            sourceComponent: visible ? runixShortcutSettingsComponent : null
            onLoaded: {
                item.onboarding = true
                item.info = Qt.binding(function() { return window.shortcutInfo })
                item.requested.connect(window.shortcutRequest)
            }
        }
        RowLayout {
            visible: window.onboarding
            Layout.fillWidth: true
            Item { Layout.fillWidth: true }
            Action {
                text: "Not now"
                enabled: !window.shortcutInfo.busy && !window.shortcutInfo.recording
                onClicked: window.shortcutRequest("skip")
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
                readonly property bool unavailable: model.unavailable
                readonly property var groupInfo: JSON.parse(model.group)
                function updateGroup() { model.command = window.shortcutGroupID }
                onGroupInfoChanged: window.shortcutGroupInfo = groupInfo
                Component.onCompleted: { updateGroup(); window.shortcutGroupInfo = groupInfo }
                Connections {
                    target: window
                    function onShortcutGroupIDChanged() { catalog.updateGroup() }
                }
                Repeater {
                    model: searchState
                    delegate: ColumnLayout {
                        id: search
                        objectName: "search-state"
                        readonly property var stateModel: model
                        Layout.fillWidth: true
                        Layout.fillHeight: true
                        readonly property var info: JSON.parse(model.snapshot)
                        Component.onCompleted: {
                            window.searchContext = search
                            window.activateSearchSession(window.screenStack[window.screenStack.length - 1])
                        }
                        Component.onDestruction: { if (window.searchContext === search) window.searchContext = null }
                        property int consumedReplacementRevision: 0
                        property int consumedInitialResultRevision: -1
                        property int deliberateMoveRevision: -1
                        property int consumedAliasQueryRevision: -1
                        function observeSearch() {
                            if (info.loading || consumedAliasQueryRevision === info.query_revision) return
                            consumedAliasQueryRevision = info.query_revision
                            if (!info.exact_alias_id || deliberateMoveRevision === calculatorInputRevision) return
                            window.selectedTarget = {kind: "launchable"}
                            if (results.item) {
                                const index = info.row_ids.indexOf(info.exact_alias_id)
                                if (index >= 0) results.item.select(index)
                            }
                        }
                        onInfoChanged: { observeSearch(); observeCalculator() }
                        function observeCalculator() {
                            if (window.currentScreen.type !== "search") return
                            const info = window.calculatorInfo
                            if (info.replacement_revision > consumedReplacementRevision) {
                                consumedReplacementRevision = info.replacement_revision
                                const replacement = info.replacement_text || ""
                                search.submitQuery(replacement)
                                if (query.item && query.item.editor) query.item.editor.cursorPosition = replacement.length
                                return
                            }
                            if (info.visible && info.initial_selection && !search.info.loading
                                    && info.input_revision === calculatorInputRevision
                                    && consumedInitialResultRevision !== info.result_revision) {
                                consumedInitialResultRevision = info.result_revision
                                if (deliberateMoveRevision !== calculatorInputRevision && !search.info.exact_alias_id)
                                    window.selectedTarget = {kind: "calculator"}
                            } else if (!info.visible && info.status !== "loading"
                                    && window.selectedTarget.kind === "calculator") {
                                window.selectedTarget = {kind: "launchable"}
                                if (results.item && results.item.info.selected_index < 0) results.item.select(0)
                            }
                            window.updateResultPresentation()
                        }
                        property int calculatorInputRevision: 0
                        readonly property bool calculatorActive: window.visible && catalog.visible
                            && window.currentScreen.type === "search" && window.actionSurface === "search" && !window.onboarding
                        onCalculatorActiveChanged: updateCalculatorActive()
                        function submitQuery(text) {
                            if (text === info.query) return
                            if (window.currentScreen.type === "search") {
                                calculatorInputRevision++
                                if (calculatorContext && calculatorContext.state)
                                    calculatorContext.state.command = JSON.stringify({action: "query", text: text,
                                        input_revision: calculatorInputRevision})
                            }
                            window.selectedTarget = {kind: "launchable"}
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
                            if (window.actionSurface !== "search" || window.searchPresentationPending) return false
                            if (target) {
                                if (target.generation !== searchInfo.applied_generation) return false
                                const index = searchInfo.row_ids.indexOf(target.id)
                                if (index < 0 || !results.item || !results.item.select(index)) return false
                            }
                            return window.actionHost.invokeRole("primary")
                        }
                        function activateCalculator(captured) {
                            if (!captured || !actionInputAllowed || selectedTarget.kind !== "calculator" || !calculatorContext
                                    || searchInfo.loading || !calculatorInfo.visible || !calculatorInfo.copyable
                                    || captured.input_revision !== calculatorInfo.input_revision
                                    || captured.input_revision !== calculatorInputRevision
                                    || captured.result_revision !== calculatorInfo.result_revision) return
                            window.actionHost.invokeRole("primary")
                        }
                        readonly property Item queryControl: query.item ? query.item.editor : null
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
                            Layout.fillWidth: true
                            Layout.leftMargin: -runixControlStyle.contentInset
                            Layout.rightMargin: -runixControlStyle.contentInset
                            // Keep drag targets above the editor and outside its text region.
                            MouseArea {
                                z: 1
                                anchors.left: parent.left
                                anchors.top: parent.top
                                anchors.bottom: parent.bottom
                                width: 44
                                onPressed: windowPolicy.startMove()
                            }
                            MouseArea {
                                z: 1
                                anchors.left: parent.left
                                anchors.right: parent.right
                                anchors.top: parent.top
                                height: 6
                                onPressed: windowPolicy.startMove()
                            }
                            sourceComponent: runixCollectionQueryComponent
                            onLoaded: {
                                item.launcherSearch = true
                                item.pageNavigation = true
                                item.placeholderText = Qt.binding(() => window.currentScreen.type === "applications-search"
                                    ? "Search applications…" : window.currentScreen.type === "commands-search"
                                    ? "Search commands…" : "Search applications, shortcuts and commands…")
                                item.editor.objectName = "search-query"
                                item.editor.Accessible.name = Qt.binding(() => window.currentScreen.type === "applications-search"
                                    ? "Search applications" : window.currentScreen.type === "commands-search"
                                    ? "Search commands" : "Search applications, shortcuts and commands")
                                item.text = Qt.binding(function() { return search.info.query || "" })
                                item.queryEdited.connect(function(text) { search.submitQuery(text) })
                                item.moveRequested.connect(search.moveSelection)
                                item.primaryRequested.connect(function() { window.actionHost.invokeRole("primary") })
                                item.pageRequested.connect(function(delta) { search.moveSelection(delta * 6) })
                                updateFocus()
                            }
                            function updateFocus() { window.restoreFormOrSearchFocus() }
                            Connections {
                                target: window
                                function onSearchResetSignalChanged() { search.resetSearch() }
                                function onOnboardingChanged() { query.updateFocus() }
                            }
                        }
                        RowLayout {
                            Layout.fillWidth: true
                            visible: window.recoveryNoticePending && window.actionSurface === "search"
                            Notice {
                                Layout.fillWidth: true
                                text: "Some saved shortcuts need attention. Their hotkeys are still saved."
                                hue: "yellow"
                            }
                            Loader {
                                sourceComponent: runixButtonComponent
                                onLoaded: {
                                    item.text = "Review Global Hotkeys"
                                    item.clicked.connect(function() { window.openHotkeyRecovery() })
                                }
                            }
                            Loader {
                                sourceComponent: runixButtonComponent
                                onLoaded: {
                                    item.text = "Dismiss"
                                    item.clicked.connect(function() { window.recoveryNoticePending = false })
                                }
                            }
                        }
                        Repeater {
                            model: calculatorState
                            delegate: Loader {
                                id: calculatorCard
                                objectName: "calculator-card"
                                Layout.fillWidth: true
                                visible: window.currentScreen.type === "search" && !!window.calculatorPresentation.visible
                                sourceComponent: runixCalculatorCardComponent
                                onLoaded: {
                                    item.info = Qt.binding(function() { return window.calculatorPresentation })
                                    item.inputAllowed = Qt.binding(function() {
                                        return window.actionInputAllowed && !window.searchInfo.loading
                                            && !window.calculatorPending
                                    })
                                    item.selected = Qt.binding(function() {
                                        return window.presentedTargetKind === "calculator"
                                    })
                                    item.helpAllowed = Qt.binding(function() { return window.actionInputAllowed })
                                    item.helpRequested.connect(function() {
                                        if (window.actionInputAllowed && window.calculatorInfo.visible)
                                            model.command = JSON.stringify({action: "help"})
                                    })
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
                            Layout.leftMargin: -runixControlStyle.contentInset
                            Layout.rightMargin: -runixControlStyle.contentInset
                            sourceComponent: resultListComponent
                            onLoaded: {
                                item.activationHost = window
                                item.state = model
                                item.hotkeyChoices = Qt.binding(() => window.shortcutInfo.choices || [])
                                item.keyRouter = function(event, editor) {
                                    return query.item ? query.item.routeKey(event, editor) : false
                                }
                                item.additionalResultsPending = Qt.binding(function() {
                                    return window.calculatorPending
                                })
                                item.additionalResultsVisible = Qt.binding(function() {
                                    return window.currentScreen.type === "search" && !!window.calculatorPresentation.visible
                                })
                                item.visible = Qt.binding(function() {
                                    return window.currentScreen.type !== "search"
                                        || !window.calculatorPresentation.visible || results.item.info.count > 0
                                        || results.item.searchProgressVisible
                                })
                                item.providerLoading = Qt.binding(function() { return catalog.loading })
                                item.providerUnavailable = Qt.binding(function() { return catalog.unavailable })
                                item.emptyActionText = Qt.binding(() => window.shortcutCollection ? "Create shortcut" : "")
                                item.emptyActionEnabled = Qt.binding(() => window.shortcutCreationAllowed
                                    && window.contextualInputAllowed)
                                item.emptyActionRequested.connect(function() {
                                    const create = window.contextActions.find(value => value.id === "create-shortcut")
                                    if (create) window.dispatchContextAction(create, create.context)
                                })
                                item.selectionVisible = Qt.binding(function() {
                                    return window.presentedTargetKind === "launchable"
                                })
                                item.onMoveBoundary = function(delta) {
                                    if (delta < 0 && window.currentScreen.type === "search" && calculatorInfo.visible) {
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
            readonly property bool documentOverlay: window.currentScreen.type === "notes-editor"
            Layout.topMargin: documentOverlay && item ? -item.statusHeight : 0
            Layout.fillWidth: true
            sourceComponent: runixActionFooterComponent
            onLoaded: {
                item.actionHost = window.actionHost
                item.toggleRequested.connect(window.toggleActions)
                window.bindNotificationFooter(item, window)
                item.overlayStatus = Qt.binding(() => contextFooter.documentOverlay)
                item.contextLabel = Qt.binding(function() { return window.screenTitle })
                item.contextStatus = Qt.binding(() => window.currentScreen.type === "notes-editor" && window.notesInfo.dirty
                    ? "Unsaved Changes" : "")
                item.contextIcon = Qt.binding(function() { return window.screenIcon })
                item.screenIdentity = Qt.binding(function() { return window.currentScreen.id })
                item.backAvailable = Qt.binding(function() { return window.screenStack.length > 1 })
				item.cancelExit = Qt.binding(function() { return window.shortcutFormOpen || window.aliasFormOpen })
				item.backAllowed = Qt.binding(function() {
					return window.actionInputAllowed && !window.onboarding
						&& !(window.shortcutFormOpen && window.shortcutFormInfo.busy)
						&& !(window.aliasFormOpen && window.aliasFormInfo.busy)
						&& !(window.shortcutGroupFormOpen && window.shortcutGroupFormInfo.busy)
				})
                item.backRequested.connect(function(instance) { window.requestScreenExit(instance) })
                item.actions = Qt.binding(function() {
                    return window.notificationFocused ? [] : window.actionSurface === "search"
                        ? window.searchFooterActions : window.baseContextActions
                })
                item.presentationPending = Qt.binding(function() {
                    return window.actionSurface === "search" && window.searchPresentationPending
                })
                item.actionsAvailable = Qt.binding(function() {
                    return window.actionSurface === "search" && window.searchPresentationPending
                        ? window.searchFooterActions.length > 0 || window.contextActions.some(value => !!value.notificationAction)
                        : window.contextActions.length > 0
                })
                item.allowed = Qt.binding(function() { return window.actionInputAllowed && !window.onboarding })
                item.toggleAllowed = Qt.binding(function() { return window.contextualInputAllowed && !window.onboarding })
                item.primaryObjectName = Qt.binding(function() {
                    return window.actionSurface === "search" ? "search-primary-action" : "context-primary-action"
                })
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
                return window.transientFallbackFocus
            })
            item.bottomInset = Qt.binding(() => contextFooter.item?.actionPanelInset ?? 0)
            item.host = window.actionHost
        }
    }
    Repeater {
        id: confirmationBridge
        model: confirmationState
        delegate: Item {
            readonly property var info: JSON.parse(model.snapshot)
            function send(command) { model.command = JSON.stringify(command) }
            onInfoChanged: {
                window.confirmationInfo = info
                window.presentConfirmation()
                if (info.leave_token && settingsWindow)
                    settingsWindow.completeLeave(info.leave_token, !!info.leave_confirmed)
            }
            Component.onCompleted: window.updateConfirmationAvailability()
        }
    }
    Loader {
        id: confirmationDialog
        objectName: "confirmation-dialog"
        parent: window.decisionHost ? window.decisionHost.contentItem : window.contentItem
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
        parent: window.feedbackHost ? window.feedbackHost.contentItem : window.contentItem
        anchors.fill: parent
        z: 100
        sourceComponent: runixNotificationsComponent
        onLoaded: {
            item.hostWindow = Qt.binding(function() { return window.feedbackHost })
            item.presentationVisible = Qt.binding(function() { return window.visible || window.settingsOpen })
            item.searchControl = Qt.binding(function() {
                return window.feedbackHost === settingsWindow ? settingsWindow.actionFocusControl : launcher.query
            })
            item.footerControl = Qt.binding(function() { return window.feedbackFooter })
            item.guarded = Qt.binding(function() {
                return window.onboarding || window.aliasFormOpen || window.confirmationActive || window.nativePopupActive
                    || !!settingsWindow && settingsWindow.nativePopupActive
                    || !!actionPanel.item && actionPanel.item.opened
                    || window.translationPopupActive
                    || !!settingsWindow && !!settingsWindow.actionsPanel && settingsWindow.actionsPanel.opened
            })
            item.recording = Qt.binding(function() { return !!window.shortcutInfo.recording })
            item.historyAvailable = Qt.binding(function() {
                return !window.historyOpen && !window.aliasFormOpen && !window.onboarding && !window.launchInfo.busy
            })
            item.historyRequested.connect(window.requestNotificationsHistory)
            item.routeRequested.connect(function(route) {
                if (route === "hotkey-recovery") window.openHotkeyRecovery()
            })
            item.settingsRequested.connect(function(section) {
                if (notifications.item.expanded) notifications.item.closeDetails()
                window.requestSettingsRoute(section)
            })
            if (window.visible) Qt.callLater(window.completeDesktopNotification)
        }
    }
}
