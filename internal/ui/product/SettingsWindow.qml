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
    readonly property var currentPanel: page === "appearance" ? appearanceSettings.item
        : page === "network" ? networkSettings.item : page === "browser" ? browserSettings.item
        : page === "calculator" ? calculatorSettings.item : page === "translator" ? translatorSettings.item
        : page === "notes" ? notesSettings.item : page === "about" ? aboutSettings.item : page === "shortcut" ? shortcutSettings.item
        : generalPage
    readonly property var actionFocusControl: searching ? settingsSearch.item
        : currentPanel && currentPanel.actionFocusControl ? currentPanel.actionFocusControl : categoryPicker.item
    readonly property string actionContextKey: owner.notificationFocused && owner.feedbackHost === settings
        ? owner.actionContextKey : currentScreen.id + ":" + currentScreen.type + ":" + searchQuery + ":" + page
        + ":" + (navigation.revision || 0) + ":"
        + (currentPanel && currentPanel.actionRevision !== undefined ? currentPanel.actionRevision : "")
        + ":" + JSON.stringify([owner.shortcutInfo.busy, owner.shortcutInfo.recording, owner.shortcutInfo.candidate])
    readonly property string actionInteraction: owner.notificationFocused && owner.feedbackHost === settings
        ? owner.actionInteraction : currentScreen.type.indexOf("third-party-") === 0 ? "list"
        : currentScreen.type === "settings" ? "settings" : "form"
    readonly property var baseContextActions: {
        if (searching) return []
        const panel = currentPanel
        if (page === "shortcut") return panel ? panel.contextActions : []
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
    property string highlightedAnchor: ""
    property var highlightedControl: null
    property string pageFocusID: ""
    onActiveFocusItemChanged: {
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
        if (!visible || searching || !currentPanel || !currentPanel.reveal) return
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
        if (currentPanel && currentPanel.info && currentPanel.info.busy) return false
        if (command.action === "route") {
            const route = routeBridge.itemAt(0).resolveRoute(command.route)
            if (!route) return false
            command = {action: "route", route: route, instance: currentScreen.id}
        }
        if (command.action === "route" && navigation.current
                && sameRoute(navigation.current.route, command.route)
                && !((page === "network" || page === "translator") && currentPanel && currentPanel.editorOpen)) {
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
        if ((page === "network" || page === "translator") && currentPanel && currentPanel.editorOpen && currentPanel.closeEditor)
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
    function restoreView() {
        if (!visible || searching || !navigation.current || owner.confirmationActive) return
        const entry = navigation.current
        pageFocusID = entry.view.focusId || ""
        const view = currentPanel && currentPanel.contentItem
        restoringView = true
        if (view && view.contentY !== undefined)
            view.contentY = Math.max(0, Math.min(entry.view.scroll || 0, Math.max(0, view.contentHeight - view.height)))
        const target = find(entry.view.focusId || "", contentItem)
        const focus = target && target.visible && target.enabled ? target : actionFocusControl
        if (focus) {
            focus.forceActiveFocus(Qt.TabFocusReason)
            if (currentPanel && currentPanel.reveal) currentPanel.reveal(focus)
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
            "interface-scale": "settings-interface-scale", "toggle-shortcut": "shortcut-record",
            "tray-icon-color": "settings-tray-icon-color",
            "command-notifications-history": "shortcut-record", "command-translate": "shortcut-record",
            "command-notes-search": "shortcut-record", "command-notes-create": "shortcut-record",
            "command-notes-open-last": "shortcut-record",
            "default-browser": "settings-default-browser", "proxy-mode": "network-proxy-mode",
            "proxy-configure": "network-proxy-configure", "proxy-status": "network-proxy-status",
            "rate-updates": "settings-calculator-interval", "appearance-mode": "settings-appearance-mode",
            "calculator-runtime": "settings-calculator-probe", "refresh-rates": "settings-calculator-refresh",
            "notes-retention": "settings-notes-retention",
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
        if (page === "shortcut") owner.shortcutRequest(current.id, owner.shortcutInfo.selected_target)
        else if (currentPanel && currentPanel.dispatchAction) return currentPanel.dispatchAction(current.id)
        else return false
        return true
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
    Shortcut { sequence: "Ctrl+,"; autoRepeat: false; enabled: settings.inputAllowed
        onActivated: { if (settings.actionFocusControl) settings.actionFocusControl.forceActiveFocus() } }
    Shortcut { sequence: "Ctrl+F"; autoRepeat: false; enabled: settings.inputAllowed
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
                                        const icons = {general: "settings", appearance: "palette", shortcut: "keyboard", browser: "globe",
                                            network: "network", calculator: "calculator", translator: "languages", about: "info"}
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
                currentIndex: ["general", "appearance", "shortcut", "browser", "network", "calculator", "translator", "notes", "about"].indexOf(settings.page)
                ScrollView {
                    id: generalPage
                    property var languageInfo: ({choices: [], committed: "en", effective: "en"})
                    property var languageBox: null
                    property var formattingInfo: ({choices: [], committed: "system", effective: "system"})
                    property var formattingBox: null
                    Repeater {
                        id: formattingCommands
                        model: formattingLocaleState
                        delegate: Item {
                            readonly property var info: JSON.parse(model.snapshot)
                            onInfoChanged: {
                                generalPage.formattingInfo = info
                                if (generalPage.formattingBox) generalPage.formattingBox.refresh()
                            }
                            function send(value) { model.command = JSON.stringify(value) }
                        }
                    }
                    Repeater {
                        id: languageCommands
                        model: contentLanguageState
                        delegate: Item {
                            readonly property var info: JSON.parse(model.snapshot)
                            onInfoChanged: {
                                generalPage.languageInfo = info
                                if (generalPage.languageBox) generalPage.languageBox.refresh()
                            }
                            function send(value) { model.command = JSON.stringify(value) }
                        }
                    }
                    readonly property Item actionFocusControl: settings.find("settings-content-language", generalPage)
                    readonly property string actionRevision: JSON.stringify([owner.shortcutInfo.busy,
                        owner.shortcutInfo.recording, languageInfo.committed, languageInfo.effective,
                        languageInfo.pending, languageInfo.restart_required, languageInfo.operation_error,
                        formattingInfo.committed, formattingInfo.effective, formattingInfo.pending,
                        formattingInfo.restart_required, formattingInfo.operation_error])
                    readonly property var contextActions: (languageInfo.restart_required ? [
                        {id: "settings-content-language-restart", label: "Restart",
                            enabled: !languageInfo.pending, busy: !!languageInfo.pending}] : []).concat(
                        formattingInfo.restart_required ? [{id: "settings-formatting-locale-restart", label: "Restart",
                            enabled: !formattingInfo.pending, busy: !!formattingInfo.pending}] : []).concat([
                        {id: "reset-launcher-layout", label: "Reset launcher layout", enabled: true, busy: false}])
                    function dispatchAction(id) {
                        if (id === "settings-content-language-restart") {
                            if (!languageInfo.restart_required || languageInfo.pending) return false
                            languageCommands.itemAt(0).send({action: "restart"})
                        } else if (id === "settings-formatting-locale-restart") {
                            if (!formattingInfo.restart_required || formattingInfo.pending) return false
                            formattingCommands.itemAt(0).send({action: "restart"})
                        } else if (id === "reset-launcher-layout") owner.resetLauncherLayout()
                        else return false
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
                            onLoaded: {
                                item.title = "Content"
                                item.description = "Choose the language for application names and descriptions. "
                                    + "Date and number formats stay unchanged. Missing translations use original text."
                                item.contentComponent = languageRow
                            }
                        }
                        Loader {
                            Layout.fillWidth: true
                            Layout.maximumWidth: runixControlStyle.settingsGroupMaxWidth
                            Layout.minimumWidth: 0
                            sourceComponent: runixSettingsSectionComponent
                            onLoaded: {
                                item.title = "Formatting"
                                item.description = "Choose date, time and number formats. Application names and the interface language stay unchanged."
                                item.contentComponent = formattingRow
                            }
                        }
                        Loader {
                            Layout.fillWidth: true
                            Layout.maximumWidth: runixControlStyle.settingsGroupMaxWidth
                            Layout.minimumWidth: 0
                            sourceComponent: runixSettingsSectionComponent
                            onLoaded: {
                                item.title = "Startup"
                                item.contentComponent = loginRow
                            }
                        }
                        Loader {
                            Layout.fillWidth: true
                            Layout.maximumWidth: runixControlStyle.settingsGroupMaxWidth
                            Layout.minimumWidth: 0
                            sourceComponent: runixSettingsSectionComponent
                            onLoaded: {
                                item.title = "Launcher"
                                item.contentComponent = layoutRow
                            }
                        }
                        Loader {
                            Layout.fillWidth: true
                            Layout.maximumWidth: runixControlStyle.settingsGroupMaxWidth
                            Layout.minimumWidth: 0
                            sourceComponent: runixSettingsSectionComponent
                            onLoaded: {
                                item.title = "Search"
                                item.description = "Clear search ranking preferences without changing Favorites, aliases or launch history."
                                item.contentComponent = rankingResetRow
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
                                item.description = "Restart runix to apply a saved change."
                                item.pending = Qt.binding(function() { return !!generalPage.languageInfo.pending })
                                item.status = Qt.binding(function() {
                                    return generalPage.languageInfo.restart_required
                                        ? "Restart required. Running language: " + generalPage.languageLabel(
                                            generalPage.languageInfo.effective) : "Changes apply after an explicit restart."
                                })
                                item.errorText = Qt.binding(function() {
                                    return generalPage.languageInfo.operation_error || generalPage.languageInfo.error || ""
                                })
                                item.editorComponent = languageEditor
                                item.revealRequested.connect(generalPage.reveal)
                            }
                        }
                    }
                    function languageLabel(code) {
                        const choice = (languageInfo.choices || []).find(value => value.code === code)
                        return choice ? choice.label : code
                    }
                    Component {
                        id: rankingResetRow
                        Loader {
                            sourceComponent: runixSettingsRowComponent
                            onLoaded: {
                                item.label = "Reset Search Ranking"
                                item.anchorId = "reset-search-ranking"
                                item.description = "Remove learned search ranking for all items."
                                item.pending = Qt.binding(function() { return !!owner.rankingResetInfo.pending })
                                item.status = Qt.binding(function() {
                                    return owner.rankingResetInfo.error ? "The ranking was not reset." : ""
                                })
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
                                item.text = "Reset Search Ranking…"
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
                                item.label = "Formatting locale"
                                item.anchorId = "formatting-locale"
                                item.description = "Choose date, time and number formats. Saving applies after an explicit restart."
                                item.pending = Qt.binding(function() { return !!generalPage.formattingInfo.pending })
                                item.status = Qt.binding(function() {
                                    const info = generalPage.formattingInfo
                                    const selected = info.preview || {}
                                    const running = info.running_preview || {}
                                    const restart = info.restart_required
                                        ? "Restart required. Running " + generalPage.formattingLabel(info.effective) + ": "
                                            + (running.date || "") + " · " + (running.number || "") + ". " : ""
                                    return restart + "Selected preview: " + (selected.date || "") + " · "
                                        + (selected.date_time || "") + " · " + (selected.number || "") + " · "
                                        + (selected.percent || "") + (info.status ? " · " + info.status : "")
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
                        const choice = (formattingInfo.choices || []).find(value => value.code === code)
                        return choice ? choice.label : code
                    }
                    Component {
                        id: formattingEditor
                        Loader {
                            id: formattingPicker
                            objectName: "settings-formatting-locale"
                            sourceComponent: runixComboBoxComponent
                            onLoaded: {
                                generalPage.formattingBox = formattingPicker
                                item.Accessible.name = "Formatting locale"
                                item.Accessible.description = Qt.binding(function() {
                                    return generalPage.formattingInfo.error || "Choose a format locale. Restart to apply."
                                })
                                item.searchable = true
                                item.textRole = "label"
                                item.searchRole = "search"
                                item.enabled = Qt.binding(function() { return !generalPage.formattingInfo.pending })
                                item.activated.connect(function(index) {
                                    const choice = generalPage.formattingInfo.choices[index]
                                    if (choice && !generalPage.formattingInfo.pending)
                                        formattingCommands.itemAt(0).send({action: "save", code: choice.code})
                                    refresh()
                                })
                                refresh()
                            }
                            function refresh() {
                                if (!item) return
                                const info = generalPage.formattingInfo
                                if (JSON.stringify(item.model) !== JSON.stringify(info.choices)) item.model = info.choices
                                item.currentIndex = info.invalid ? -1 : info.choices.findIndex(value => value.code === info.committed)
                                item.displayText = info.invalid ? "Invalid saved value; choose a supported locale"
                                    : generalPage.formattingLabel(info.committed)
                            }
                        }
                    }
                    Component {
                        id: languageEditor
                        Loader {
                            id: languagePicker
                            objectName: "settings-content-language"
                            sourceComponent: runixComboBoxComponent
                            onLoaded: {
                                generalPage.languageBox = languagePicker
                                item.Accessible.name = "Content language"
                                item.Accessible.description = Qt.binding(function() {
                                    return generalPage.languageInfo.error || "Choose a language. Restart to apply."
                                })
                                item.searchable = true
                                item.textRole = "label"
                                item.searchRole = "search"
                                item.enabled = Qt.binding(function() { return !generalPage.languageInfo.pending })
                                item.activated.connect(function(index) {
                                    const choice = generalPage.languageInfo.choices[index]
                                    if (choice && !generalPage.languageInfo.pending)
                                        languageCommands.itemAt(0).send({action: "save", code: choice.code})
                                    refresh()
                                })
                                refresh()
                            }
                            function refresh() {
                                if (!item) return
                                const info = generalPage.languageInfo
                                if (JSON.stringify(item.model) !== JSON.stringify(info.choices)) item.model = info.choices
                                item.currentIndex = info.invalid ? -1 : info.choices.findIndex(
                                    value => value.code === info.committed)
                                item.displayText = info.invalid ? "Invalid saved value; using English"
                                    : generalPage.languageLabel(info.committed)
                            }
                        }
                    }
                    Component {
                        id: loginRow
                        Loader {
                            sourceComponent: runixSettingsRowComponent
                            onLoaded: {
                                item.label = "Start at login"
                                item.anchorId = "login"
                                item.description = "Start runix hidden through XDG autostart. Your session must run "
                                    + "XDG autostart entries. Saving a shortcut does not enable this. "
                                    + "Remove duplicate runix startup lines yourself."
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
                        id: layoutRow
                        Loader {
                            sourceComponent: runixSettingsRowComponent
                            onLoaded: {
                                item.label = "Launcher layout"
                                item.anchorId = "launcher-layout"
                                item.description = "Restore the launcher's default size and position. "
                                    + "Settings keeps its own layout. Other settings do not change."
                                item.editorComponent = layoutEditor
                                item.revealRequested.connect(generalPage.reveal)
                            }
                        }
                    }
                    Component {
                        id: layoutEditor
                        Action {
                            objectName: "settings-window-reset"
                            text: "Reset launcher layout"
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
                    id: shortcutSettings
                    objectName: "settings-shortcut-panel"
                    sourceComponent: settings.page === "shortcut" ? runixShortcutSettingsComponent : null
                    onLoaded: {
                        item.info = Qt.binding(function() { return owner.shortcutInfo })
                        item.aliases = Qt.binding(function() { return owner.aliasInfo.aliases || ({}) })
                        item.targetId = Qt.binding(function() {
                            const route = settings.navigation.current ? settings.navigation.current.route : ({})
                            return route.anchor && route.anchor.indexOf("command-") === 0 ? route.anchor.substring(8) : "toggle"
                        })
                        item.requested.connect(owner.shortcutRequest)
                        item.selectionRequested.connect(function(id) {
                            settings.requestNavigation({action: "route", route: {page: "shortcut",
                                anchor: id === "toggle" ? "toggle-shortcut" : "command-" + id}})
                        })
                        Qt.callLater(item.syncTarget)
                        Qt.callLater(settings.restoreView)
                    }
                }
                Loader {
                    id: browserSettings
                    objectName: "settings-browser-panel"
                    sourceComponent: settings.page === "browser" ? runixBrowserSettingsComponent : null
                    onLoaded: Qt.callLater(settings.restoreView)
                }
                Loader {
                    id: networkSettings
                    objectName: "settings-network-panel"
                    sourceComponent: settings.page === "network" ? runixNetworkSettingsComponent : null
                    onLoaded: {
                        item.interactionActive = Qt.binding(function() { return settings.visible && settings.page === "network" })
                        item.editorOpening.connect(function() { settings.pushScreen("network-profile") })
                        item.editorOpenChanged.connect(function() { settings.syncEditorScreen("network-profile", item) })
                        Qt.callLater(settings.restoreView)
                    }
                }
                Loader {
                    id: calculatorSettings
                    objectName: "settings-calculator-panel"
                    sourceComponent: settings.page === "calculator" ? runixCalculatorSettingsComponent : null
                    onLoaded: {
                        item.calculatorInfo = Qt.binding(function() { return owner.calculatorInfo.settings })
                        item.availabilityStatus = Qt.binding(function() {
                            return owner.calculatorInfo.availability ? owner.calculatorInfo.availability.Status : "not-loaded"
                        })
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
