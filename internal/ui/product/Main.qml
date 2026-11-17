import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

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
    onClosing: Qt.quit()
    property var launchInfo: ({busy: false})
    property bool integrationOpen: false
    property bool integrationStartupResolved: false
    property bool shortcutStarted: false
    property bool shortcutStartupResolved: false
    property int searchResetSignal: 0
    property bool settingsOpen: false
    property bool onboarding: false
    property var shortcutInfo: ({busy: true, onboarding: false, available: false})
    property var searchContext: null
    property var calculatorContext: null
    property var selectedTarget: ({kind: "launchable"})
    readonly property var searchInfo: searchContext ? searchContext.info : ({})
    readonly property var calculatorInfo: calculatorContext && calculatorContext.state
        ? JSON.parse(calculatorContext.state.snapshot) : ({visible: false})
    readonly property var integrationContext: integrationPanel.count ? integrationPanel.itemAt(0) : null
    readonly property var shortcutContext: shortcutPanel.count ? shortcutPanel.itemAt(0) : null
    readonly property var shortcutFormInfo: shortcutForm.item ? shortcutForm.item.info : ({active: false})
    readonly property bool shortcutFormOpen: !!shortcutFormInfo.active
    readonly property var shortcutDeletion: shortcutFormInfo.deletion || ({active: false, busy: false})
    readonly property string shortcutFormLabel: shortcutFormInfo.editing ? "Edit shortcut" : "Create shortcut"
    property Item deleteInvokingFocus: null
    onShortcutDeletionChanged: {
        if (!deleteDialog.item) return
        if (shortcutDeletion.active && !deleteDialog.item.opened) deleteDialog.item.open()
        else if (!shortcutDeletion.active && deleteDialog.item.opened) deleteDialog.item.close()
    }
    property var pendingFormNavigation: null
    property Item discardInvokingFocus: null
    function openShortcutFormFromCommand() {
        if (!window.visible || settingsOpen || integrationOpen || onboarding || shortcutFormOpen
                || !shortcutForm.item) return false
        shortcutForm.item.request("open")
        return shortcutFormOpen
    }
    function leaveShortcutForm(next) {
        if (!shortcutFormOpen) { if (next) next(); return true }
        if (shortcutFormInfo.busy) return false
        if (shortcutFormInfo.dirty) {
            if (discardDialog.item.opened) return false
            pendingFormNavigation = next || null
            discardInvokingFocus = window.activeFocusItem
            discardDialog.item.open()
            return true
        }
        shortcutForm.item.request("discard")
        if (next) next()
        return true
    }
    function restoreFormOrSearchFocus() {
        launcher.query = shortcutFormOpen && shortcutForm.item ? shortcutForm.item.focusControl
            : searchContext ? searchContext.queryControl : null
        if (window.visible && launcher.query) launcher.query.forceActiveFocus()
    }
    onShortcutFormOpenChanged: {
        actionEpoch++
        Qt.callLater(window.restoreFormOrSearchFocus)
    }
    property int actionEpoch: 0
    readonly property string actionSurface: shortcutFormOpen ? "create-shortcut" : integrationOpen ? "integration"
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
        && !!notifications.item.expanded && notifications.item.containsFocus(notifications.item)
    readonly property bool actionInputAllowed: window.visible && !nativePopupActive && !notificationFocused
        && !shortcutInfo.recording
    readonly property string actionContextKey: actionSurface + ":" + actionEpoch + ":" + (actionSurface === "search"
        ? JSON.stringify(selectedTarget.kind === "calculator"
            ? ["calculator", calculatorInfo.input_revision, calculatorInfo.result_revision]
            : ["launchable", searchInfo.selected_id, searchInfo.generation,
                searchInfo.applied_generation, searchInfo.loading])
        : actionSurface === "create-shortcut" ? JSON.stringify([shortcutFormInfo.instance,
            shortcutFormInfo.revision, shortcutFormInfo.busy, shortcutFormInfo.private_supported])
        : actionSurface === "appearance" ? (appearanceSettings.item ? appearanceSettings.item.actionRevision : "")
        : actionSurface === "calculator" ? (calculatorSettings.item ? calculatorSettings.item.actionRevision : "")
        : actionSurface === "shortcut" ? JSON.stringify([onboarding, shortcutInfo.saved, shortcutInfo.candidate,
                                                         shortcutInfo.can_save, shortcutInfo.recording])
        : actionSurface === "integration" && integrationContext
            ? JSON.stringify([integrationContext.info.phase, integrationContext.info.module_state,
                              integrationContext.info.available, integrationContext.info.automatic]) : "")
    function action(id, label, enabled, busy, destructive, shortcut) {
        return {id: id, label: label, enabled: !!enabled, busy: !!busy, destructive: !!destructive,
                shortcut: shortcut || "", context: actionContextKey,
                busyLabel: actionSurface !== "search" ? "Working…"
                    : selectedTarget.kind === "calculator" ? "Updating…" : "Opening…"}
    }
    readonly property var contextActions: {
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
                values.push(action("edit-shortcut", "Edit shortcut", ready, launchInfo.busy))
                values.push(action("delete-shortcut", "Delete shortcut…", ready, launchInfo.busy, true))
            }
            return values
        }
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
            if (info.saved) values.push(action("remove", "Remove", ready && info.available, info.busy, true))
            values.push(action("refresh", "Check again", ready, info.busy))
            values.push(action("integration", "Integration", ready, false))
            values.push(action("leave", onboarding ? "Not now" : "Back to applications", ready, false))
            return values
        }
        if (actionSurface === "integration" && integrationContext) {
            const setup = integrationContext, info = setup.info
            const values = [action("continue", info.available ? "Continue" : "Not now", !info.busy, info.busy)]
            if (setup.needsInstall && info.path)
                values.push(action("install", info.module_state === "missing" ? "Install" : "Update",
                    !info.busy, info.busy))
            if (info.require && !info.available)
                values.push(action("confirm", "Reload and check", !info.busy && info.module_state === "current", info.busy))
            values.push(action("refresh", "Check again", !info.busy, info.busy))
            return values
        }
        return [] // Browser settings commit immediately; there is no Submit transaction.
    }
    function dispatchContextAction(captured, key) {
        if (!captured || !actionInputAllowed || key !== actionContextKey || captured.context !== key) return false
        const current = contextActions.find(function(value) { return value.id === captured.id })
        if (!current || !current.enabled || current.busy) return false
        if (actionSurface === "search" && selectedTarget.kind === "calculator") {
            if (onboarding || integrationOpen || settingsOpen || !searchContext || !calculatorContext
                    || !calculatorInfo.visible) return false
            const operation = ({copy: "copy", "copy-expression": "copy-expression",
                "put-answer": "put-answer", "refresh-rates": "refresh-rates"})[current.id]
            if (!operation) return false
            calculatorContext.state.command = JSON.stringify({action: operation,
                input_revision: calculatorInfo.input_revision, result_revision: calculatorInfo.result_revision})
        } else if (actionSurface === "search") {
            if (onboarding || integrationOpen || !searchContext) return false
            if (current.id === "primary")
                searchContext.activatePrimary({id: searchInfo.selected_id, generation: searchInfo.applied_generation})
            else if (shortcutForm.item && (current.id === "edit-shortcut" || current.id === "delete-shortcut")) {
                if (current.id === "delete-shortcut") deleteInvokingFocus = window.activeFocusItem
                shortcutForm.item.request(current.id === "edit-shortcut" ? "open-edit" : "open-delete",
                    {target_id: searchInfo.selected_id, generation: searchInfo.applied_generation})
            } else return false
        } else if (actionSurface === "create-shortcut" && shortcutForm.item) {
            shortcutForm.item.submit()
        } else if (actionSurface === "appearance" && appearanceSettings.item) {
            return appearanceSettings.item.dispatchAction(current.id)
        } else if (actionSurface === "calculator" && calculatorSettings.item) {
            return calculatorSettings.item.dispatchAction(current.id)
        } else if (actionSurface === "shortcut") {
            if (current.id === "integration") openIntegration()
            else if (current.id === "leave") {
                shortcutRequest("cancel")
                if (onboarding) shortcutRequest("skip")
                else settingsOpen = false
            } else {
                if (current.id === "refresh") integrationContext.request("refresh")
                shortcutRequest(current.id)
            }
        } else if (actionSurface === "integration") {
            if (current.id === "continue") {
                integrationStartupResolved = true
                integrationOpen = false
                startShortcutSetup()
                if (shortcutStarted) shortcutRequest("refresh")
            } else integrationContext.request(current.id)
        } else return false
        return true
    }
    function toggleActions() {
        if (actionPanel.item && actionInputAllowed && !onboarding && contextActions.length)
            actionPanel.item.toggle()
    }
    Shortcut {
        sequence: "Alt+A"
        context: Qt.WindowShortcut
        autoRepeat: false
        enabled: window.actionInputAllowed && !window.onboarding && window.contextActions.length > 0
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
        if (!integrationStartupResolved || integrationOpen || shortcutStarted) return
        shortcutStarted = true
        shortcutRequest("startup")
    }
    function openIntegration() {
        shortcutRequest("cancel")
        integrationOpen = true
        integrationPanel.itemAt(0).request("refresh")
    }
    function openSettingsFromCommand() {
        if (shortcutFormOpen) return false
        if (!window.visible || window.settingsOpen || window.integrationOpen || window.onboarding) return false
        window.settingsOpen = true
        integrationPanel.itemAt(0).request("refresh")
        window.shortcutRequest("refresh")
        return true
    }
    property string pendingSettingsRoute: ""
    property bool focusScaleOnLoad: false
    function requestSettingsRoute(section) {
        if (!["settings", "appearance", "shortcut"].includes(section) || window.shortcutInfo.recording)
            return false
        if (window.shortcutStartupResolved && (window.onboarding || window.integrationOpen)) return false
        if (shortcutFormOpen) return leaveShortcutForm(function() { window.requestSettingsRoute(section) })
        pendingSettingsRoute = section === "settings" ? "appearance" : section
        applySettingsRoute()
        return true
    }
    function applySettingsRoute() {
        if (!pendingSettingsRoute || !integrationStartupResolved || !shortcutStartupResolved
                || integrationOpen || onboarding) return
        const section = pendingSettingsRoute
        pendingSettingsRoute = ""
        shortcutRequest("cancel")
        settingsTab = section
        focusScaleOnLoad = section === "appearance"
        settingsOpen = true
        integrationPanel.itemAt(0).request("refresh")
        shortcutRequest("refresh")
        Qt.callLater(function() {
            if (section === "appearance" && appearanceSettings.item) {
                focusScaleOnLoad = false
                appearanceSettings.item.focusScale()
            }
        })
    }
    onIntegrationStartupResolvedChanged: Qt.callLater(window.applySettingsRoute)
    onShortcutStartupResolvedChanged: Qt.callLater(window.applySettingsRoute)
    onIntegrationOpenChanged: { actionEpoch++; Qt.callLater(window.applySettingsRoute) }
    onOnboardingChanged: { actionEpoch++; Qt.callLater(window.applySettingsRoute) }
    function backFromSettings() {
        if (!window.onboarding) window.searchResetSignal++
        window.settingsOpen = false
    }
    property string settingsTab: "appearance"
    onSettingsOpenChanged: { actionEpoch++; if (!settingsOpen) shortcutRequest("cancel") }
    onSettingsTabChanged: { actionEpoch++; if (settingsTab !== "shortcut") shortcutRequest("cancel") }
    onVisibleChanged: { if (!visible) shortcutRequest("cancel") }
    Repeater {
        id: launchRepeater
        model: launchState
        delegate: Item {
            readonly property var info: JSON.parse(model.snapshot)
            onInfoChanged: window.launchInfo = info
            Connections {
                target: window
                function onVisibleChanged() { model.command = window.visible }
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
        enabled: !window.shortcutInfo.recording && !window.nativePopupActive
        onActivated: {
            if (window.shortcutInfo.recording) return
            if (notifications.item && notifications.item.closeFocusedDetails()) return
            if (actionPanel.item && actionPanel.item.opened) { actionPanel.item.close(); return }
            if (window.shortcutFormOpen) { window.leaveShortcutForm(null); return }
            if (window.settingsOpen && !window.onboarding) {
                if (window.integrationOpen) {
                    window.integrationOpen = false
                    window.integrationStartupResolved = true
                    window.startShortcutSetup()
                } else window.backFromSettings()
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
            visible: window.shortcutFormOpen || window.settingsOpen || window.integrationOpen || window.onboarding
            // Shortcut forms keep their own return semantics; ordinary Settings still resets search.
            Label {
                text: window.shortcutFormOpen ? window.shortcutFormLabel
                    : window.onboarding ? "Shortcut setup" : window.settingsOpen ? "Settings" : "Integration"
                font.pixelSize: 20
                Layout.fillWidth: true
                MouseArea { anchors.fill: parent; onPressed: windowPolicy.startMove() }
            }
            Action {
                text: "Back"
                id: backButton
                objectName: "settings-back"
                visible: window.shortcutFormOpen || (window.settingsOpen && !window.integrationOpen && !window.onboarding)
                enabled: !window.shortcutFormOpen || !window.shortcutFormInfo.busy
                onClicked: window.shortcutFormOpen ? window.leaveShortcutForm(null) : window.backFromSettings()
            }
            Action {
                id: integrationButton
                objectName: "settings-integration"
                text: window.integrationOpen ? "Back" : "Integration"
                visible: window.integrationOpen || window.settingsOpen || window.onboarding
                onClicked: {
                    if (window.integrationOpen) {
                        window.integrationOpen = false
                        window.integrationStartupResolved = true
                        window.startShortcutSetup()
                    } else window.openIntegration()
                }
            }
        }
        GridLayout {
            visible: window.settingsOpen && !window.onboarding && !window.integrationOpen
            Layout.fillWidth: true
            columns: width >= 800 ? 2 : 1
            RowLayout {
                Layout.fillWidth: true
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
            id: appearanceSettings
            objectName: "settings-appearance-panel"
            Layout.fillWidth: true
            Layout.fillHeight: true
            visible: window.settingsOpen && !window.onboarding && !window.integrationOpen && window.settingsTab === "appearance"
            sourceComponent: visible ? runixAppearanceSettingsComponent : null
            onItemChanged: window.actionEpoch++
            onLoaded: {
                item.footerControl = Qt.binding(function() {
                    return contextFooter.item ? contextFooter.item.primaryControl : null
                })
                if (window.focusScaleOnLoad) {
                    window.focusScaleOnLoad = false
                    Qt.callLater(function() { if (appearanceSettings.item) appearanceSettings.item.focusScale() })
                }
            }
        }
        Loader {
            id: browserSettings
            objectName: "settings-browser-panel"
            Layout.fillWidth: true
            Layout.fillHeight: true
            visible: window.settingsOpen && !window.onboarding && !window.integrationOpen && window.settingsTab === "browser"
            sourceComponent: visible ? runixBrowserSettingsComponent : null
        }
        Loader {
            id: calculatorSettings
            objectName: "settings-calculator-panel"
            Layout.fillWidth: true
            Layout.fillHeight: true
            visible: window.settingsOpen && !window.onboarding && !window.integrationOpen
                && window.settingsTab === "calculator"
            sourceComponent: visible ? runixCalculatorSettingsComponent : null
            onLoaded: {
                item.calculatorInfo = Qt.binding(function() { return window.calculatorInfo.settings })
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
            onLoaded: item.footerControl = Qt.binding(function() {
                return contextFooter.item ? contextFooter.item.primaryControl : null
            })
            onVisibleChanged: {
                if (visible && item) Qt.callLater(window.restoreFormOrSearchFocus)
            }
        }
        Repeater {
            id: integrationPanel
            model: integrationState
            delegate: ColumnLayout {
                id: setup
                Layout.fillWidth: true
                Layout.fillHeight: true
                visible: window.integrationOpen
                readonly property var info: JSON.parse(model.snapshot)
                property bool copied: false
                readonly property bool needsInstall: info.module_state === "missing" || info.module_state === "stale"
                function request(action) {
                    model.command = JSON.stringify({action: action, automatic: automatic.item ? automatic.item.checked : false})
                }
                onInfoChanged: {
                    if (!window.integrationStartupResolved) {
                        window.integrationOpen = info.phase !== "ready" && info.phase !== "unavailable"
                        if (!info.busy && !window.integrationOpen) {
                            window.integrationStartupResolved = true
                            Qt.callLater(window.startShortcutSetup)
                        }
                    }
                    if (window.shortcutStarted && !info.busy) window.shortcutRequest("refresh")
                }
                ScrollView {
                    id: setupScroll
                    ScrollBar.vertical: runixScrollBarComponent.createObject(null)
                    background: Item {}
                    Layout.fillWidth: true
                    Layout.fillHeight: true
                    clip: true
                    contentWidth: availableWidth
                    contentHeight: setupContent.implicitHeight + 8
                    ColumnLayout {
                        id: setupContent
                        x: 4
                        y: 4
                        width: Math.max(0, setupScroll.availableWidth - 8)
                        spacing: runixControlStyle.formRowSpacing
                        RowLayout {
                            Layout.fillWidth: true
                            Label {
                                text: "Hyprland integration"
                                font.pixelSize: runixControlStyle.headingSize
                                Layout.fillWidth: true
                            }
                            Label {
                                text: setup.info.busy ? "Checking…" : setup.info.available ? "Connected" : "Not connected"
                                color: setup.info.busy ? runixControlStyle.loader : setup.info.available
                                    ? runixControlStyle.hueText("green") : runixControlStyle.secondary
                                font.pixelSize: 12
                            }
                        }
                        Notice {
                            text: setup.info.status || ""
                            hue: setup.info.phase === "error" ? "red" : setup.info.available ? "green" : "blue"
                        }
                        Pane {
                            Layout.fillWidth: true
                            visible: !!setup.info.path
                            padding: 16
                            background: Item {}
                            ColumnLayout {
                                anchors.fill: parent
                                spacing: 8
                                RowLayout {
                                    Layout.fillWidth: true
                                    Label {
                                        text: "1. Install module"
                                        font.bold: true
                                        Layout.fillWidth: true
                                    }
                                    Label {
                                        visible: setup.info.module_state === "current"
                                        text: "Current version installed"
                                        color: runixControlStyle.hueText("green")
                                    }
                                }
                                Label {
                                    Layout.fillWidth: true
                                    text: setup.info.path || ""
                                    textFormat: Text.PlainText
                                    font.family: "monospace"
                                    font.pixelSize: 12
                                    color: runixControlStyle.secondary
                                    wrapMode: Text.WrapAnywhere
                                }
                            }
                        }
                        Pane {
                            Layout.fillWidth: true
                            visible: !!setup.info.require && !setup.info.available
                            padding: 16
                            background: Item {}
                            ColumnLayout {
                                anchors.fill: parent
                                spacing: 10
                                RowLayout {
                                    Layout.fillWidth: true
                                    Label {
                                        text: "2. Connect to Hyprland"
                                        font.bold: true
                                        Layout.fillWidth: true
                                    }
                                    Action {
                                        objectName: "copyIntegration"
                                        text: setup.copied ? "Copied" : "Copy"
                                        onClicked: {
                                            requireCode.item.selectAll()
                                            requireCode.item.copy()
                                            requireCode.item.deselect()
                                            setup.copied = true
                                            copiedTimer.restart()
                                        }
                                    }
                                }
                                Label {
                                    Layout.fillWidth: true
                                    text: "Add this line to hyprland.lua. Then click Reload and check."
                                    color: runixControlStyle.secondary
                                    wrapMode: Text.Wrap
                                }
                                Loader {
                                    id: requireCode
                                    Layout.fillWidth: true
                                    sourceComponent: runixTextAreaComponent
                                    onLoaded: {
                                        item.objectName = "integrationCode"
                                        item.text = Qt.binding(function() { return setup.info.require || "" })
                                        item.textFormat = TextEdit.PlainText
                                        item.font.family = "monospace"
                                        item.font.pixelSize = 12
                                        item.readOnly = true
                                        item.wrapMode = TextEdit.WrapAnywhere
                                        item.textChanged.connect(function() { setup.copied = false })
                                    }
                                }
                            }
                        }
                        Loader {
                            id: automatic
                            Layout.fillWidth: true
                            visible: setup.info.phase !== "unavailable"
                            enabled: !setup.info.busy
                            sourceComponent: runixCheckBoxComponent
                            onLoaded: {
                                item.text = "Install and update the module at startup"
                                item.checked = Qt.binding(function() { return !!setup.info.automatic })
                                item.toggled.connect(function() { setup.request("preference") })
                            }
                        }
                        Label {
                            Layout.fillWidth: true
                            visible: setup.info.phase !== "unavailable"
                            text: "Updates and connection checks reload Hyprland. Runix never changes your Hyprland configuration."
                            font.pixelSize: 12
                            color: runixControlStyle.secondary
                            wrapMode: Text.Wrap
                        }
                    }
                }
                Timer {
                    id: copiedTimer
                    interval: 2000
                    onTriggered: setup.copied = false
                }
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
                visible: window.settingsOpen && !window.integrationOpen && (window.onboarding || window.settingsTab === "shortcut")
                readonly property var info: JSON.parse(model.snapshot)
                readonly property var focusControl: window.onboarding ? onboardingSkip.item : backButton.item
                function record() { request(info.recording ? "cancel" : "record") }
                function request(action) { model.command = JSON.stringify({action: action}) }
                function combination(value) {
                    if (!value) return "Not assigned"
                    let parts = []
                    if (value.modifiers & 4) parts.push("Ctrl")
                    if (value.modifiers & 8) parts.push("Alt")
                    if (value.modifiers & 1) parts.push("Shift")
                    if (value.modifiers & 64) parts.push("Super")
                    parts.push("Keycode " + value.keycode)
                    return parts.join(" + ")
                }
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
                    switch (value) {
                    case "owned": return "Assigned to runix"
                    case "free": return "Available"
                    case "foreign":
                    case "conflict": return "Already in use"
                    default: return "Could not check this key combination"
                    }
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
                        text: "Saved: " + shortcuts.combination(shortcuts.info.saved)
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
                        visible: !shortcuts.info.available
                        text: "To set a shortcut, connect the Hyprland module in Integration. "
                            + "You can also continue without a shortcut."
                        wrapMode: Text.Wrap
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
                                : shortcuts.info.candidate ? "New shortcut: " + shortcuts.combination(shortcuts.info.candidate)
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
                        text: "A keycode is the number of a physical key. It stays the same when you change keyboard layouts."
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
                visible: !window.shortcutFormOpen && !window.integrationOpen && !window.settingsOpen
                    && window.shortcutStartupResolved
                Layout.fillWidth: true
                Layout.fillHeight: true
                readonly property bool loading: model.loading
                readonly property bool unavailable: model.unavailable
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
                            } else if (results.item) results.item.activate(target)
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
                                launcher.query = window.shortcutFormOpen && shortcutForm.item ? shortcutForm.item.focusControl
                                    : window.integrationOpen ? integrationButton.item
                                    : window.settingsOpen ? (window.onboarding && shortcutPanel.itemAt(0)
                                        ? shortcutPanel.itemAt(0).focusControl : backButton.item) : item
                                if (window.visible && launcher.query) launcher.query.forceActiveFocus()
                            }
                            Connections {
                                target: window
                                function onSearchResetSignalChanged() { search.resetSearch() }
                                function onIntegrationOpenChanged() { query.updateFocus() }
                                function onSettingsOpenChanged() { query.updateFocus() }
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
                                item.providerLoading = Qt.binding(function() { return catalog.loading })
                                item.providerUnavailable = Qt.binding(function() { return catalog.unavailable })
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
            Layout.preferredHeight: item ? item.implicitHeight : 44
            visible: !window.onboarding && window.contextActions.length > 0
            sourceComponent: runixActionFooterComponent
            onLoaded: {
                item.contextLabel = Qt.binding(function() {
                    return window.shortcutFormOpen ? window.shortcutFormLabel : ""
                })
                item.contextIcon = Qt.binding(function() {
                    return window.shortcutFormOpen ? shortcutFormIcon : ""
                })
                item.actions = Qt.binding(function() { return window.contextActions })
                item.allowed = Qt.binding(function() { return window.actionInputAllowed })
                item.toggleAllowed = Qt.binding(function() { return window.actionInputAllowed && !window.onboarding })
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
            item.allowed = Qt.binding(function() { return window.actionInputAllowed && !window.onboarding })
            item.fallbackFocus = Qt.binding(function() {
                return window.actionSurface === "appearance" && appearanceSettings.item
                    ? appearanceSettings.item.actionFocusControl
                    : window.actionSurface === "calculator" && calculatorSettings.item
                        ? calculatorSettings.item.actionFocusControl : launcher.query
            })
            item.bottomInset = Qt.binding(function() { return contextFooter.height + 16 })
            item.triggered.connect(window.dispatchContextAction)
        }
    }
    Loader {
        id: discardDialog
        objectName: "shortcut-discard-dialog"
        sourceComponent: runixPopupComponent
        onLoaded: {
            item.parent = window.Overlay.overlay
            item.modalScrim = true
            item.width = Qt.binding(function() { return Math.min(360, window.width - 32) })
            item.x = Qt.binding(function() { return (window.width - item.width) / 2 })
            item.y = Qt.binding(function() { return (window.height - item.height) / 2 })
            item.contentItem = discardContent.createObject(item)
        }
        Connections {
            target: discardDialog.item
            function onOpened() {
                Qt.callLater(function() {
                    if (discardDialog.item.opened) discardDialog.item.contentItem.focusKeep()
                })
            }
            function onClosed() {
                window.pendingFormNavigation = null
                if (window.shortcutFormOpen && window.discardInvokingFocus)
                    window.discardInvokingFocus.forceActiveFocus()
                window.discardInvokingFocus = null
            }
        }
    }
    Component {
        id: discardContent
        ColumnLayout {
            function focusKeep() { if (discardKeep.item) discardKeep.item.forceActiveFocus() }
            readonly property Item keepControl: discardKeep.item
            readonly property Item discardControl: discardButton.item
            spacing: runixControlStyle.formRowSpacing
            Label {
                text: "Discard changes?"
                font.pixelSize: runixControlStyle.headingSize
                font.bold: true
            }
            Label {
                Layout.fillWidth: true
                text: "Your shortcut has not been saved."
                wrapMode: Text.Wrap
                color: runixControlStyle.secondary
            }
            RowLayout {
                Layout.fillWidth: true
                Action {
                    id: discardKeep
                    objectName: "shortcut-keep-editing"
                    text: "Keep editing"
                    primary: true
                    onClicked: discardDialog.item.close()
                }
                Item { Layout.fillWidth: true }
                Action {
                    id: discardButton
                    objectName: "shortcut-discard"
                    text: "Discard"
                    destructive: true
                    onClicked: {
                        const next = window.pendingFormNavigation
                        discardDialog.item.close()
                        shortcutForm.item.request("discard")
                        if (next) next()
                    }
                }
            }
        }
    }
    Loader {
        id: deleteDialog
        objectName: "shortcut-delete-dialog"
        sourceComponent: runixPopupComponent
        onLoaded: {
            item.parent = window.Overlay.overlay
            item.modalScrim = true
            item.closePolicy = Qt.binding(function() {
                return window.shortcutDeletion.busy ? Popup.NoAutoClose : Popup.CloseOnEscape
            })
            item.width = Qt.binding(function() { return Math.min(400, window.width - 32) })
            item.x = Qt.binding(function() { return (window.width - item.width) / 2 })
            item.y = Qt.binding(function() { return (window.height - item.height) / 2 })
            item.contentItem = deleteContent.createObject(item)
        }
        Connections {
            target: deleteDialog.item
            function onOpened() {
                Qt.callLater(function() {
                    if (deleteDialog.item.opened) deleteDialog.item.contentItem.cancelControl.forceActiveFocus()
                })
            }
            function onClosed() {
                const cancelled = !!window.shortcutDeletion.active
                if (cancelled) shortcutForm.item.request("delete-cancel", {instance: window.shortcutDeletion.instance})
                if (cancelled && window.deleteInvokingFocus) window.deleteInvokingFocus.forceActiveFocus()
                else window.restoreFormOrSearchFocus()
                window.deleteInvokingFocus = null
            }
        }
    }
    Component {
        id: deleteContent
        ColumnLayout {
            readonly property Item cancelControl: deleteCancel.item
            readonly property Item confirmControl: deleteConfirm.item
            spacing: runixControlStyle.formRowSpacing
            Label {
                text: "Delete shortcut?"
                font.pixelSize: runixControlStyle.headingSize
                font.bold: true
            }
            ScrollView {
                id: deletionScroll
                Layout.fillWidth: true
                Layout.preferredHeight: Math.min(deleteMessage.implicitHeight + 8, Math.max(40, window.height - 180))
                contentWidth: availableWidth
                contentHeight: deleteMessage.implicitHeight + 8
                clip: true
                background: Item {}
                ScrollBar.vertical: runixScrollBarComponent.createObject(null)
                ColumnLayout {
                    id: deleteMessage
                    x: 4; y: 4
                    width: Math.max(0, deletionScroll.availableWidth - deletionScroll.effectiveScrollBarWidth - 8)
                    spacing: runixControlStyle.spacing
                    Label {
                        Layout.fillWidth: true
                        text: window.shortcutDeletion.name || ""
                        textFormat: Text.PlainText
                        wrapMode: Text.WrapAnywhere
                    }
                    Label {
                        Layout.fillWidth: true
                        text: "This shortcut will be deleted. You cannot undo this."
                        textFormat: Text.PlainText
                        wrapMode: Text.Wrap
                        color: runixControlStyle.secondary
                    }
                    Label {
                        Layout.fillWidth: true
                        visible: !!window.shortcutDeletion.error
                        text: window.shortcutDeletion.error || ""
                        textFormat: Text.PlainText
                        wrapMode: Text.Wrap
                        color: runixControlStyle.error
                    }
                }
            }
            RowLayout {
                Layout.fillWidth: true
                Action {
                    id: deleteCancel
                    objectName: "shortcut-delete-cancel"
                    text: "Cancel"
                    primary: true
                    enabled: !window.shortcutDeletion.busy
                    onClicked: deleteDialog.item.close()
                }
                Item { Layout.fillWidth: true }
                Action {
                    id: deleteConfirm
                    objectName: "shortcut-delete-confirm"
                    text: "Delete"
                    destructive: true
                    busy: !!window.shortcutDeletion.busy
                    enabled: !window.shortcutDeletion.busy
                    onClicked: shortcutForm.item.request("delete-confirm", {instance: window.shortcutDeletion.instance})
                }
            }
        }
    }
    Loader {
        id: notifications
        anchors.fill: parent
        z: 100
        sourceComponent: runixNotificationsComponent
        onLoaded: {
            item.hostWindow = window
            item.searchControl = Qt.binding(function() { return launcher.query })
            item.recording = Qt.binding(function() { return !!window.shortcutInfo.recording })
        }
    }
}
