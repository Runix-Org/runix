import Runix.Input 1.0
import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import QtQuick.Window

ApplicationWindow {
    id: settings
    property var owner
    objectName: "runix-settings-window"
    title: "runix Settings"
    visible: false
    transientParent: null
    flags: Qt.Window
    color: "transparent"
    width: 1000
    height: 700
    readonly property var navigation: routeBridge.count ? routeBridge.itemAt(0).info : ({})
    readonly property string page: navigation.current ? navigation.current.route.page : "general"
    readonly property var pages: navigation.pages || []
    readonly property var searchResults: navigation.searchResults || []
    readonly property var contentLanguageInfo: generalPage.languageInfo
    readonly property var formattingLocaleInfo: generalPage.formattingInfo
    readonly property bool searching: searchQuery.trim().length > 0
    property string searchQuery: ""
    property string selectedSearchID: ""
    readonly property int selectedSearchIndex: searchResults.findIndex(value => value.id === selectedSearchID)
    property var screenStack: [{id: 1, type: "settings", state: null}]
    property int nextScreenInstance: 2
    readonly property var currentScreen: screenStack[screenStack.length - 1]
	readonly property string screenTitle: currentScreen.type === "appearance-problems" ? "Theme problems"
	    : currentScreen.type === "appearance-themes" ? "Choose theme"
	    : currentScreen.type === "network-profile" ? "Proxy profile"
	    : currentScreen.type === "translator-languages" ? "Default languages"
	    : currentScreen.type === "calculator-sources" ? "Exchange rate sources"
        : currentScreen.type === "storage-details" ? "Storage details"
        : currentScreen.type === "storage-diagnostics" ? "Storage diagnostics"
        : currentScreen.type === "calculator-diagnostics" ? "Calculator diagnostics"
        : currentScreen.type === "third-party-licenses" ? "Third-party licenses"
        : currentScreen.type === "third-party-license" ? "Third-party license" : "Settings"
    property bool applyingNavigation: false
    function captureScreenState() {
        if (actionPanel.item && actionPanel.item.opened) actionPanel.item.close()
        if (!searching) saveView()
        const focus = activeFocusItem
        return {route: Object.assign({}, navigation.current.route),
            view: searching ? navigation.current.view : captureViewState(),
            query: searchQuery, selected: selectedSearchID, searchScroll: searchList.contentY,
            focusID: stableFocus(), focus: focus, editor: focus && focus.cursorPosition !== undefined
                ? {cursor: focus.cursorPosition, start: focus.selectionStart, end: focus.selectionEnd} : null}
    }
    function pushScreen(type) {
        if (screenStack.length >= 3) return 0
        const entries = screenStack.slice()
        const callerIndex = entries.length - 1
        entries[callerIndex] = Object.assign({}, entries[callerIndex], {state: captureScreenState()})
        const instance = nextScreenInstance++
        entries.push({id: instance, type: type, state: null})
        screenStack = entries
        return instance
    }
	function popScreen(instanceID) {
	    if (screenStack.length <= 1 || currentScreen.id !== instanceID) return false
	    screenStack = screenStack.slice(0, -1)
	    const state = currentScreen.state
        const callerID = currentScreen.id
        routeBridge.itemAt(0).send({action: "route", route: state.route})
        routeBridge.itemAt(0).send({action: "saveView", view: state.view})
        searchQuery = state.query
        routeBridge.itemAt(0).search(state.query)
        selectedSearchID = state.selected
        Qt.callLater(function() {
            if (!settings.visible || settings.currentScreen.id !== callerID || owner.confirmationActive) return
            settings.restoreView()
            searchList.contentY = state.searchScroll
            const target = settings.find(state.focusID || "", settings.contentItem)
            const focus = target && target.visible && target.enabled ? target
                : owner.usableFocus(state.focus, settings) ? state.focus : settings.actionFocusControl
            if (!focus) return
            focus.forceActiveFocus(Qt.OtherFocusReason)
            if (state.editor && focus === state.focus) {
                const editor = state.editor
                if (editor.start !== editor.end)
                    focus.select(editor.cursor === editor.start ? editor.end : editor.start,
                        editor.cursor === editor.start ? editor.start : editor.end)
                else focus.cursorPosition = editor.cursor
            }
        })
        return true
    }
    function syncEditorScreen(type, panel) {
        if (applyingNavigation || panel.editorOpen || currentScreen.type !== type) return
        popScreen(currentScreen.id)
    }
    function requestScreenExit(instanceID) {
        if (instanceID !== currentScreen.id || !visible || !contextualInputAllowed) return false
        if (actionPanel.item && actionPanel.item.opened) { actionPanel.item.close(); return true }
        if (owner.feedbackHost === settings && owner.closeNotificationDetails()) return true
        return requestNavigation({action: screenStack.length > 1 ? "pop" : "close", instance: instanceID})
    }
    onSearchResultsChanged: {
        if (selectedSearchIndex < 0) selectedSearchID = searchResults.length ? searchResults[0].id : ""
    }
    readonly property bool narrow: width < 800
    readonly property bool nativePopupActive: {
        if (page === "translator" && currentPanel && currentPanel.choicePopupActive) return true
        if (page === "appearance" && currentPanel && currentPanel.nativeDialogActive) return true
        const children = Overlay.overlay ? Overlay.overlay.children : []
        for (const child of children)
            if (child.visible && !(child.children || []).some(item => item.runixTooltipContent)) return true
        return false
    }
    readonly property bool inputComposing: !!activeFocusItem && activeFocusItem.inputMethodComposing === true
    readonly property bool contextualInputAllowed: visible && !inputComposing && !nativePopupActive
        && !owner.confirmationActive && !owner.shortcutInfo.recording
    readonly property bool actionInputAllowed: contextualInputAllowed && !owner.notificationFocused
    readonly property bool inputAllowed: actionInputAllowed
    readonly property Item transientFallbackFocus: actionFocusControl
    onNativePopupActiveChanged: if (!nativePopupActive) Qt.callLater(owner.restoreConfirmationFocus)
	readonly property bool dataEditingPaused: !!owner.dataEditingPaused
    readonly property var storageInfo: page === "storage" && storageSettings.item ? storageSettings.item.info : ({})
    readonly property bool dataEditorsBusy: !!focusedEditState && !!focusedEditState.pending
	    || !!generalPage.secretInfo.secret_busy
	    || page !== "storage" && !!currentPanel && (!!currentPanel.dirty
	        || !!currentPanel.info && !!currentPanel.info.busy || !!currentPanel.mutationBusy)
	readonly property var currentPanel: page === "appearance" ? appearanceSettings.item
        : currentScreen.type === "network-profile" ? networkSettings.item
	    : page === "calculator" ? calculatorSettings.item : page === "translator" ? translatorSettings.item
	    : page === "notes" ? notesSettings.item : page === "storage" ? storageSettings.item
	    : page === "about" ? aboutSettings.item : generalPage
    readonly property var actionFocusControl: searching ? settingsSearch.item
        : currentPanel && currentPanel.actionFocusControl ? currentPanel.actionFocusControl : categoryPicker.item
    readonly property string actionContextKey: owner.notificationFocused && owner.feedbackHost === settings
        ? owner.actionContextKey : currentScreen.id + ":" + currentScreen.type + ":" + searchQuery + ":" + page
        + ":" + (navigation.revision || 0) + ":"
        + (currentPanel && currentPanel.actionRevision !== undefined ? currentPanel.actionRevision : "")
        + ":" + JSON.stringify([owner.shortcutInfo.busy, owner.shortcutInfo.recording, owner.shortcutInfo.candidate])
    readonly property string actionInteraction: owner.notificationFocused && owner.feedbackHost === settings
        ? owner.actionInteraction : currentScreen.type.indexOf("third-party-") === 0 ? "list"
        : currentScreen.type.indexOf("calculator-") === 0 || currentScreen.type.indexOf("storage-") === 0 ? "detail"
        : currentScreen.type === "settings" ? "settings" : "form"
	readonly property var baseContextActions: {
	    if (searching || owner.dataEditingPaused && page !== "storage") return []
	    const panel = currentPanel
	    return panel && panel.contextActions ? panel.contextActions : []
	}
    readonly property var rawContextActions: {
        if (owner.notificationFocused && owner.feedbackHost === settings) return owner.rawContextActions
        if (owner.feedbackHost !== settings) return baseContextActions
        const footer = owner.feedbackFooter
        const notices = owner.notificationActions(footer ? footer.notificationEntry : null,
            false, false, actionContextKey)
        return baseContextActions.concat(notices)
    }
    readonly property var footerNotificationAction: contextActions.find(value => value.notificationAction
        && value.notificationAction.sourceActionID && value.enabled && !value.busy) || null
    readonly property var contextActions: actionHost ? actionHost.actions : []
    readonly property var actionFooter: contextFooter.item
    readonly property var actionsPanel: actionPanel.item
    property var actionHost: runixActionHostComponent.createObject(contentItem, {host: settings})
    property var trackedEditState: null
    readonly property var focusedEditState: activeFocusItem && activeFocusItem.editLifecycle
        ? activeFocusItem.editLifecycle : trackedEditState
    readonly property bool dirty: (!!currentPanel && !!currentPanel.dirty)
        || !!focusedEditState && (focusedEditState.dirty || focusedEditState.visibleError.length > 0)
    readonly property string draftRevision: page + ":" + (!currentPanel ? ""
        : currentPanel.draftRevision !== undefined ? currentPanel.draftRevision
        : currentPanel.actionRevision !== undefined ? currentPanel.actionRevision : "")
    property var pendingEditNavigation: null
    property var pendingNavigation: null
    property int leaveToken: 0
    property bool restoringView: false
    property bool restoredFocusOutsideViewport: false
    property string highlightedAnchor: ""
    property var highlightedControl: null
    property string pageFocusID: ""
    onActiveFocusItemChanged: {
        restoredFocusOutsideViewport = false
        if (activeFocusItem && activeFocusItem.editLifecycle) trackedEditState = activeFocusItem.editLifecycle
        let belongs = false
        for (let ancestor = activeFocusItem; ancestor; ancestor = ancestor.parent)
            if (ancestor === currentPanel) { belongs = true; break }
        if (belongs) {
            const name = stableFocus()
            if (name) pageFocusID = name
        }
    }
    function revealFocusedRow() {
        if (!visible || searching || restoringView || restoredFocusOutsideViewport
                || !currentPanel || !currentPanel.reveal || activeFocusItem === currentPanel) return
        for (let ancestor = activeFocusItem; ancestor; ancestor = ancestor.parent) {
            if (ancestor === currentPanel) {
                currentPanel.reveal(activeFocusItem)
                return
            }
        }
    }
    Connections {
        target: settings.currentPanel ? settings.currentPanel.contentItem : null
        ignoreUnknownSignals: true
        function onContentHeightChanged() { settings.revealFocusedRow() }
        function onHeightChanged() { settings.revealFocusedRow() }
    }
    palette: owner.palette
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
    Overlay.modal: Rectangle {
        property bool runixModalGuard: true
        color: runixControlStyle.scrim
    }
    component Action: Loader {
        id: action
        property string text: ""
        signal clicked()
        sourceComponent: runixButtonComponent
        onLoaded: {
            item.text = Qt.binding(function() { return action.text })
            item.clicked.connect(action.clicked)
        }
    }
    function find(name, root) {
        if (!root || !name) return null
        if (root.objectName === name) return root.item || root
        for (const child of root.children || []) {
            const value = find(name, child)
            if (value) return value
        }
        return null
    }
    function stableFocus() {
        let target = activeFocusItem
        while (target && target !== contentItem) {
            if (target.objectName) return target.objectName
            target = target.parent
        }
        return ""
    }
    function captureViewState() {
        const view = currentPanel && currentPanel.contentItem
        return {scroll: view && view.contentY !== undefined ? Math.max(0, view.contentY) : 0,
            focusId: pageFocusID}
    }
    function saveView() {
        if (restoringView || !navigation.current) return
        routeBridge.itemAt(0).send({action: "saveView", view: captureViewState()})
    }
    function updateSearch(query) {
        if (!inputAllowed) return false
        if (!searching && query.trim().length) saveView()
        searchQuery = query
        selectedSearchID = ""
        routeBridge.itemAt(0).search(query)
        return true
    }
    function clearSearch(restore) {
        searchQuery = ""
        routeBridge.itemAt(0).search("")
        if (restore) Qt.callLater(restoreView)
    }
    function focusSearch() {
        if (!inputAllowed || actionPanel.item && actionPanel.item.opened) return false
        if (settingsSearch.item) {
            settingsSearch.item.forceActiveFocus(Qt.ShortcutFocusReason)
            settingsSearch.item.selectAll()
        }
        return true
    }
    function selectSearch(index) {
        if (!searching || index < 0 || index >= searchResults.length) return false
        selectedSearchID = searchResults[index].id
        searchList.positionViewAtIndex(index, ListView.Contain)
        return true
    }
    function sameRoute(left, right) {
        return !!left && !!right && left.page === right.page
            && (left.object || "") === (right.object || "")
            && (left.anchor || "") === (right.anchor || "")
    }
    function activateSearch(result, query) {
        if (!inputAllowed || query !== searchQuery || !result) return false
        const current = searchResults.find(value => value.id === result.id)
        if (!current || !sameRoute(current.route, result.route)) return false
        return requestNavigation({action: "route", route: current.route})
    }
    function inspectSearch() {
        return {query: searchQuery, active: searching, selected_index: selectedSearchIndex,
            results: searchResults.map(function(value, index) {
                const row = searchList.itemAtIndex(index)
                const point = row ? row.mapToItem(settings.contentItem, 0, 0) : null
                return Object.assign({}, value, {hovered: !!row && row.hovered, pressed: !!row && row.pressed,
                    bounds: point ? {x: point.x, y: point.y, width: row.width, height: row.height} : null})
            })}
    }
    function searchKey(event) {
        if (inputComposing || !inputAllowed || event.modifiers !== Qt.NoModifier || !searching) return
        if (event.key === Qt.Key_Up || event.key === Qt.Key_Down) {
            if (searchResults.length)
                selectSearch((selectedSearchIndex + (event.key === Qt.Key_Down ? 1 : searchResults.length - 1))
                    % searchResults.length)
            event.accepted = true
        } else if (event.key === Qt.Key_Return || event.key === Qt.Key_Enter) {
            if (!event.isAutoRepeat) activateSearch(searchResults[selectedSearchIndex], searchQuery)
            event.accepted = true
        } else if (event.key === Qt.Key_Escape) {
            if (!event.isAutoRepeat) requestScreenExit(currentScreen.id)
            event.accepted = true
        }
    }
    function handleEscape(event) {
        if (event.key !== Qt.Key_Escape || event.modifiers !== Qt.NoModifier || event.isAutoRepeat
                || !contextualInputAllowed) return
        requestScreenExit(currentScreen.id)
        event.accepted = true
    }
    function requestNavigation(command) {
        if (!visible || !inputAllowed || owner.onboarding) return false
        if (command.instance !== undefined && command.instance !== currentScreen.id) return false
        if (!["route", "close", "pop"].includes(command.action)) return false
        if (page !== "storage" && currentPanel && currentPanel.info && currentPanel.info.busy) return false
        if (command.action === "route") {
            const route = routeBridge.itemAt(0).resolveRoute(command.route)
            if (!route) return false
            command = {action: "route", route: route, instance: currentScreen.id}
        }
        if (command.action === "route" && navigation.current
                && sameRoute(navigation.current.route, command.route)
                && !((currentScreen.type === "network-profile" || page === "translator") && currentPanel && currentPanel.editorOpen)) {
            if (searching) clearSearch(false)
            revealRoute()
            return true
        }
        if (focusedEditState) {
            if (focusedEditState.pending) return false
            if (focusedEditState.valid && focusedEditState.visibleError.length === 0)
                focusedEditState.finish()
            if (focusedEditState.pending) {
                pendingEditNavigation = {command: command, instance: currentScreen.id}
                return true
            }
        }
        const retainsThemeDraft = page === "appearance" && currentPanel && currentPanel.editorOpen
            && (command.action === "pop" && currentScreen.type === "appearance-problems"
                || command.action === "route" && command.route.page === "appearance"
                    && ["themes", "problems"].includes(command.route.object))
        if (dirty && !retainsThemeDraft) {
            if (pendingNavigation) return false
            pendingNavigation = {command: command, revision: draftRevision, token: ++leaveToken,
                instance: currentScreen.id, editState: focusedEditState}
            owner.prepareConfirmation(settings)
            owner.confirmationCommand({action: "discard-settings", token: leaveToken})
            if (!owner.confirmationActive) pendingNavigation = null
            return !!pendingNavigation
        }
        return applyNavigation(command)
    }
    function completeLeave(token, confirmed) {
        const pending = pendingNavigation
        if (!pending || pending.token !== token) return
        pendingNavigation = null
        if (pending.revision !== draftRevision || pending.instance !== currentScreen.id || !confirmed) return
        applyingNavigation = true
        if (currentPanel && currentPanel.discardDraft) currentPanel.discardDraft()
        if (pending.editState && pending.editState.cancel) pending.editState.cancel()
        applyNavigation(pending.command)
        applyingNavigation = false
    }
    Connections {
        target: settings.focusedEditState
        function onPendingChanged() {
            if (!settings.focusedEditState || settings.focusedEditState.pending
                    || !settings.pendingEditNavigation) return
            const pending = settings.pendingEditNavigation
            settings.pendingEditNavigation = null
            if (pending.instance === settings.currentScreen.id)
                settings.requestNavigation(pending.command)
        }
    }
    onDraftRevisionChanged: {
        if (pendingNavigation) {
            pendingNavigation = null
            owner.confirmationCommand({action: "cancel-settings"})
        }
    }
    function applyNavigation(command) {
        applyingNavigation = true
        if (!searching && screenStack.length === 1) saveView()
        if ((currentScreen.type === "network-profile" || page === "translator") && currentPanel && currentPanel.editorOpen && currentPanel.closeEditor)
            currentPanel.closeEditor()
        if (command.action === "pop") {
            const accepted = popScreen(command.instance)
            applyingNavigation = false
            return accepted
        }
        if (command.action === "close") {
            clearSearch(false)
            if (screenStack.length > 1) popScreen(currentScreen.id)
            applyingNavigation = false
            hide()
            if (owner.visible) {
                owner.requestActivate()
                Qt.callLater(owner.restoreFormOrSearchFocus)
            }
            return true
        }
		if (command.route.page === "appearance" && command.route.object === "themes") {
			if (currentScreen.type === "appearance-problems") popScreen(currentScreen.id)
			if (screenStack.length > 1 && currentScreen.type !== "appearance-themes")
				screenStack = screenStack.slice(0, 1)
			if (currentScreen.type !== "appearance-themes" && !pushScreen("appearance-themes")) {
				applyingNavigation = false
				return false
			}
			const accepted = routeBridge.itemAt(0).send(command)
			if (accepted) { clearSearch(false); Qt.callLater(restoreView) }
			applyingNavigation = false
			return accepted
		}
		if (command.route.page === "appearance" && command.route.object === "problems") {
			if (screenStack.length > 1 && currentScreen.type !== "appearance-themes"
					&& currentScreen.type !== "appearance-problems")
				screenStack = screenStack.slice(0, 1)
			if (currentScreen.type !== "appearance-problems") {
				if (currentScreen.type !== "appearance-themes" && !pushScreen("appearance-themes")) {
					applyingNavigation = false
					return false
				}
				if (!navigation.current || navigation.current.route.object !== "themes")
					routeBridge.itemAt(0).send({action: "route", route: {page: "appearance", object: "themes"}})
				if (!pushScreen("appearance-problems")) {
					applyingNavigation = false
					return false
				}
			}
			const accepted = routeBridge.itemAt(0).send(command)
			if (accepted) { clearSearch(false); Qt.callLater(restoreView) }
			applyingNavigation = false
			return accepted
		}
        if (command.route.page === "calculator" && ["sources", "diagnostics"].includes(command.route.object)) {
            const type = "calculator-" + command.route.object
            if (screenStack.length > 1 && currentScreen.type !== type)
                screenStack = screenStack.slice(0, 1)
            if (currentScreen.type !== type && !pushScreen(type)) {
                applyingNavigation = false
                return false
            }
            const accepted = routeBridge.itemAt(0).send(command)
            if (accepted) { clearSearch(false); Qt.callLater(restoreView) }
            applyingNavigation = false
            return accepted
        }
        if (command.route.page === "storage" && ["details", "diagnostics"].includes(command.route.object)) {
            const type = "storage-" + command.route.object
            if (currentScreen.type !== type && !pushScreen(type)) {
                applyingNavigation = false
                return false
            }
            const accepted = routeBridge.itemAt(0).send(command)
            if (accepted) { clearSearch(false); Qt.callLater(restoreView) }
            applyingNavigation = false
            return accepted
        }
        const licenseRoute = command.route.page === "about" &&
            (command.route.object === "licenses" || (command.route.object || "").indexOf("licenses/") === 0)
        if (licenseRoute) {
            const type = command.route.object === "licenses" ? "third-party-licenses" : "third-party-license"
            if (type === "third-party-licenses" && currentScreen.type === "third-party-license") {
                popScreen(currentScreen.id)
            } else {
                if (screenStack.length > 1 && currentScreen.type !== "third-party-licenses"
                        && currentScreen.type !== "third-party-license")
                    screenStack = screenStack.slice(0, 1)
                if (currentScreen.type !== type && !pushScreen(type)) {
                    applyingNavigation = false
                    return false
                }
            }
            const accepted = routeBridge.itemAt(0).send(command)
            if (accepted) { clearSearch(false); Qt.callLater(restoreView) }
            applyingNavigation = false
            return accepted
        }
        if (screenStack.length > 1) screenStack = screenStack.slice(0, 1)
        const accepted = routeBridge.itemAt(0).send(command)
        if (accepted) {
            clearSearch(false)
            Qt.callLater(restoreView)
        }
        applyingNavigation = false
        return accepted
    }
    function openRoute(route) {
        if (owner.onboarding || owner.shortcutInfo.recording || owner.confirmationActive || nativePopupActive) return false
        route = routeBridge.itemAt(0).resolveRoute(route)
        if (!route) return false
        if (visible) return requestNavigation({action: "route", route: route})
        const accepted = applyNavigation({action: "route", route: route})
        if (!accepted) return false
        const geometry = geometryCommands.itemAt(0)
        if (geometry.info.compositor_placement) {
            if (!geometry.showPending) {
                settingsWindowPolicy.savedSize = geometry.rememberedSize
                settingsWindowPolicy.applySize()
                geometry.showPending = true
                geometry.request("prepare")
            }
        } else {
            showPrepared()
        }
        return true
    }
    function showPrepared() {
        show()
        owner.useFeedbackHost(settings)
        owner.requestVisibility("focus-settings")
        Qt.callLater(restoreView)
    }
    Timer {
        id: viewRestoreTimer
        interval: 16
        onTriggered: settings.restoreView(true)
    }
    function restoreView(layoutReady) {
        if (!visible || searching || !navigation.current || owner.confirmationActive) return
        const entry = navigation.current
        if (!layoutReady && entry.view.scroll > 0
                || currentPanel && currentPanel.info && currentPanel.info.busy) {
            viewRestoreTimer.restart()
            return
        }
        pageFocusID = entry.view.focusId || ""
        const view = currentPanel && currentPanel.contentItem
        restoringView = true
        const target = find(entry.view.focusId || "", contentItem)
        const focus = target && target.visible && target.enabled ? target : actionFocusControl
        if (focus) {
            focus.forceActiveFocus(Qt.OtherFocusReason)
        }
        if (view && view.contentY !== undefined)
            view.contentY = Math.max(0, Math.min(entry.view.scroll || 0, Math.max(0, view.contentHeight - view.height)))
        restoredFocusOutsideViewport = false
        if (focus && view && view.contentY !== undefined && focus !== currentPanel) {
            const point = focus.mapToItem(view, 0, 0)
            restoredFocusOutsideViewport = point.y < 0 || point.y + focus.height > view.height
        }
        restoringView = false
        revealRoute()
    }
    function revealRoute() {
        if (searching || !navigation.current || !navigation.current.route.anchor) return
        const anchor = navigation.current.route.anchor
        // Appearance parameters are revealed directly on the stable settings page.
        const names = {login: "shortcut-autostart", "launcher-layout": "settings-window-reset",
            "content-language": "settings-content-language",
            "formatting-locale": "settings-formatting-locale",
            "reset-search-ranking": "settings-ranking-reset",
	        "secret-storage": "settings-secret-storage",
            "interface-scale": "settings-interface-scale", "toggle-shortcut": "shortcut-record",
            "tray-icon-color": "settings-tray-icon-color",
            "default-browser": "settings-default-browser", "proxy-mode": "network-proxy-mode",
            "proxy-configure": "network-proxy-configure",
            "rate-updates": "settings-calculator-interval", "appearance-mode": "settings-appearance-mode",
            "calculator-runtime": "settings-calculator-probe", "refresh-rates": "settings-calculator-refresh",
            "notes-retention": "settings-notes-retention",
            "storage-automatic": "settings-storage-automatic", "storage-optimize": "settings-storage-optimize",
            "storage-information": "settings-storage-details",
            "light-theme": "settings-light-theme", "dark-theme": "settings-dark-theme",
            "improve-contrast": "settings-improve-contrast", "theme-problems": "settings-theme-problems",
            "background-mode": "settings-background-mode", "background-transparency": "settings-background-transparency",
            "light-theme-export": "settings-light-theme-export", "dark-theme-export": "settings-dark-theme-export",
            "translator-providers": "translator-provider-yandex"}
        const target = find(names[anchor] || anchor, contentItem)
        if (!target || !target.visible) return
        if (currentPanel && currentPanel.reveal) currentPanel.reveal(target)
        else if (currentPanel && currentPanel.contentItem) {
            const view = currentPanel.contentItem
            const content = view.contentItem || view
            const y = target.mapToItem(content, 0, 0).y
            if (view.contentY !== undefined)
                view.contentY = Math.max(0, Math.min(y - runixControlStyle.spacing,
                    Math.max(0, view.contentHeight - view.height)))
        }
        highlightedAnchor = anchor
        highlightedControl = target
        if (target.enabled) target.forceActiveFocus(Qt.TabFocusReason)
        highlightTimer.restart()
    }
    function inspectLicenses() {
        if (!aboutSettings.item) return null
        const info = aboutSettings.item.inspect()
        info.focus_object_name = activeFocusItem ? activeFocusItem.objectName : ""
        return info
    }
    function executeContextAction(current, captured) {
        if (owner.notificationFocused && owner.feedbackHost === settings)
            return owner.executeContextAction(current, captured)
        if (captured.notificationAction) {
            if (owner.feedbackHost !== settings || !current.notificationAction) return false
            const notices = owner.feedbackFooter.notificationEntry
            return owner.dispatchNotificationAction(captured.notificationAction, notices)
        }
        if (currentPanel && currentPanel.dispatchAction) return currentPanel.dispatchAction(current.id)
        return false
    }
    function dispatchContextAction(captured, key) { return actionHost && actionHost.dispatch(captured, key) }
    function toggleActions() { if (actionHost) actionHost.toggleActions() }
    onClosing: function(event) {
        event.accepted = false
        requestScreenExit(currentScreen.id)
    }
    onActiveChanged: {
        if (active) owner.useFeedbackHost(settings)
        owner.updateConfirmationAvailability()
    }
    onVisibleChanged: {
        owner.updateConfirmationAvailability()
        owner.updateNotificationVisibility()
        if (visible && typeof owner.secretStorageForeground === "function") owner.secretStorageForeground()
        if (!visible) {
            owner.shortcutRequest("cancel")
            pendingNavigation = null
            owner.confirmationCommand({action: "cancel-settings"})
            if (owner.feedbackHost === settings) owner.useFeedbackHost(owner)
        }
        updateCalculatorActive()
    }
    function updateCalculatorActive() {
        if (owner.calculatorContext && owner.calculatorContext.state)
            owner.calculatorContext.state.command = JSON.stringify({action: "settings-active",
                active: visible && page === "calculator"})
    }
    onPageChanged: {
        owner.shortcutRequest("cancel")
        pageFocusID = ""
        updateCalculatorActive()
        Qt.callLater(restoreView)
    }
    Component.onCompleted: {
        const geometry = geometryCommands.itemAt(0).info
        settingsWindowPolicy.compositorPlacement = geometry.compositor_placement
        settingsWindowPolicy.savedSize = Qt.size(geometry.width, geometry.height)
        settingsWindowPolicy.attach(settings)
        const keys = contentItem.Keys
        keys.priority = Keys.AfterItem
        keys.shortcutOverride.connect(function(event) {
            if (event.key === Qt.Key_Escape && event.modifiers === Qt.NoModifier
                    && settings.contextualInputAllowed) event.accepted = true
        })
        keys.pressed.connect(function(event) {
            if (settings.actionHost && settings.actionHost.handleKey(event)) return
            settings.handleEscape(event)
        })
    }
    Repeater {
        id: geometryCommands
        model: settingsWindowGeometry
        delegate: Item {
            readonly property var info: JSON.parse(model.snapshot)
            property size rememberedSize: Qt.size(info.width, info.height)
            property bool placementPending: false
            property bool showPending: false
            property int preparedRevision: 0
            onInfoChanged: {
                if (info.prepared === preparedRevision) return
                preparedRevision = info.prepared
                if (!showPending) return
                showPending = false
                if (!info.prepare_failed) settings.showPrepared()
            }
            function request(action) {
                model.command = JSON.stringify({action: action,
                    width: action === "place" ? settingsWindowPolicy.constrainedSize.width : settings.width,
                    height: action === "place" ? settingsWindowPolicy.constrainedSize.height : settings.height,
                    visible: settings.visible})
            }
            Connections {
                target: settings
                function onVisibleChanged() {
                    if (!settings.visible) { request("observe"); return }
                    settingsWindowPolicy.savedSize = rememberedSize
                    settingsWindowPolicy.applySize()
                    placementPending = true
                }
                function onFrameSwapped() {
                    if (!placementPending || !settings.visible) return
                    placementPending = false
                    request("place")
                }
                function onWidthChanged() { if (settings.visible && !placementPending) rememberedSize = Qt.size(settings.width, settings.height) }
                function onHeightChanged() { if (settings.visible && !placementPending) rememberedSize = Qt.size(settings.width, settings.height) }
            }
            Timer {
                interval: 500
                running: settings.visible && !placementPending
                repeat: true
                onTriggered: {
                    rememberedSize = Qt.size(settings.width, settings.height)
                    request("observe")
                }
            }
        }
    }
    PhysicalShortcut { sequence: "Ctrl+,"; enabled: settings.inputAllowed
        onActivated: { if (settings.actionFocusControl) settings.actionFocusControl.forceActiveFocus() } }
    PhysicalShortcut { sequence: "Ctrl+F"; enabled: settings.inputAllowed
        onActivated: settings.focusSearch() }
    Repeater {
        id: routeBridge
        model: settingsNavigation
        delegate: Item {
            readonly property var info: JSON.parse(model.snapshot)
            function send(command) {
                const before = info.revision
                model.command = JSON.stringify(command)
                return info.revision !== before
            }
            function resolveRoute(route) {
                return send({action: "resolve", route: route}) ? info.resolved : null
            }
            function search(query) { model.command = JSON.stringify({action: "search", query: query}) }
        }
    }
    ColumnLayout {
        enabled: !owner.confirmationActive || !owner.decisionHost || owner.decisionHost === settings
        anchors.fill: parent
        anchors.margins: runixControlStyle.contentInset
        anchors.bottomMargin: 0
        spacing: runixControlStyle.formRowSpacing
        Loader {
            id: settingsSearch
            objectName: "settings-search"
            Layout.fillWidth: true
            sourceComponent: runixTextFieldComponent
            onLoaded: {
                item.search = true
                item.placeholderText = "Search settings"
                item.Accessible.name = "Search settings"
                item.text = Qt.binding(function() { return settings.searchQuery })
                item.textEdited.connect(function() { settings.updateSearch(item.text) })
                item.Keys.pressed.connect(settings.searchKey)
                item.Keys.shortcutOverride.connect(function(event) {
                    if (settings.searching && event.modifiers === Qt.NoModifier
                            && [Qt.Key_Up, Qt.Key_Down, Qt.Key_Return, Qt.Key_Enter].includes(event.key))
                        event.accepted = true
                })
                item.KeyNavigation.tab = Qt.binding(function() { return settings.searching ? searchList : null })
            }
        }
        Loader {
            id: categoryPicker
            objectName: "settings-category"
            visible: settings.narrow && !settings.searching
            Layout.fillWidth: true
            sourceComponent: runixComboBoxComponent
            onLoaded: {
                item.Accessible.name = "Settings page"
                item.model = Qt.binding(function() { return settings.pages.map(value => value.label) })
                item.currentIndex = Qt.binding(function() { return settings.pages.findIndex(value => value.id === settings.page) })
                item.activated.connect(function(index) {
                    const target = settings.pages[index]
                    if (target) settings.requestNavigation({action: "route", route: {page: target.id}})
                    item.currentIndex = Qt.binding(function() { return settings.pages.findIndex(value => value.id === settings.page) })
                })
            }
        }
        RowLayout {
            visible: !settings.searching
            Layout.fillWidth: true
            Layout.fillHeight: true
            spacing: runixControlStyle.contentInset
            ColumnLayout {
                visible: !settings.narrow
                Layout.preferredWidth: 224
                Layout.fillHeight: true
                ScrollView {
                    Layout.fillWidth: true
                    Layout.fillHeight: true
                    contentWidth: availableWidth
                    clip: true
                    ScrollBar.vertical: runixScrollBarComponent.createObject(null)
                    ColumnLayout {
                        width: parent.width
                        Repeater {
                            model: settings.pages
                            delegate: Item {
                                id: category
                                required property var modelData
                                Layout.fillWidth: true
                                implicitHeight: 38
                                readonly property bool selected: modelData.id === settings.page
                                Rectangle {
                                    anchors.fill: parent
                                    radius: runixControlStyle.radius
                                    color: category.selected ? runixControlStyle.selectedRow
                                        : categoryButton.item && categoryButton.item.down ? runixControlStyle.press
                                        : categoryButton.item && categoryButton.item.hovered ? runixControlStyle.hover : "transparent"
                                }
                                Loader {
                                    id: categoryButton
                                    objectName: "settings-" + category.modelData.id
                                    anchors.fill: parent
                                    anchors.leftMargin: 8
                                    sourceComponent: runixButtonComponent
                                    onLoaded: {
                                        const icons = {general: "settings", appearance: "palette",
                                            calculator: "calculator", translator: "languages", about: "info"}
                                        item.text = category.modelData.label
                                        item.iconOnly = true
                                        item.display = AbstractButton.TextBesideIcon
                                        item.Accessible.description = category.selected ? "Selected page" : "Open page"
                                        item.clicked.connect(function() {
                                            settings.requestNavigation({action: "route", route: {page: category.modelData.id}})
                                        })
                                    }
                                }
                            }
                        }
                    }
                }
            }
	        StackLayout {
	            Layout.fillWidth: true
	            Layout.fillHeight: true
	            Layout.minimumWidth: 0
	            enabled: settings.page === "storage" || !owner.dataEditingPaused
                currentIndex: settings.currentScreen.type === "network-profile" ? 2
                    : ["general", "appearance", "proxy-editor", "calculator", "translator", "notes", "storage", "about"].indexOf(settings.page)
                ScrollView {
                    id: generalPage
                    property var languageInfo: ({committed: "en", effective: "en"})
	                    readonly property var secretInfo: networkSettings.item
	                        ? networkSettings.item.info : ({secret_mode: "system", secret_busy: false,
	                            secret_error: "", secret_warning: ""})
	                    function sendSecretCommand(value) {
	                        if (networkSettings.item) networkSettings.item.send(value)
	                    }
                    property var languageChoices: []
                    property var formattingInfo: ({committed: "system", effective: "system"})
                    property var formattingChoices: []
                    readonly property var info: ({busy: !!networkSettings.item && networkSettings.item.info.busy})
                    Repeater {
                        id: formattingCommands
                        model: formattingLocaleState
                        delegate: Item {
                            readonly property var info: JSON.parse(model.snapshot)
                            onInfoChanged: generalPage.formattingInfo = info
                            Component.onCompleted: generalPage.formattingChoices = JSON.parse(model.choices)
                            function send(value) { model.command = JSON.stringify(value) }
                        }
                    }
                    Repeater {
                        id: languageCommands
                        model: contentLanguageState
                        delegate: Item {
                            readonly property var info: JSON.parse(model.snapshot)
                            onInfoChanged: generalPage.languageInfo = info
                            Component.onCompleted: generalPage.languageChoices = JSON.parse(model.choices)
                            function send(value) { model.command = JSON.stringify(value) }
                        }
                    }
                    readonly property Item actionFocusControl: settings.find("settings-content-language", generalPage)
                    readonly property string actionRevision: JSON.stringify([owner.shortcutInfo.busy,
                        owner.shortcutInfo.recording, languageInfo.committed, languageInfo.effective,
                        languageInfo.pending, languageInfo.restart_required, languageInfo.operation_error,
                        formattingInfo.committed, formattingInfo.effective, formattingInfo.pending,
                        formattingInfo.restart_required, formattingInfo.operation_error,
                        networkSettings.item ? networkSettings.item.actionRevision : "",
                        shortcutSettings.item ? shortcutSettings.item.actionRevision : ""])
                    readonly property var contextActions: (languageInfo.restart_required ? [
                        {id: "settings-content-language-restart", label: "Restart",
                            enabled: !languageInfo.pending, busy: !!languageInfo.pending}] : []).concat(
                        formattingInfo.restart_required ? [{id: "settings-formatting-locale-restart", label: "Restart",
                            enabled: !formattingInfo.pending, busy: !!formattingInfo.pending}] : []).concat([
                        {id: "reset-launcher-layout", label: "Reset launcher layout", enabled: true, busy: false}]).concat(
                        networkSettings.item ? networkSettings.item.contextActions : []).concat(
                        shortcutSettings.item ? shortcutSettings.item.contextActions : [])
                    function dispatchAction(id) {
                        if (id === "settings-content-language-restart") {
                            if (!languageInfo.restart_required || languageInfo.pending) return false
                            languageCommands.itemAt(0).send({action: "restart"})
                        } else if (id === "settings-formatting-locale-restart") {
                            if (!formattingInfo.restart_required || formattingInfo.pending) return false
                            formattingCommands.itemAt(0).send({action: "restart"})
                        } else if (id === "reset-launcher-layout") owner.resetLauncherLayout()
                        else if (shortcutSettings.item && shortcutSettings.item.contextActions.some(action => action.id === id))
                            owner.shortcutRequest(id, shortcutSettings.item.target)
                        else return networkSettings.item ? networkSettings.item.dispatchAction(id) : false
                        return true
                    }
                    function reveal(control) {
                        const view = contentItem
                        const inset = runixControlStyle.spacing
                        for (let item = control; item && item !== generalContent; item = item.parent) {
                            if (item.anchorId !== undefined && item.height <= availableHeight - inset * 2) {
                                control = item
                                break
                            }
                        }
                        const y = control.mapToItem(generalContent, 0, 0).y + generalContent.y
                        const height = Math.min(control.height, Math.max(0, availableHeight - inset * 2))
                        if (y - inset < view.contentY) view.contentY = Math.max(0, y - inset)
                        else if (y + height + inset > view.contentY + availableHeight)
                            view.contentY = Math.min(Math.max(0, contentHeight - availableHeight),
                                y + height + inset - availableHeight)
                    }
                    contentWidth: availableWidth
                    contentHeight: generalContent.implicitHeight + runixControlStyle.spacing
                    clip: true
                    ScrollBar.vertical: runixScrollBarComponent.createObject(null)
                    ColumnLayout {
                        id: generalContent
                        x: runixControlStyle.spacing / 2
                        y: runixControlStyle.spacing / 2
                        width: Math.max(0, generalPage.availableWidth - runixControlStyle.spacing)
                        spacing: runixControlStyle.sectionSpacing
                        Loader {
                            Layout.fillWidth: true
                            Layout.maximumWidth: runixControlStyle.settingsGroupMaxWidth
                            Layout.minimumWidth: 0
                            sourceComponent: runixSettingsSectionComponent
                            onLoaded: item.contentComponent = generalRows
                        }
                        Loader {
                            id: shortcutSettings
                            objectName: "settings-shortcut-panel"
                            visible: false
                            sourceComponent: settings.page === "general" ? runixShortcutSettingsComponent : null
                            onLoaded: {
                                item.embedded = true
                                item.interactionActive = Qt.binding(function() {
                                    return settings.visible && settings.page === "general" && !settings.searching
                                })
                                item.info = Qt.binding(function() { return owner.shortcutInfo })
                                item.requested.connect(owner.shortcutRequest)
                                item.revealRequested.connect(generalPage.reveal)
                                Qt.callLater(item.syncTarget)
                                Qt.callLater(settings.restoreView)
                            }
                        }
                        Loader {
                            Layout.fillWidth: true
                            Layout.maximumWidth: runixControlStyle.settingsGroupMaxWidth
                            Layout.minimumWidth: 0
                            sourceComponent: networkSettings.item ? networkSettings.item.settingsComponent : null
                        }
                        Loader {
                            Layout.fillWidth: true
                            Layout.maximumWidth: runixControlStyle.settingsGroupMaxWidth
                            Layout.minimumWidth: 0
                            sourceComponent: runixSettingsSectionComponent
                            onLoaded: {
                                item.title = "Reset"
                                item.contentComponent = resetRows
                            }
                        }
                    }
                    Component {
                        id: generalRows
                        ColumnLayout {
                            spacing: 0
                            Loader { Layout.fillWidth: true; Layout.minimumWidth: 0; sourceComponent: languageRow }
                            Loader { Layout.fillWidth: true; Layout.minimumWidth: 0; sourceComponent: formattingRow }
                            Loader { Layout.fillWidth: true; Layout.minimumWidth: 0; sourceComponent: loginRow }
                            Loader { Layout.fillWidth: true; Layout.minimumWidth: 0; sourceComponent: secretStorageRow }
                            Loader {
                                id: browserSettings
                                objectName: "settings-browser-panel"
                                Layout.fillWidth: true
                                Layout.minimumWidth: 0
                                sourceComponent: runixBrowserSettingsComponent
                                onLoaded: item.revealRequested.connect(generalPage.reveal)
                            }
                            Loader {
                                Layout.fillWidth: true
                                Layout.minimumWidth: 0
                                sourceComponent: shortcutSettings.item ? shortcutSettings.item.settingsComponent : null
                            }
                        }
                    }
                    Component {
                        id: resetRows
                        ColumnLayout {
                            spacing: 0
                            Loader {
                                Layout.fillWidth: true
                                Layout.minimumWidth: 0
                                sourceComponent: layoutRow
                            }
                            Loader {
                                Layout.fillWidth: true
                                Layout.minimumWidth: 0
                                sourceComponent: rankingResetRow
                            }
                        }
                    }
                    Component {
                        id: languageRow
                        Loader {
                            sourceComponent: runixSettingsRowComponent
                            onLoaded: {
                                item.label = "Content language"
                                item.anchorId = "content-language"
                                item.pending = Qt.binding(function() { return !!generalPage.languageInfo.pending })
                                item.status = "Choose the language for application names and descriptions. Restart required."
                                item.errorText = Qt.binding(function() {
                                    return generalPage.languageInfo.operation_error || generalPage.languageInfo.error || ""
                                })
                                item.editorComponent = languageEditor
                                item.revealRequested.connect(generalPage.reveal)
                            }
                        }
                    }
                    Component {
                        id: rankingResetRow
                        Loader {
                            sourceComponent: runixSettingsRowComponent
                            onLoaded: {
                                item.separator = true
                                item.label = "Search ranking"
                                item.anchorId = "reset-search-ranking"
                                item.pending = Qt.binding(function() { return !!owner.rankingResetInfo.pending })
                                item.status = "Reset the order of search results learned from your choices. "
                                    + "Favorites, aliases and launch history will not change."
                                item.errorText = Qt.binding(function() { return owner.rankingResetInfo.error || "" })
                                item.editorComponent = resetRankingButton
                                item.revealRequested.connect(generalPage.reveal)
                            }
                        }
                    }
                    Component {
                        id: resetRankingButton
                        Loader {
                            objectName: "settings-ranking-reset"
                            sourceComponent: runixButtonComponent
                            onLoaded: {
                                item.text = "Reset search ranking"
                                item.enabled = Qt.binding(function() { return owner.rankingResetInfo.known
                                    && !owner.rankingResetInfo.pending })
                                item.busy = Qt.binding(function() { return !!owner.rankingResetInfo.pending })
                                item.destructive = true
                                item.clicked.connect(function() {
                                    owner.useFeedbackHost(settings)
                                    owner.prepareConfirmation(settings)
                                    owner.requestGlobalRankingReset(owner.rankingResetInfo.operation)
                                })
                            }
                        }
                    }
                    Component {
                        id: formattingRow
                        Loader {
                            sourceComponent: runixSettingsRowComponent
                            onLoaded: {
                                item.separator = true
                                item.label = "Formatting locale"
                                item.anchorId = "formatting-locale"
                                item.pending = Qt.binding(function() { return !!generalPage.formattingInfo.pending })
                                item.status = Qt.binding(function() {
                                    const info = generalPage.formattingInfo
                                    const selected = info.preview || {}
                                    const running = info.running_preview || {}
                                    const restart = info.restart_required
                                        ? "\nRunning " + generalPage.formattingLabel(info.effective) + ": "
                                            + (running.date_time || "") + " · " + (running.number || "") : ""
                                    return "Choose date, time and number formats. Restart required.\n"
                                        + "Preview: " + (selected.date_time || "") + " · " + (selected.number || "")
                                        + " · " + (selected.percent || "") + restart
                                        + (info.status ? "\n" + info.status : "")
                                })
                                item.errorText = Qt.binding(function() {
                                    return generalPage.formattingInfo.operation_error || generalPage.formattingInfo.error || ""
                                })
                                item.editorComponent = formattingEditor
                                item.revealRequested.connect(generalPage.reveal)
                            }
                        }
                    }
                    function formattingLabel(code) {
                        const choice = formattingChoices.find(value => value.code === code)
                        return choice ? choice.label : code
                    }
                    component RestartablePicker: Loader {
                        id: picker
                        required property string label
                        required property string guidance
                        required property string invalidLabel
                        required property var info
                        required property var choices
                        signal chosen(string code)
                        sourceComponent: runixComboBoxComponent
                        function refresh() {
                            if (!item) return
                            item.currentIndex = info.invalid ? -1 : item.indexOfValue(info.committed)
                            item.displayText = info.invalid ? invalidLabel : item.currentIndex >= 0
                                ? item.textAt(item.currentIndex) : info.committed
                        }
                        onInfoChanged: refresh()
                        onChoicesChanged: if (item) { item.model = choices; refresh() }
                        onLoaded: {
                            item.Accessible.name = label
                            item.Accessible.description = Qt.binding(() => picker.info.error || picker.guidance)
                            item.searchable = true
                            item.textRole = "label"
                            item.valueRole = "code"
                            item.searchRole = "search"
                            item.model = choices
                            item.enabled = Qt.binding(() => !picker.info.pending)
                            item.activated.connect(function(index) {
                                const choice = picker.choices[index]
                                if (choice && !picker.info.pending) picker.chosen(choice.code)
                                picker.refresh()
                            })
                            refresh()
                        }
                    }
                    Component {
                        id: formattingEditor
                        RestartablePicker {
                            objectName: "settings-formatting-locale"
                            label: "Formatting locale"
                            guidance: "Choose a format locale. Restart to apply."
                            invalidLabel: "Invalid saved value; choose a supported locale"
                            choices: generalPage.formattingChoices
                            info: generalPage.formattingInfo
                            onChosen: code => formattingCommands.itemAt(0).send({action: "save", code: code})
                        }
                    }
                    Component {
                        id: languageEditor
                        RestartablePicker {
                            objectName: "settings-content-language"
                            label: "Content language"
                            guidance: "Choose a language. Restart to apply."
                            invalidLabel: "Invalid saved value; using English"
                            choices: generalPage.languageChoices
                            info: generalPage.languageInfo
                            onChosen: code => languageCommands.itemAt(0).send({action: "save", code: code})
                        }
                    }
                    Component {
                        id: loginRow
                        Loader {
                            sourceComponent: runixSettingsRowComponent
                            onLoaded: {
                                item.separator = true
                                item.label = "Startup"
                                item.anchorId = "login"
                                item.errorText = Qt.binding(function() {
                                    return owner.shortcutInfo.autostart ? owner.shortcutInfo.autostart.error || "" : ""
                                })
                                item.editorComponent = loginEditor
                                item.revealRequested.connect(generalPage.reveal)
                            }
                        }
                    }
                    Component {
                        id: loginEditor
                        Loader {
                            objectName: "shortcut-autostart"
                            sourceComponent: runixCheckBoxComponent
                            onLoaded: {
                                item.text = "Start at login"
                                item.checked = Qt.binding(function() {
                                    return !!owner.shortcutInfo.autostart && owner.shortcutInfo.autostart.enabled
                                })
                                item.enabled = Qt.binding(function() {
                                    return !owner.shortcutInfo.busy && !owner.shortcutInfo.recording
                                })
                                item.toggled.connect(function() {
                                    owner.shortcutRequest(item.checked ? "autostart-on" : "autostart-off")
                                })
                            }
                        }
                    }
                    Component {
                        id: secretStorageRow
                        Loader {
                            sourceComponent: runixSettingsRowComponent
                            onLoaded: {
                                item.separator = true
	                                item.label = "Secret storage"
                                item.anchorId = "secret-storage"
                                item.pending = Qt.binding(function() { return !!generalPage.secretInfo.secret_busy })
                                item.errorText = Qt.binding(function() { return generalPage.secretInfo.secret_error || "" })
                                item.editorComponent = secretStorageEditor
                                item.revealRequested.connect(generalPage.reveal)
                            }
                        }
                    }
                    Component {
                        id: secretStorageEditor
                        ColumnLayout {
                            Layout.fillWidth: true
                            spacing: runixControlStyle.spacing
                            Loader {
                                objectName: "settings-secret-storage"
                                Layout.fillWidth: true
                                sourceComponent: runixComboBoxComponent
                                onLoaded: {
                                    item.Accessible.name = "Secret storage"
                                    item.model = ["System keyring", "Local database"]
                                    item.currentIndex = Qt.binding(function() {
                                        const mode = generalPage.secretInfo.secret_busy
                                            ? generalPage.secretInfo.secret_requested_mode
                                            : generalPage.secretInfo.secret_mode
                                        return mode === "local" ? 1 : 0
                                    })
                                    item.enabled = Qt.binding(function() {
	                                        return !generalPage.secretInfo.secret_busy && !generalPage.secretInfo.busy
	                                    })
                                    item.activated.connect(function(index) {
                                        generalPage.sendSecretCommand({action: "secret-mode",
                                            config: {mode: index === 1 ? "local" : "system"}})
                                    })
                                    item.Accessible.description = "System keyring: Store secrets outside the runix database using your system keyring. Local database: Store secrets in the runix database alongside your settings."
                                }
                            }
	                            Label {
	                                Layout.fillWidth: true
	                                text: generalPage.secretInfo.secret_mode === "local"
	                                    ? "Store secrets in the runix database alongside your settings."
	                                    : "Store secrets outside the runix database using your system keyring."
	                                color: runixControlStyle.secondary
	                                wrapMode: Text.Wrap
	                            }
                            Label {
                                objectName: "settings-secret-storage-local-warning"
                                Layout.fillWidth: true
                                visible: generalPage.secretInfo.secret_mode === "local"
                                text: "Secrets are not encrypted and are included in database backups."
                                color: runixControlStyle.error
                                wrapMode: Text.Wrap
                            }
                            Label {
                                Layout.fillWidth: true
                                visible: generalPage.secretInfo.secret_warning.length > 0
                                text: generalPage.secretInfo.secret_warning
                                color: runixControlStyle.secondary
                                wrapMode: Text.Wrap
                            }
                            Loader {
                                Layout.fillWidth: true
                                active: generalPage.secretInfo.secret_mode === "system"
                                    && !!generalPage.secretInfo.secret_error
                                sourceComponent: unlockKeyringButton
                            }
                        }
                    }
                    Component {
                        id: unlockKeyringButton
                        Loader {
                            sourceComponent: runixButtonComponent
                            onLoaded: {
                                item.text = "Unlock keyring"
	                                item.enabled = Qt.binding(function() {
	                                    return !generalPage.secretInfo.secret_busy && !generalPage.secretInfo.busy
	                                })
                                item.clicked.connect(function() {
                                    generalPage.sendSecretCommand({action: "unlock"})
                                })
                            }
                        }
                    }
                    Component {
                        id: layoutRow
                        Loader {
                            sourceComponent: runixSettingsRowComponent
                            onLoaded: {
                                item.label = "Launcher window"
                                item.anchorId = "launcher-layout"
                                item.status = "Restore the default window size and position."
                                item.editorComponent = layoutEditor
                                item.revealRequested.connect(generalPage.reveal)
                            }
                        }
                    }
                    Component {
                        id: layoutEditor
                        Action {
                            objectName: "settings-window-reset"
                            text: "Reset size and position"
                            onClicked: generalPage.dispatchAction("reset-launcher-layout")
                        }
                    }
                }
                Loader {
                    id: appearanceSettings
                    objectName: "settings-appearance-panel"
                    sourceComponent: settings.page === "appearance" ? runixAppearanceSettingsComponent : null
                    onLoaded: {
						item.problemsOpen = Qt.binding(function() {
							return settings.navigation.current && settings.navigation.current.route.object === "problems"
						})
						item.themesOpen = Qt.binding(function() {
							return settings.currentScreen.type === "appearance-themes"
						})
                        item.editorOpen = Qt.binding(function() {
                            return settings.screenStack.some(entry => entry.type === "appearance-themes")
                        })
                        item.saved.connect(function() {
                            if (settings.currentScreen.type === "appearance-themes")
                                settings.popScreen(settings.currentScreen.id)
                        })
						item.navigate.connect(function(route) {
							settings.requestNavigation({action: "route", route: route})
						})
                        Qt.callLater(settings.restoreView)
                    }
                }
                Loader {
                    id: networkSettings
                    objectName: "settings-network-panel"
                    sourceComponent: settings.page === "general" ? runixNetworkSettingsComponent : null
                    onLoaded: {
                        item.embedded = true
                        item.interactionActive = Qt.binding(function() {
                            return settings.visible && settings.page === "general" && !settings.searching
                        })
                        item.revealRequested.connect(generalPage.reveal)
                        item.editorOpening.connect(function() { settings.pushScreen("network-profile") })
                        item.editorOpenChanged.connect(function() { settings.syncEditorScreen("network-profile", item) })
                        Qt.callLater(settings.restoreView)
                    }
                }
                Loader {
                    id: calculatorSettings
                    objectName: "settings-calculator-panel"
                    sourceComponent: settings.page !== "calculator" ? null
                        : settings.currentScreen.type.indexOf("calculator-") === 0
                            ? runixCalculatorInformationComponent : runixCalculatorSettingsComponent
                    onLoaded: {
                        item.calculatorInfo = Qt.binding(function() { return owner.calculatorInfo.settings })
                        if (settings.currentScreen.type.indexOf("calculator-") === 0)
                            item.mode = Qt.binding(function() {
                                return settings.currentScreen.type === "calculator-sources" ? "sources" : "diagnostics"
                            })
                        else {
                            item.navigate.connect(function(object) {
                                settings.requestNavigation({action: "route", route: {page: "calculator", object: object}})
                            })
                        }
                        item.request.connect(function(operation, interval) {
                            owner.calculatorContext.state.command = JSON.stringify({
                                action: operation === "refresh-rates" ? "settings-refresh-rates" : operation,
                                interval: interval, settings_revision: owner.calculatorInfo.settings.revision})
                        })
                        Qt.callLater(settings.restoreView)
                    }
                }
                Loader {
                    id: translatorSettings
                    objectName: "settings-translator-panel"
                    sourceComponent: settings.page === "translator" ? runixTranslatorSettingsComponent : null
                    onLoaded: {
                        item.interactionActive = Qt.binding(function() {
                            return settings.visible && settings.page === "translator" && !settings.searching
                        })
                        item.editorOpening.connect(function() { settings.pushScreen("translator-languages") })
                        item.editorOpenChanged.connect(function() { settings.syncEditorScreen("translator-languages", item) })
                        Qt.callLater(settings.restoreView)
                    }
                }
                Loader {
                    id: notesSettings
                    objectName: "settings-notes-panel"
                    sourceComponent: settings.page === "notes" ? runixNotesSettingsComponent : null
                    onLoaded: Qt.callLater(settings.restoreView)
                }
                Loader {
                    id: storageSettings
                    objectName: "settings-storage-panel"
                    sourceComponent: settings.page !== "storage" ? null
                        : settings.currentScreen.type === "storage-details" || settings.currentScreen.type === "storage-diagnostics"
                            ? runixStorageInformationComponent : runixStorageSettingsComponent
                    onLoaded: {
                        if (settings.currentScreen.type === "storage-details" || settings.currentScreen.type === "storage-diagnostics") {
                            item.mode = Qt.binding(() => settings.currentScreen.type === "storage-diagnostics" ? "diagnostics" : "details")
                            item.request.connect(action => item.send(action))
                            item.send("refresh")
                        } else {
                            item.navigate.connect(object => settings.requestNavigation({action: "route", route: {page: "storage", object: object}}))
                        }
                        Qt.callLater(settings.restoreView)
                    }
                }
                Loader {
                    id: aboutSettings
                    objectName: "settings-about-panel"
                    sourceComponent: settings.page === "about" ? runixAboutLicensesComponent : null
                    onLoaded: {
                        item.route = Qt.binding(function() { return settings.navigation.current.route })
                        item.navigate.connect(function(route) { settings.requestNavigation({action: "route", route: route}) })
                    }
                }
            }
        }
        Item {
            visible: settings.searching
            Layout.fillWidth: true
            Layout.fillHeight: true
            ListView {
                id: searchList
                objectName: "settings-search-results"
                anchors.fill: parent
                clip: true
                model: settings.searchResults
                activeFocusOnTab: settings.searching
                Accessible.role: Accessible.List
                Accessible.name: "Settings search results"
                KeyNavigation.backtab: settingsSearch.item
                Keys.onPressed: event => settings.searchKey(event)
                ScrollBar.vertical: runixScrollBarComponent.createObject(searchList, {orientation: Qt.Vertical})
                delegate: Item {
                    id: searchRow
                    required property var modelData
                    required property int index
                    property var pressedResult: null
                    property string pressedQuery: ""
                    readonly property bool selected: modelData.id === settings.selectedSearchID
                    readonly property bool hovered: resultMouse.containsMouse
                    readonly property bool pressed: resultMouse.pressed
                    width: searchList.width
                    height: resultText.implicitHeight + 2 * runixControlStyle.formRowSpacing
                    Accessible.role: Accessible.ListItem
                    Accessible.name: modelData.label
                    Accessible.description: modelData.path + ". " + modelData.description
                    Accessible.selected: selected
                    Accessible.onPressAction: settings.activateSearch(modelData, settings.searchQuery)
                    Rectangle {
                        anchors.fill: parent
                        radius: runixControlStyle.radius
                        color: searchRow.selected ? runixControlStyle.selectedRow
                            : resultMouse.pressed ? runixControlStyle.press
                            : resultMouse.containsMouse ? runixControlStyle.hover : "transparent"
                    }
                    Column {
                        id: resultText
                        anchors.left: parent.left
                        anchors.right: parent.right
                        anchors.verticalCenter: parent.verticalCenter
                        anchors.margins: runixControlStyle.contentInset
                        spacing: runixControlStyle.settingsDescriptionGap
                        Label {
                            width: parent.width
                            text: searchRow.modelData.label
                            textFormat: Text.PlainText
                            wrapMode: Text.Wrap
                            font.bold: true
                            color: runixControlStyle.text
                        }
                        Label {
                            width: parent.width
                            text: searchRow.modelData.path
                            textFormat: Text.PlainText
                            wrapMode: Text.Wrap
                            color: runixControlStyle.secondary
                        }
                        Label {
                            width: parent.width
                            text: searchRow.modelData.description
                            textFormat: Text.PlainText
                            wrapMode: Text.Wrap
                            color: runixControlStyle.secondary
                        }
                    }
                    MouseArea {
                        id: resultMouse
                        anchors.fill: parent
                        hoverEnabled: true
                        onPressed: {
                            searchRow.pressedResult = {id: searchRow.modelData.id,
                                route: Object.assign({}, searchRow.modelData.route)}
                            searchRow.pressedQuery = settings.searchQuery
                        }
                        onClicked: {
                            const captured = searchRow.pressedResult
                            const query = searchRow.pressedQuery
                            searchRow.pressedResult = null
                            if (captured && captured.id === searchRow.modelData.id)
                                settings.activateSearch(captured, query)
                        }
                        onCanceled: searchRow.pressedResult = null
                        onDoubleClicked: mouse => { mouse.accepted = true }
                    }
                }
            }
            Loader {
                anchors.fill: parent
                active: settings.searching && settings.searchResults.length === 0
                sourceComponent: active ? runixEmptyStateComponent : null
                onLoaded: {
                    item.kind = "no-results"
                    item.title = "No Results"
                    item.description = "Try another settings name or keyword."
                }
            }
        }
        Loader {
            id: contextFooter
            objectName: "context-footer"
            Layout.fillWidth: true
            sourceComponent: runixActionFooterComponent
            onLoaded: {
                item.contextLabel = Qt.binding(function() { return settings.screenTitle })
                item.contextIcon = Qt.binding(function() {
                    return settings.page === "about" || settings.currentScreen.type.indexOf("third-party-") === 0
                        ? "runix-icon:info" : settingsScreenIcon
                })
                item.screenIdentity = Qt.binding(function() { return settings.currentScreen.id })
                item.backAvailable = true
                item.cancelExit = Qt.binding(function() {
                    return settings.currentScreen.type !== "settings"
                        && settings.currentScreen.type.indexOf("third-party-") !== 0
                        && settings.currentScreen.type.indexOf("calculator-") !== 0
                })
                item.backAllowed = Qt.binding(function() {
                    return settings.actionInputAllowed && !(settings.currentPanel && settings.currentPanel.info
                        && settings.currentPanel.info.busy)
                })
                item.backRequested.connect(function(instance) { settings.requestScreenExit(instance) })
                item.actions = Qt.binding(function() { return settings.contextActions })
                item.actionsAvailable = Qt.binding(function() { return settings.contextActions.length > 0 })
                item.allowed = Qt.binding(function() { return settings.actionInputAllowed })
                item.toggleAllowed = Qt.binding(function() { return settings.contextualInputAllowed })
                item.actionHost = settings.actionHost
                item.toggleRequested.connect(settings.toggleActions)
                owner.bindNotificationFooter(item, settings)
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
            item.actions = Qt.binding(function() { return settings.contextActions })
            item.contextKey = Qt.binding(function() { return settings.actionContextKey })
            item.allowed = Qt.binding(function() { return settings.contextualInputAllowed })
            item.fallbackFocus = Qt.binding(function() { return settings.actionFocusControl })
            item.bottomInset = contextFooter.height + 16
            item.host = settings.actionHost
        }
    }
    Rectangle {
        visible: !!settings.highlightedControl && settings.highlightedControl.visible
        parent: settings.highlightedControl || settings.contentItem
        anchors.fill: parent
        anchors.margins: -2
        z: 200
        color: "transparent"
        radius: runixControlStyle.radius
        border.width: 2
        border.color: runixControlStyle.selectionMarker
    }
    Timer { id: highlightTimer; interval: 1500; onTriggered: { settings.highlightedControl = null; settings.highlightedAnchor = "" } }
}
