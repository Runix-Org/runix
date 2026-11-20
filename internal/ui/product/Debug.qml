import QtQuick

Item {
    id: debug
    parent: productDebugWindow.contentItem
    property var window: productDebugWindow
    property int frames: 0
    property int frameRequests: 0
    Repeater {
        id: confirmationFixtures
        model: confirmationFixtureState
        delegate: Item {
            readonly property var info: JSON.parse(model.snapshot)
            function send(action, longText) {
                model.command = JSON.stringify({action: action, long: !!longText})
            }
        }
    }

    Connections {
        target: debug.window
        function onFrameSwapped() { debug.frames++ }
    }

    function find(name, root) {
        if (root.objectName === name) return root
        for (const child of root.children || []) {
            const found = find(name, child)
            if (found) return found
        }
        return null
    }

    function control(name) {
        const item = find(name, window.contentItem)
        return item && item.item ? item.item : item
    }

    function register(name, role, label, actions, activate) {
        const item = control(name)
        if (!item) throw new Error("Missing product control: " + name)
        semanticDebug.registerControl(name, item, role, label, actions, activate, false)
        return semanticDebug.controls[name]
    }
    function registerFooterControls() {
        for (const id of ["search-primary-action", "settings-scale-apply", "shortcut-submit"])
            delete semanticDebug.controls[id]
        const footer = control("context-footer")
        if (!footer) return
        semanticDebug.registerControl("context-primary-action", footer.primaryControl,
                                      "button", "Primary settings action", ["focus"], null, false)
        if (window.actionSurface === "search") {
            semanticDebug.registerControl("search-primary-action", footer.primaryControl,
                                          "button", "Primary action", [], null, false)
        } else if (window.actionSurface === "create-shortcut") {
            semanticDebug.registerControl("shortcut-submit", footer.primaryControl,
                                          "button", "Submit", ["focus"], null, false)
        } else if (window.actionSurface === "appearance") {
            semanticDebug.registerControl("settings-scale-apply", footer.primaryControl,
                "button", "Apply and restart", ["focus", "activate"], function() {
                    const action = window.contextActions.find(function(value) { return value.id === "settings-scale-apply" })
                    window.dispatchContextAction(action, window.actionContextKey)
                }, false)
        }
    }
    Connections {
        target: debug.window
        function onActionSurfaceChanged() { Qt.callLater(debug.registerFooterControls) }
    }

    function registerScaleControls() {
        if (!control("settings-interface-scale")) return
        const scale = register("settings-interface-scale", "combobox", "Interface scale", ["focus"])
        scale.readValue = function() { return control("settings-interface-scale").displayText }
        registerFooterControls()
        register("appearance-import-json", "textbox", "Original JSON", ["focus", "replace", "select"])
        register("appearance-import-file", "textbox", "Local JSON file path", ["focus", "replace", "select"])
    }
    function registerBrowserControls() {
        if (!control("settings-default-browser")) return
        const browser = register("settings-default-browser", "combobox", "Default browser", ["focus"])
        browser.readValue = function() { return control("settings-default-browser").displayText }
    }
    function registerCalculatorControls() {
        if (!control("settings-calculator-interval")) return
        const interval = register("settings-calculator-interval", "combobox", "Automatic rate updates", ["focus"])
        interval.readValue = function() { return control("settings-calculator-interval").displayText }
    }
    function registerNetworkControls() {
        if (!control("settings-network-panel")) return
        const mode = register("network-proxy-mode", "combobox", "Proxy", ["focus"])
        mode.readValue = function() { return control("network-proxy-mode").displayText }
        const url = register("network-proxy-url", "textbox", "Proxy URL", ["focus", "replace", "select"])
        url.readValue = function() {
            return String(control("network-proxy-url").text).replace(/^(\w+:\/\/)[^/]*@/, "$1[redacted]@")
        }
        register("network-proxy-username", "textbox", "Proxy username", ["focus", "replace", "select"])
        semanticDebug.registerControl("network-proxy-password", control("network-proxy-password"),
                                      "textbox", "Proxy password", ["focus"], null, true)
        register("network-proxy-guidance", "text", "Secret storage guidance", ["focus"])
    }
    Connections {
        id: networkChanges
        target: debug.find("settings-network-panel", window.contentItem)
        function onLoaded() { debug.registerNetworkControls() }
        function onItemChanged() {
            if (!networkChanges.target.item) {
                for (const name of ["network-proxy-mode", "network-proxy-url", "network-proxy-username",
                                    "network-proxy-password", "network-proxy-guidance"])
                    delete semanticDebug.controls[name]
            }
        }
    }
    Connections {
        id: calculatorChanges
        target: debug.find("settings-calculator-panel", window.contentItem)
        function onLoaded() { debug.registerCalculatorControls() }
        function onItemChanged() {
            if (!calculatorChanges.target.item) delete semanticDebug.controls["settings-calculator-interval"]
        }
    }
    function registerShortcutFormControls() {
        for (const suffix of ["name", "url", "description"])
            register("shortcut-form-" + suffix, "textbox", suffix, ["focus", "replace", "select"])
        const browser = register("shortcut-form-browser", "combobox", "Open with", ["focus"])
        browser.readValue = function() { return control("shortcut-form-browser").displayText }
        register("shortcut-private-guidance", "text", "Private guidance", [])
        register("shortcut-browser-guidance", "text", "Browser guidance", [])
        register("shortcut-form-private", "checkbox", "Private", ["focus"])
    }
    Connections {
        id: browserChanges
        target: debug.find("settings-browser-panel", window.contentItem)
        function onLoaded() { debug.registerBrowserControls() }
        function onItemChanged() {
            if (!browserChanges.target.item) delete semanticDebug.controls["settings-default-browser"]
        }
    }
    Connections {
        id: appearanceChanges
        target: debug.find("settings-appearance-panel", window.contentItem)
        function onLoaded() { debug.registerScaleControls() }
        function onItemChanged() {
            if (!appearanceChanges.target.item) {
                delete semanticDebug.controls["settings-interface-scale"]
                delete semanticDebug.controls["settings-scale-apply"]
                delete semanticDebug.controls["appearance-import-json"]
                delete semanticDebug.controls["appearance-import-file"]
            }
        }
    }

    function registerHistoryControls() {
        if (!control("notification-history-query")) return
        register("notification-history-query", "textbox", "Search notifications", ["focus", "replace", "select"])
        const filter = register("notification-history-filter", "combobox", "Notification type", ["focus"])
        filter.readValue = function() { return control("notification-history-filter").displayText }
        register("notification-history-list", "list", "Notifications History", ["focus"])
    }
    Connections {
        target: debug.find("notifications-history-panel", window.contentItem)
        function onLoaded() { debug.registerHistoryControls() }
    }
    Component.onCompleted: {
        semanticDebug.window = window
        semanticDebug.windowID = "runix"
        semanticDebug.inspectWindow = function() {
            const results = control("search-results")
            const appearance = control("settings-appearance-panel")
            const network = control("settings-network-panel")
            const browser = control("settings-browser-panel")
            return {screen: window.shortcutFormOpen ? (window.shortcutFormInfo.editing ? "edit-shortcut" : "create-shortcut")
                        : window.onboarding ? "onboarding"
                        : window.settingsOpen ? "settings"
                        : window.historyOpen ? "notifications-history" : "search",
                    ready: window.shortcutStartupResolved,
                    search: results ? results.inspect() : null,
                    calculator: window.calculatorInfo,
                    notification_history: window.historyInfo,
                    selected_target: window.selectedTarget,
                    actions: control("context-actions-panel") ? control("context-actions-panel").inspect() : null,
                    confirmation: control("confirmation-dialog") ? control("confirmation-dialog").inspect() : null,
                    confirmation_fixture: confirmationFixtures.itemAt(0) ? confirmationFixtures.itemAt(0).info : null,
                    notifications: control("notifications") ? {
                        current: control("notifications").currentEntry,
                        progress: control("notifications").progress,
                        presented: !!control("context-footer").notificationPresented,
                        hovered: control("notifications").hovered,
                        expanded: control("notifications").expanded,
                        details: control("notifications").inspectDetails(),
                        allowed: control("notifications").toastAllowed,
                        footer_height: control("context-footer").height
                    } : null,
                    shortcut_form: window.shortcutFormInfo,
                    shortcut_deletion: window.shortcutDeletion,
                    shortcut_settings: window.shortcutInfo,
                    action_context: {surface: window.actionSurface, key: window.actionContextKey,
                        allowed: window.actionInputAllowed, modal: window.modalActive,
                        recording: !!window.shortcutInfo.recording, descriptors: window.contextActions},
                    rendering: {frames: frames, frame_swapped: frames > 0, requests: frameRequests,
                                renderer_api: debug.GraphicsInfo.api},
                    settings: {tab: window.settingsTab,
                               default_browser: browser && browser.browserInfo ? browser.browserInfo : null,
                               proxy: network && network.info ? network.info : null},
                    calculator_settings: window.calculatorInfo.settings}
        }
        register("search-query", "textbox", "Search applications, shortcuts and commands", ["focus", "replace", "select"])
        register("calculator-card", "button", "Calculator answer", [])
        semanticDebug.registerControl("footer-notification", control("context-footer").notificationControl,
                                      "button", "Notification details", [], null, false)
        const results = register("search-results", "list", "Search results", ["focus", "select"])
        results.inspect = function() { return control("search-results").inspect() }
        results.select = function(text) {
            if (!/^[0-9]+$/.test(text)) return false
            return control("search-results").select(Number(text))
        }
        registerFooterControls()
        registerShortcutFormControls()
        registerHistoryControls()
        const confirmation = control("confirmation-dialog")
        semanticDebug.registerControl("confirmation-cancel", confirmation.cancelControl,
                                      "button", "Cancel confirmation", ["focus"], null, false)
        semanticDebug.registerControl("confirmation-confirm", confirmation.confirmControl,
                                      "button", "Confirm action", ["focus"], null, false)
        semanticDebug.registerControl("confirmation-fixture", window.contentItem,
                                      "fixture", "Private confirmation fixture", [], null, false)
        semanticDebug.controls["confirmation-fixture"].handleAction = function(request) {
            if (!["default", "warning", "destructive", "cancel-source", "notify", "motion"].includes(request.action))
                return semanticDebug.fail("unsupported_action", "Choose a supported confirmation fixture")
            if (request.action === "motion") confirmation.reducedMotion = request.text === "reduced"
            else confirmationFixtures.itemAt(0).send(request.action, request.text === "long")
            return {result: {classification: "semantic", target: request.target, action: request.action}}
        }
        semanticDebug.registerControl("context-actions-toggle", control("context-footer").actionsControl,
                                      "button", "Actions", ["focus", "activate"], window.toggleActions, false)
        register("actions-search", "textbox", "Search actions", ["focus", "replace", "select"])
        register("shortcut-record", "button", "Record shortcut", ["focus", "activate"], function() {
            control("shortcut-record").clicked()
        })
        register("shortcut-autostart", "checkbox", "Start at login", ["focus"])
        register("settings-back", "button", "Back", ["focus", "activate"], function() {
            control("settings-back").clicked()
        })
        register("settings-general", "button", "General", ["focus", "activate"], function() {
            control("settings-general").clicked()
        })
        register("settings-appearance", "button", "Appearance", ["focus", "activate"], function() {
            control("settings-appearance").clicked()
        })
        register("settings-shortcut", "button", "Keyboard shortcut", ["focus", "activate"], function() {
            control("settings-shortcut").clicked()
        })
        register("settings-browser", "button", "Browser", ["focus", "activate"], function() {
            control("settings-browser").clicked()
        })
        register("settings-calculator", "button", "Calculator", ["focus", "activate"], function() {
            control("settings-calculator").clicked()
        })
        register("settings-window-reset", "button", "Reset window layout", ["focus", "activate"], function() {
            control("settings-window-reset").clicked()
        })
        // No generic result activation: development inspection does not authorize external launches.
        semanticDebug.registerControl("settings-open", window.contentItem, "navigation", "Open settings",
                                      ["activate"], null, false)
        semanticDebug.controls["settings-open"].handleAction = function(request) {
            if (request.action !== "activate")
                return semanticDebug.fail("unsupported_action", "This control does not support this action")
            if (!window.openSettingsFromCommand())
                return semanticDebug.fail("unavailable", "Settings navigation is not available")
            return {result: {classification: "semantic", target: request.target, action: request.action}}
        }
        semanticDebug.registerControl("render-frame", window.contentItem, "status", "Request a frame",
                                      ["activate"], function() {
            frameRequests++
            window.update()
        }, false)
    }
}
