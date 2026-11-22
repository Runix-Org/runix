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
    width: 1000
    height: 700
    readonly property var navigation: routeBridge.count ? routeBridge.itemAt(0).info : ({})
    readonly property string page: navigation.current ? navigation.current.route.page : "general"
    readonly property var pages: navigation.pages || []
    readonly property var filteredPages: pages.filter(value => value.label.toLowerCase().includes(pageFilter.toLowerCase()))
    readonly property string pageTitle: {
        if (page === "appearance" && navigation.current && navigation.current.route.object === "import")
            return "Import theme"
        const value = pages.find(value => value.id === page)
        return value ? value.label : "Settings"
    }
    readonly property bool narrow: width < 800
    readonly property bool nativePopupActive: {
        const children = Overlay.overlay ? Overlay.overlay.children : []
        for (const child of children) if (child.visible) return true
        return false
    }
    readonly property bool contextualInputAllowed: visible && !nativePopupActive && !owner.confirmationActive
        && !owner.shortcutInfo.recording
    readonly property bool inputAllowed: contextualInputAllowed && !owner.notificationFocused
    onNativePopupActiveChanged: if (!nativePopupActive) Qt.callLater(owner.restoreConfirmationFocus)
    readonly property var currentPanel: page === "appearance" ? appearanceSettings.item
        : page === "network" ? networkSettings.item : page === "browser" ? browserSettings.item
        : page === "calculator" ? calculatorSettings.item : page === "shortcut" ? shortcutSettings.item : generalPage
    readonly property var actionFocusControl: currentPanel && currentPanel.actionFocusControl
        ? currentPanel.actionFocusControl : categoryPicker.item
    readonly property string actionContextKey: owner.notificationFocused && owner.feedbackHost === settings
        ? owner.actionContextKey : page + ":" + (navigation.revision || 0) + ":"
        + (currentPanel && currentPanel.actionRevision !== undefined ? currentPanel.actionRevision : "")
        + ":" + JSON.stringify([owner.shortcutInfo.busy, owner.shortcutInfo.recording, owner.shortcutInfo.candidate])
    readonly property var baseContextActions: {
        const panel = currentPanel
        if (page === "shortcut") {
            const info = owner.shortcutInfo, ready = !info.busy && !info.recording
            const values = []
            if (info.saved) values.push({id: "remove", label: "Remove", enabled: ready, busy: info.busy, destructive: true})
            values.push({id: "check", label: "Check again", enabled: ready && info.check_again, busy: info.busy})
            return values.map(value => Object.assign({}, value, {context: actionContextKey}))
        }
        return panel && panel.contextActions ? panel.contextActions.map(value => Object.assign({}, value,
            {context: actionContextKey})) : []
    }
    readonly property var contextActions: owner.notificationFocused && owner.feedbackHost === settings
        ? owner.contextActions : baseContextActions
    readonly property var actionFooter: contextFooter.item
    readonly property var actionsPanel: actionPanel.item
    readonly property bool dirty: !!currentPanel && !!currentPanel.dirty
    readonly property string draftRevision: page + ":" + (!currentPanel ? ""
        : currentPanel.draftRevision !== undefined ? currentPanel.draftRevision
        : currentPanel.actionRevision !== undefined ? currentPanel.actionRevision : "")
    property var pendingNavigation: null
    property int leaveToken: 0
    property bool restoringView: false
    property string highlightedAnchor: ""
    property var highlightedControl: null
    property string pageFilter: ""
    property string pageFocusID: ""
    onActiveFocusItemChanged: {
        let belongs = false
        for (let ancestor = activeFocusItem; ancestor; ancestor = ancestor.parent)
            if (ancestor === currentPanel) { belongs = true; break }
        if (belongs) {
            const name = stableFocus()
            if (name) pageFocusID = name
        }
    }
    palette: owner.palette
    background: Rectangle {
        gradient: Gradient {
            GradientStop { position: 0; color: activeAppearance.surfaces.b0 }
            GradientStop { position: 0.7; color: activeAppearance.surfaces.b1 }
            GradientStop { position: 1; color: activeAppearance.surfaces.b1 }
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
    function saveView() {
        if (restoringView || !navigation.current) return
        const view = currentPanel && currentPanel.contentItem
        routeBridge.itemAt(0).send({action: "saveView", view: {
            scroll: view && view.contentY !== undefined ? Math.max(0, view.contentY) : 0,
            focusId: pageFocusID}})
    }
    function requestNavigation(command) {
        if (!visible || !inputAllowed || owner.onboarding) return false
        if (currentPanel && currentPanel.info && currentPanel.info.busy) return false
        if (command.action === "route") {
            const route = routeBridge.itemAt(0).resolveRoute(command.route)
            if (!route) return false
            command = {action: "route", route: route}
        }
        if (command.action === "route" && navigation.current
                && JSON.stringify(navigation.current.route) === JSON.stringify(command.route)) {
            revealRoute()
            return true
        }
        if (dirty) {
            if (pendingNavigation) return false
            pendingNavigation = {command: command, revision: draftRevision, token: ++leaveToken}
            owner.prepareConfirmation(settings)
            owner.confirmationCommand({action: "discard-settings", token: leaveToken})
            if (!owner.confirmationActive) pendingNavigation = null
            return !!pendingNavigation
        }
        if (command.action === "cancel-network-editor") {
            if (currentPanel && currentPanel.closeEditor) currentPanel.closeEditor()
            if (actionFocusControl) actionFocusControl.forceActiveFocus(Qt.TabFocusReason)
            return true
        }
        return applyNavigation(command)
    }
    function completeLeave(token, confirmed) {
        const pending = pendingNavigation
        if (!pending || pending.token !== token) return
        pendingNavigation = null
        if (pending.revision !== draftRevision || !confirmed) return
        if (currentPanel && currentPanel.discardDraft) currentPanel.discardDraft()
        applyNavigation(pending.command)
    }
    onDraftRevisionChanged: {
        if (pendingNavigation) {
            pendingNavigation = null
            owner.confirmationCommand({action: "cancel-settings"})
        }
    }
    function applyNavigation(command) {
        saveView()
        if (page === "network" && currentPanel && currentPanel.editorOpen && currentPanel.closeEditor)
            currentPanel.closeEditor()
        if (command.action === "cancel-network-editor") {
            if (currentPanel && currentPanel.closeEditor) currentPanel.closeEditor()
            if (actionFocusControl) actionFocusControl.forceActiveFocus(Qt.TabFocusReason)
            return true
        }
        if (command.action === "close") {
            hide()
            if (owner.visible) {
                owner.requestActivate()
                Qt.callLater(owner.restoreFormOrSearchFocus)
            }
            return true
        }
        const accepted = routeBridge.itemAt(0).send(command)
        if (accepted) Qt.callLater(restoreView)
        return accepted
    }
    function openRoute(route) {
        if (owner.onboarding || owner.shortcutInfo.recording || owner.confirmationActive || nativePopupActive) return false
        route = routeBridge.itemAt(0).resolveRoute(route)
        if (!route) return false
        if (visible) return requestNavigation({action: "route", route: route})
        const accepted = routeBridge.itemAt(0).send({action: "route", route: route})
        if (!accepted) return false
        show()
        owner.requestVisibility("focus-settings")
        Qt.callLater(restoreView)
        return true
    }
    function restoreView() {
        if (!visible || !navigation.current || owner.confirmationActive) return
        const entry = navigation.current
        pageFocusID = entry.view.focusId || ""
        const view = currentPanel && currentPanel.contentItem
        restoringView = true
        if (view && view.contentY !== undefined)
            view.contentY = Math.max(0, Math.min(entry.view.scroll || 0, Math.max(0, view.contentHeight - view.height)))
        const target = find(entry.view.focusId || "", contentItem)
        if (target && target.visible && target.enabled) target.forceActiveFocus(Qt.TabFocusReason)
        else if (actionFocusControl) actionFocusControl.forceActiveFocus(Qt.TabFocusReason)
        restoringView = false
        revealRoute()
    }
    function revealRoute() {
        if (!navigation.current || !navigation.current.route.anchor) return
        const anchor = navigation.current.route.anchor
        if (page === "appearance" && currentPanel && navigation.current.route.object === "import") {
            if (anchor === "import-json") currentPanel.importSource = "json"
            else if (anchor === "import-file") currentPanel.importSource = "path"
        }
        const names = {login: "shortcut-autostart", "launcher-layout": "settings-window-reset",
            "interface-scale": "settings-interface-scale", "toggle-shortcut": "shortcut-record",
            "default-browser": "settings-default-browser", "proxy-mode": "network-proxy-mode",
            "proxy-configure": "network-proxy-configure", "proxy-status": "network-proxy-status",
            "rate-updates": "settings-calculator-interval", "appearance-mode": "settings-appearance-mode",
            "calculator-runtime": "settings-calculator-probe", "refresh-rates": "settings-calculator-refresh",
            "light-theme": "settings-light-theme", "dark-theme": "settings-dark-theme",
            "improve-contrast": "settings-improve-contrast", "import-theme": "settings-import-theme",
            "import-source": "appearance-import-source", "import-json": "appearance-import-json",
            "import-file": "appearance-import-file"}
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
        highlightTimer.restart()
    }
    function dispatchContextAction(captured, key) {
        if (owner.notificationFocused && owner.feedbackHost === settings)
            return owner.dispatchContextAction(captured, key)
        if (!inputAllowed || key !== actionContextKey || !captured || captured.context !== key) return false
        const current = baseContextActions.find(value => value.id === captured.id)
        if (!current || !current.enabled || current.busy) return false
        if (page === "shortcut") owner.shortcutRequest(current.id)
        else if (currentPanel && currentPanel.dispatchAction) return currentPanel.dispatchAction(current.id)
        else return false
        return true
    }
    function toggleActions() {
        if (contextualInputAllowed && actionPanel.item && contextActions.length) actionPanel.item.toggle()
    }
    onClosing: function(event) {
        event.accepted = false
        if (owner.notificationFocused && owner.feedbackHost === settings) {
            owner.closeNotificationDetails()
            return
        }
        requestNavigation({action: "close"})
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
    }
    Repeater {
        id: geometryCommands
        model: settingsWindowGeometry
        delegate: Item {
            readonly property var info: JSON.parse(model.snapshot)
            property size rememberedSize: Qt.size(info.width, info.height)
            property bool placementPending: false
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
    Shortcut {
        sequence: "Escape"
        autoRepeat: false
        enabled: settings.contextualInputAllowed
        onActivated: {
            if (actionPanel.item && actionPanel.item.opened) { actionPanel.item.close(); return }
            if (owner.feedbackHost === settings && owner.closeNotificationDetails()) return
            if (settings.page === "appearance" && settings.currentPanel && settings.currentPanel.editorOpen) {
                settings.requestNavigation({action: "route", route: {page: "appearance", anchor: "import-theme"}})
                return
            }
            if (settings.page === "network" && settings.currentPanel && settings.currentPanel.editorOpen) {
                settings.requestNavigation({action: "cancel-network-editor"})
                return
            }
            if (settings.navigation.canBack) settings.requestNavigation({action: "back"})
            else settings.requestNavigation({action: "close"})
        }
    }
    Shortcut { sequence: "Alt+Left"; autoRepeat: false; enabled: settings.inputAllowed && !!navigation.canBack
        onActivated: settings.requestNavigation({action: "back"}) }
    Shortcut { sequence: "Alt+Right"; autoRepeat: false; enabled: settings.inputAllowed && !!navigation.canForward
        onActivated: settings.requestNavigation({action: "forward"}) }
    Shortcut { sequence: "Alt+A"; autoRepeat: false; enabled: settings.contextualInputAllowed && contextActions.length > 0
        onActivated: settings.toggleActions() }
    Shortcut { sequence: "Ctrl+,"; autoRepeat: false; enabled: settings.inputAllowed
        onActivated: { if (settings.actionFocusControl) settings.actionFocusControl.forceActiveFocus() } }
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
        }
    }
    ColumnLayout {
        enabled: !owner.confirmationActive || !owner.decisionHost || owner.decisionHost === settings
        anchors.fill: parent
        anchors.margins: runixControlStyle.contentInset
        spacing: runixControlStyle.formRowSpacing
        RowLayout {
            Layout.fillWidth: true
            Action {
                objectName: "settings-back"
                text: "Back"
                enabled: settings.inputAllowed && !!navigation.canBack
                onClicked: settings.requestNavigation({action: "back"})
            }
            Action {
                objectName: "settings-forward"
                text: "Forward"
                enabled: settings.inputAllowed && !!navigation.canForward
                onClicked: settings.requestNavigation({action: "forward"})
            }
            Label {
                Layout.fillWidth: true
                text: settings.pageTitle
                font.pixelSize: runixControlStyle.titleSize
                font.bold: true
                color: runixControlStyle.text
                elide: Text.ElideRight
            }
            Action { objectName: "settings-close"; text: "Close"; onClicked: settings.requestNavigation({action: "close"}) }
        }
        Loader {
            visible: settings.narrow
            Layout.fillWidth: true
            sourceComponent: settings.narrow ? runixTextFieldComponent : null
            onLoaded: {
                item.placeholderText = "Filter pages…"
                item.Accessible.name = "Filter settings pages"
                item.text = Qt.binding(function() { return settings.pageFilter })
                item.textEdited.connect(function() { settings.pageFilter = item.text })
            }
        }
        Loader {
            id: categoryPicker
            objectName: "settings-category"
            visible: settings.narrow
            Layout.fillWidth: true
            sourceComponent: runixComboBoxComponent
            onLoaded: {
                item.Accessible.name = "Settings page"
                item.model = Qt.binding(function() { return settings.filteredPages.map(value => value.label) })
                item.currentIndex = Qt.binding(function() { return settings.filteredPages.findIndex(value => value.id === settings.page) })
                item.activated.connect(function(index) {
                    const target = settings.filteredPages[index]
                    if (target) settings.requestNavigation({action: "route", route: {page: target.id}})
                    item.currentIndex = Qt.binding(function() { return settings.filteredPages.findIndex(value => value.id === settings.page) })
                })
            }
        }
        RowLayout {
            Layout.fillWidth: true
            Layout.fillHeight: true
            spacing: runixControlStyle.contentInset
            ColumnLayout {
                visible: !settings.narrow
                Layout.preferredWidth: 224
                Layout.fillHeight: true
                Loader {
                    Layout.fillWidth: true
                    sourceComponent: runixTextFieldComponent
                    onLoaded: {
                        item.placeholderText = "Filter pages…"
                        item.Accessible.name = "Filter settings pages"
                        item.text = Qt.binding(function() { return settings.pageFilter })
                        item.textEdited.connect(function() { settings.pageFilter = item.text })
                    }
                }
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
                                implicitHeight: visible ? 38 : 0
                                visible: modelData.label.toLowerCase().includes(settings.pageFilter.toLowerCase())
                                readonly property bool selected: modelData.id === settings.page
                                Rectangle {
                                    anchors.fill: parent
                                    radius: runixControlStyle.radius
                                    color: category.selected ? runixControlStyle.selectedRow
                                        : categoryButton.item && categoryButton.item.down ? runixControlStyle.press
                                        : categoryButton.item && categoryButton.item.hovered ? runixControlStyle.hover : "transparent"
                                }
                                Rectangle {
                                    width: 2; height: parent.height - 12; y: 6
                                    visible: category.selected
                                    color: runixControlStyle.selectionMarker
                                }
                                Loader {
                                    id: categoryButton
                                    objectName: "settings-" + category.modelData.id
                                    anchors.fill: parent
                                    anchors.leftMargin: 8
                                    sourceComponent: runixButtonComponent
                                    onLoaded: {
                                        const glyphs = {general: "⚙", appearance: "◐", shortcut: "⌨", browser: "◎", network: "⇄", calculator: "∑"}
                                        item.text = (glyphs[category.modelData.id] || "") + "  " + category.modelData.label
                                        item.iconOnly = true
                                        item.Accessible.name = category.modelData.label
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
                currentIndex: ["general", "appearance", "shortcut", "browser", "network", "calculator"].indexOf(settings.page)
                ScrollView {
                    id: generalPage
                    readonly property Item actionFocusControl: settings.find("shortcut-autostart", generalPage)
                    readonly property string actionRevision: JSON.stringify([owner.shortcutInfo.busy,
                        owner.shortcutInfo.recording])
                    readonly property var contextActions: [{id: "reset-launcher-layout", label: "Reset launcher layout",
                        enabled: true, busy: false}]
                    function dispatchAction(id) {
                        if (id !== "reset-launcher-layout") return false
                        owner.resetLauncherLayout()
                        return true
                    }
                    function reveal(control) {
                        const view = contentItem
                        const y = control.mapToItem(generalContent, 0, 0).y + generalContent.y
                        const inset = runixControlStyle.spacing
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
                        item.footerControl = Qt.binding(function() { return contextFooter.item ? contextFooter.item.primaryControl : null })
                        item.editorOpen = Qt.binding(function() {
                            return settings.navigation.current && settings.navigation.current.route.object === "import"
                        })
                        item.navigate.connect(function(route) { settings.requestNavigation({action: "route", route: route}) })
                        Qt.callLater(settings.restoreView)
                    }
                }
                Loader {
                    id: shortcutSettings
                    objectName: "settings-shortcut-panel"
                    sourceComponent: settings.page === "shortcut" ? runixShortcutSettingsComponent : null
                    onLoaded: {
                        item.info = Qt.binding(function() { return owner.shortcutInfo })
                        item.requested.connect(owner.shortcutRequest)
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
                        item.cancelRequested.connect(function() {
                            settings.requestNavigation({action: "cancel-network-editor"})
                        })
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
            }
        }
        Loader {
            id: contextFooter
            objectName: "context-footer"
            Layout.fillWidth: true
            Layout.preferredHeight: 36
            sourceComponent: runixActionFooterComponent
            onLoaded: {
                item.secondaryActionID = Qt.binding(function() {
                    if (settings.page === "appearance" && settings.currentPanel && settings.currentPanel.editorOpen)
                        return "appearance-import-cancel"
                    return settings.page === "network" && settings.currentPanel && settings.currentPanel.editorOpen
                        ? "cancel" : ""
                })
                item.actions = Qt.binding(function() { return owner.notificationFocused ? [] : settings.baseContextActions })
                item.actionsAvailable = Qt.binding(function() { return settings.contextActions.length > 0 })
                item.allowed = Qt.binding(function() { return settings.inputAllowed })
                item.toggleAllowed = Qt.binding(function() { return settings.contextualInputAllowed })
                item.triggered.connect(function(action) { settings.dispatchContextAction(action, action.context) })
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
            item.triggered.connect(settings.dispatchContextAction)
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
