import QtQuick
import QtQuick.Controls

Item {
    id: debug
    parent: productDebugWindow.contentItem
    property var window: productDebugWindow
    property var settingsWindow: productDebugWindow.settingsWindow
    function controlWindow(name) {
        if (name === "notifications" || name === "footer-notification") return window.feedbackHost || window
        if (name.indexOf("confirmation-") === 0 || name === "confirmation-dialog")
            return window.decisionHost || window
        if (name === "context-footer" || name === "context-actions-panel" || name === "actions-search")
            return window.feedbackHost || window
        if (name === "shortcut-record") return window.onboarding ? window : settingsWindow
        if (name.indexOf("recorder-") === 0)
            return window.shortcutInfo.recorder_source_instance || window.onboarding ? window : settingsWindow
        if (name.indexOf("settings-") === 0 || name.indexOf("network-") === 0
                || name.indexOf("appearance-") === 0 || name.indexOf("translator-") === 0
                || name.indexOf("preferred-") === 0
                || name === "shortcut-autostart"
                || name.indexOf("third-party-") === 0 || name.indexOf("license-open-") === 0)
            return settingsWindow
        return window
    }
    property int frames: 0
    property int frameRequests: 0
    property int settingsFrames: 0
    property int settingsFrameRequests: 0
	property var storageInfo: ({})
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
    Connections {
        target: debug.settingsWindow
        function onFrameSwapped() { debug.settingsFrames++ }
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
        const owner = controlWindow(name)
        const item = find(name, owner.contentItem) || find(name, owner.Overlay.overlay)
        return item && item.item ? item.item : item
    }

    function register(name, role, label, actions, activate) {
        const item = control(name)
        if (!item) throw new Error("Missing product control: " + name)
        semanticDebug.registerControl(name, item, role, label, actions, activate, false, controlWindow(name))
        return semanticDebug.controls[name]
    }
    function registerSearchEmptyAction() {
        delete semanticDebug.controls["search-empty-action"]
        const results = control("search-results")
        if (results && results.emptyActionControl)
            semanticDebug.registerControl("search-empty-action", results.emptyActionControl,
                "button", "Create shortcut", ["focus"], null, false, window)
    }
    Connections {
        target: debug.control("search-results")
        function onEmptyActionControlChanged() { debug.registerSearchEmptyAction() }
    }
    function registerShortcutControls() {
        delete semanticDebug.controls["shortcut-record"]
        if (!control("shortcut-record")) return
        register("shortcut-record", "button", "Record shortcut", ["focus", "activate"], function() {
            control("shortcut-record").clicked()
        })
    }
    function registerRecorderControls() {
        for (const id of ["recorder-cancel", "recorder-confirm"]) {
            delete semanticDebug.controls[id]
            if (control(id)) register(id, "button", id === "recorder-confirm" ? "Confirm" : "Cancel", ["focus"])
        }
    }
    Connections {
        target: window
        function onShortcutInfoChanged() { Qt.callLater(debug.registerRecorderControls) }
    }
    function registerLicenseControls() {
        for (const id of Object.keys(semanticDebug.controls)) {
            if (id.indexOf("third-party-") === 0 || id.indexOf("license-open-") === 0)
                delete semanticDebug.controls[id]
        }
        if (settingsWindow.page !== "about") return
        const row = control("third-party-licenses")
        if (row && !semanticDebug.controls["third-party-licenses"])
            register("third-party-licenses", "button", "Third-party licenses", ["focus", "activate"], function() {
                control("third-party-licenses").clicked()
            })
        const copy = control("third-party-license-copy")
        if (copy && !semanticDebug.controls["third-party-license-copy"])
            register("third-party-license-copy", "button", "Copy license text", ["focus", "activate"], function() {
                control("third-party-license-copy").clicked()
            })
        const text = control("third-party-license-text")
        if (text && !semanticDebug.controls["third-party-license-text"])
            semanticDebug.registerControl("third-party-license-text", text, "textbox", "Complete license text",
                ["focus", "select"], null, true, settingsWindow)
        const info = settingsWindow.inspectLicenses()
        for (const id of info ? info.list_ids : []) {
            const name = "license-open-" + id
            if (control(name) && !semanticDebug.controls[name])
                register(name, "button", "Open license details", ["focus", "activate"], function() {
                    control(name).clicked()
                })
        }
        for (const name of info ? info.source_control_ids : []) {
            if (control(name) && !semanticDebug.controls[name])
                register(name, "button", "Open license source", ["focus"])
        }
    }
    function registerFooterControls() {
        for (const id of ["search-primary-action", "settings-scale-restart", "shortcut-submit",
                          "settings-formatting-locale", "settings-ranking-reset"])
            delete semanticDebug.controls[id]
        const footer = control("context-footer")
        if (!footer) return
        const host = controlWindow("context-footer")
        semanticDebug.registerControl("context-primary-action", footer.primaryControl,
            "button", "Primary settings action", ["focus"], null, false, host)
        semanticDebug.registerControl("screen-back", footer.backControl,
            "button", "Back", [], null, false, host)
        if (host === settingsWindow) {
            if (settingsWindow.contextActions.some(value => value.id === "settings-scale-restart"))
                semanticDebug.registerControl("settings-scale-restart", footer.primaryControl,
                    "button", "Restart", ["focus"], null, false, settingsWindow)
            if (settingsWindow.page === "general" && control("settings-formatting-locale"))
                semanticDebug.registerControl("settings-formatting-locale", control("settings-formatting-locale"),
                    "combobox", "Formatting locale", ["focus"], null, false, settingsWindow)
            if (settingsWindow.page === "general" && control("settings-ranking-reset"))
                semanticDebug.registerControl("settings-ranking-reset", control("settings-ranking-reset"),
                    "button", "Reset Search Ranking", ["focus"], null, false, settingsWindow)
        } else if (window.actionSurface === "search") {
            semanticDebug.registerControl("search-primary-action", footer.primaryControl,
                "button", "Primary action", [], null, false, host)
        } else if (window.actionSurface === "create-shortcut") {
            semanticDebug.registerControl("shortcut-submit", footer.primaryControl,
                "button", "Submit", ["focus"], null, false, host)
        }
    }
    function registerApplicationPreviewControls() {
        for (const id of Object.keys(semanticDebug.controls)) {
            if (id.indexOf("application-preview-value-") === 0 || id.indexOf("application-preview-copy-") === 0
                    || id === "application-preview-scroll")
                delete semanticDebug.controls[id]
        }
        const panel = control("application-preview-panel")
        if (!window.applicationPreviewOpen || !panel || !panel.inspect) return
        if (panel.focusControl)
            semanticDebug.registerControl("application-preview-scroll", panel.focusControl,
                "scrollbar", "Application Details", ["focus"], null, true, window)
        for (const id of panel.inspect().field_ids || []) {
            const valueID = "application-preview-value-" + id
            const copyID = "application-preview-copy-" + id
            if (control(valueID))
                semanticDebug.registerControl(valueID, control(valueID), "textbox", panel.rows.find(row => row.id === id).label,
                    ["focus", "select"], null, true, window)
            if (control(copyID)) register(copyID, "button", panel.rows.find(row => row.id === id).copy_label, ["focus"])
        }
    }
    Connections {
        target: debug.window
        function onActionSurfaceChanged() { Qt.callLater(debug.registerFooterControls) }
        function onApplicationPreviewOpenChanged() { Qt.callLater(debug.registerApplicationPreviewControls) }
        function onOnboardingChanged() { Qt.callLater(debug.registerShortcutControls) }
    }
    Connections {
        target: debug.settingsWindow
        function onPageChanged() {
            Qt.callLater(debug.registerShortcutControls)
            Qt.callLater(debug.registerLicenseControls)
	        Qt.callLater(debug.registerStorageSettingsControls)
	        Qt.callLater(debug.registerSecretStorageControls)
	    }
        function onCurrentScreenChanged() {
            Qt.callLater(debug.registerLicenseControls)
            Qt.callLater(debug.registerStorageSettingsControls)
        }
        function onActionContextKeyChanged() {
            Qt.callLater(debug.registerFooterControls)
            Qt.callLater(debug.registerLicenseControls)
        }
    }

    function registerScaleControls() {
        if (!control("settings-interface-scale")) return
        const scale = register("settings-interface-scale", "combobox", "Interface scale", ["focus"])
        scale.readValue = function() { return control("settings-interface-scale").displayText }
        const tray = register("settings-tray-icon-color", "combobox", "Tray icon color", ["focus"])
        tray.readValue = function() { return control("settings-tray-icon-color").displayText }
        registerFooterControls()
        for (const id of ["settings-appearance-mode", "settings-light-theme", "settings-dark-theme"])
            register(id, "combobox", id, ["focus"])
        register("settings-improve-contrast", "checkbox", "Improve contrast", ["focus"])
        const background = register("settings-background-mode", "checkbox", "Use simulated background", ["focus"])
        background.readValue = function() { return control("settings-background-mode").checked }
        const transparency = register("settings-background-transparency", "slider", "Window transparency", ["focus"])
        transparency.readValue = function() { return control("settings-background-transparency").value }
        register("settings-theme-folder", "textbox", "Theme folder path", ["focus", "select"])
        for (const id of ["settings-theme-directory-copy", "settings-theme-help", "settings-theme-problems",
                          "settings-light-theme-export", "settings-dark-theme-export"])
            register(id, "button", id, ["focus"])
		register("settings-theme-choose", "button", "Choose theme", ["focus"])
	}
    function registerBrowserControls() {
        if (!control("settings-default-browser")) return
        const browser = register("settings-default-browser", "combobox", "Default browser", ["focus"])
        browser.readValue = function() { return control("settings-default-browser").displayText }
    }
    function registerSecretStorageControls() {
		if (settingsWindow.page !== "general" || !control("settings-secret-storage")) return
		const choice = register("settings-secret-storage", "combobox", "Secret storage", ["focus"])
		choice.readValue = function() { return control("settings-secret-storage").displayText }
	}
    function registerCalculatorControls() {
        for (const id of ["settings-calculator-interval", "settings-calculator-probe",
                          "settings-calculator-refresh", "settings-calculator-information-probe"])
            delete semanticDebug.controls[id]
        const editor = control("settings-calculator-interval")
        if (editor) {
            const interval = register("settings-calculator-interval", "combobox", "Automatic updates", ["focus"])
            interval.readValue = function() { return editor.displayText }
        }
        for (const entry of [["settings-calculator-probe", "Try again"],
                             ["settings-calculator-refresh", "Update now"],
                             ["settings-calculator-information-probe", "Check again"]]) {
            if (control(entry[0])) register(entry[0], "button", entry[1], ["focus"])
        }
    }
    function registerNetworkControls() {
        if (!control("settings-network-panel")) return
        const mode = register("network-proxy-mode", "combobox", "Proxy", ["focus"])
        mode.readValue = function() { return control("network-proxy-mode").displayText }
        semanticDebug.registerControl("network-proxy-protocol", control("network-proxy-protocol"),
                                      "combobox", "Proxy protocol", ["focus"], null, true, settingsWindow)
        for (const [id, label] of [["network-proxy-host", "Proxy host"], ["network-proxy-port", "Proxy port"]])
            semanticDebug.registerControl(id, control(id), "textbox", label,
                                          ["focus", "replace", "select"], null, true, settingsWindow)
        semanticDebug.registerControl("network-proxy-username", control("network-proxy-username"),
                                      "textbox", "Proxy username", ["focus"], null, true, settingsWindow)
        semanticDebug.registerControl("network-proxy-password", control("network-proxy-password"),
                                      "textbox", "Proxy password", ["focus"], null, true, settingsWindow)
        register("network-proxy-configure", "button", "Configure proxy", ["focus"])
        register("network-proxy-authentication", "checkbox", "Use username and password", ["focus"])
        register("network-proxy-status", "text", "Proxy status", ["focus"])
    }
    function registerTranslatorControls() {
        const panel = control("settings-translator-panel")
        for (const id of Object.keys(semanticDebug.controls)) {
            if (id.startsWith("preferred-")) delete semanticDebug.controls[id]
        }
        if (!panel) return
        const ids = panel.inspection && panel.inspection.controls ? panel.inspection.controls : [
            "translator-default-provider", "translator-auto-translate", "translator-preferred-languages",
            "preferred-add", "translator-providers"]
        for (const id of ids)
            if (control(id)) register(id, "control", id, ["focus"])
        registerFooterControls()
    }
    function registerNotesSettingsControls() {
        if (!control("settings-notes-retention")) return
        const choice = register("settings-notes-retention", "combobox", "Keep deleted notes", ["focus"])
        choice.readValue = function() { return control("settings-notes-retention").displayText }
    }
    function registerStorageSettingsControls() {
        for (const id of ["settings-storage-automatic", "settings-storage-optimize",
                          "settings-storage-diagnostics-refresh", "settings-storage-copy-diagnostics"]) {
            delete semanticDebug.controls[id]
            if (control(id)) register(id, id.indexOf("automatic") >= 0 ? "switch" : "button", id, ["focus"])
        }
        if (control("settings-storage-automatic"))
            semanticDebug.controls["settings-storage-automatic"].readValue = function() {
                const toggle = control("settings-storage-automatic")
                return !!toggle && !!toggle.checked
            }
    }
    Connections {
        target: debug.find("settings-storage-panel", settingsWindow.contentItem)
        function onLoaded() { Qt.callLater(debug.registerStorageSettingsControls) }
        function onItemChanged() {
            for (const id of ["settings-storage-automatic", "settings-storage-optimize",
                              "settings-storage-diagnostics-refresh", "settings-storage-copy-diagnostics"])
                delete semanticDebug.controls[id]
        }
    }
    Connections {
        target: debug.find("settings-notes-panel", settingsWindow.contentItem)
        function onLoaded() { Qt.callLater(debug.registerNotesSettingsControls) }
        function onItemChanged() {
            if (!control("settings-notes-retention")) delete semanticDebug.controls["settings-notes-retention"]
        }
    }
    Connections {
        target: translatorChanges.target ? translatorChanges.target.item : null
        function onInspectionChanged() { Qt.callLater(debug.registerTranslatorControls) }
    }
    Connections {
        id: translatorChanges
        target: debug.find("settings-translator-panel", settingsWindow.contentItem)
        function onLoaded() { Qt.callLater(debug.registerTranslatorControls) }
        function onItemChanged() {
            if (!translatorChanges.target.item) {
                for (const name of Object.keys(semanticDebug.controls))
                    if (name.startsWith("translator-") || name.startsWith("preferred-")) delete semanticDebug.controls[name]
            }
        }
    }
    Connections {
        id: networkChanges
        target: debug.find("settings-network-panel", settingsWindow.contentItem)
        function onLoaded() { Qt.callLater(debug.registerNetworkControls) }
        function onItemChanged() {
            if (!networkChanges.target.item) {
				for (const name of ["network-proxy-mode", "network-proxy-protocol", "network-proxy-host",
				                    "network-proxy-port", "network-proxy-username", "network-proxy-password",
				                    "network-proxy-configure", "network-proxy-authentication", "network-proxy-status"])
					delete semanticDebug.controls[name]
            }
        }
    }
    Connections {
        id: calculatorChanges
        target: debug.find("settings-calculator-panel", settingsWindow.contentItem)
        function onLoaded() { debug.registerCalculatorControls() }
        function onItemChanged() {
            if (!calculatorChanges.target.item) {
                for (const id of ["settings-calculator-interval", "settings-calculator-probe",
                                  "settings-calculator-refresh", "settings-calculator-information-probe"])
                    delete semanticDebug.controls[id]
            }
        }
    }
    function registerShortcutFormControls() {
        for (const suffix of ["name", "url", "description"])
            register("shortcut-form-" + suffix, "textbox", suffix, ["focus", "replace", "select"])
        const group = register("shortcut-form-group", "combobox", "Group", ["focus"])
        group.readValue = function() { return control("shortcut-form-group").displayText }
        const browser = register("shortcut-form-browser", "combobox", "Open with", ["focus"])
        browser.readValue = function() { return control("shortcut-form-browser").displayText }
        register("shortcut-private-guidance", "text", "Private guidance", [])
        register("shortcut-browser-guidance", "text", "Browser guidance", [])
        register("shortcut-form-private", "checkbox", "Private", ["focus"])
    }
    function registerTranslateControls() {
		for (const name of Object.keys(semanticDebug.controls))
			if (name.indexOf("translate-comparison-") === 0) delete semanticDebug.controls[name]
        for (const id of ["translate-source", "translate-result"])
            semanticDebug.registerControl(id, control(id), "textbox", id === "translate-source" ? "Source text" : "Translation",
                ["focus"], null, true, window)
        for (const [id, label] of [["translate-provider", "Provider"], ["translate-source-language", "Source language"],
                ["translate-target-language", "Target language"], ["translate-swap", "Swap Languages"],
                ["translate-copy-source", "Copy Source Text"], ["translate-copy", "Copy Translation"],
                ["translate-clear", "Clear Source Text"], ["translate-compare-recipients", "Comparison providers"],
                ["translate-compare", "Compare"]])
            if (control(id)) register(id, id.endsWith("-language") || id === "translate-provider" || id === "translate-compare-recipients"
                ? "combobox" : "button", label, ["focus"])
		for (const provider of window.translateInfo.selectedRecipients || []) {
			const id = "translate-comparison-remove-" + provider
			if (control(id)) register(id, "button", "Remove comparison provider", ["focus"])
		}
        const items = window.translateInfo.comparison && window.translateInfo.comparison.items || []
        for (const item of items) {
            const prefix = "translate-comparison-" + item.provider
            for (const [suffix, label] of [["copy", "Copy comparison translation"], ["use", "Use comparison translation"], ["retry", "Retry comparison translation"]])
                if (control(prefix + "-" + suffix)) register(prefix + "-" + suffix, "button", label, ["focus"])
        }
    }
    Connections {
        target: debug.find("translate-panel", window.contentItem)
        function onLoaded() { Qt.callLater(debug.registerTranslateControls) }
    }
    Connections {
        target: debug.find("translate-panel", window.contentItem).item
        function onSnapshotInfoChanged() { Qt.callLater(debug.registerTranslateControls) }
    }
    function registerNotesControls() {
        const panel = control("notes-panel")
        const source = control("notes-source")
        if (source) semanticDebug.registerControl("notes-source", source, "textbox", "Note Markdown",
            ["focus", "select"], null, true, window)
        if (control("notes-query")) register("notes-query", "textbox", "Search Notes", ["focus", "replace", "select"])
        if (control("notes-trash-query"))
            register("notes-trash-query", "textbox", "Search recently deleted notes", ["focus", "select"])
        delete semanticDebug.controls["notes-trash-document"]
        const trashDocument = panel && panel.trashMode ? panel.trashPreviewDocument : null
        if (trashDocument) semanticDebug.registerControl("notes-trash-document", trashDocument,
            "textbox", "Deleted note preview", ["focus", "select"], null, true, window)
        for (const [id, label] of [["notes-mode", "Edit or preview"], ["notes-retry", "Retry save"],
                ["notes-load-more", "Load more"]])
            if (control(id)) register(id, "button", label, ["focus"])
        const resultsID = panel && panel.trashMode ? "notes-trash-results" : "notes-results"
        if (control(resultsID)) {
            const results = register(resultsID, "list", panel && panel.trashMode ? "Recently Deleted" : "Notes",
                ["focus", "select"])
            results.select = function(text) {
                const index = Number(text)
                if (!panel || !Number.isInteger(index) || index < 0 || index >= panel.rows.length) return false
                return panel.request(panel.trashMode ? "trash-select" : "select", {id: panel.rows[index].id})
            }
        }
    }
    Connections {
        target: debug.find("notes-panel", window.contentItem)
        function onLoaded() { Qt.callLater(debug.registerNotesControls) }
    }
    Connections {
        target: debug.find("notes-panel", window.contentItem).item
        function onInfoChanged() { Qt.callLater(debug.registerNotesControls) }
        function onTrashModeChanged() { Qt.callLater(debug.registerNotesControls) }
        function onTrashPreviewDocumentChanged() { debug.registerNotesControls() }
    }
    function registerAliasFormControls() {
        register("alias-form-input", "textbox", "Alias", ["focus", "replace", "select"])
    }
    Connections {
        id: browserChanges
        target: debug.find("settings-browser-panel", settingsWindow.contentItem)
        function onLoaded() { debug.registerBrowserControls() }
        function onItemChanged() {
            if (!browserChanges.target.item) delete semanticDebug.controls["settings-default-browser"]
        }
    }
    Connections {
        id: appearanceChanges
        target: debug.find("settings-appearance-panel", settingsWindow.contentItem)
        function onLoaded() { debug.registerScaleControls() }
        function onItemChanged() {
            if (!appearanceChanges.target.item) {
                delete semanticDebug.controls["settings-interface-scale"]
                delete semanticDebug.controls["settings-tray-icon-color"]
                delete semanticDebug.controls["settings-scale-restart"]
                for (const id of ["settings-appearance-mode", "settings-light-theme", "settings-dark-theme",
                                  "settings-improve-contrast", "settings-background-mode", "settings-background-transparency",
                                  "settings-theme-directory-copy", "settings-theme-help", "settings-theme-problems",
                                  "settings-light-theme-export", "settings-dark-theme-export", "settings-theme-choose"])
                    delete semanticDebug.controls[id]
            }
        }
    }

    function registerHostControls() {
        const footer = control("context-footer")
        if (footer) {
            semanticDebug.registerControl("footer-notification", footer.notificationControl,
                "button", "Notification details", [], null, false, controlWindow("footer-notification"))
            semanticDebug.registerControl("context-actions-toggle", footer.actionsControl,
                "button", "Actions", ["focus", "activate"], function() {
                    controlWindow("context-footer").toggleActions()
                }, false, controlWindow("context-footer"))
        }
        if (control("actions-search"))
            register("actions-search", "textbox", "Search actions", ["focus", "replace", "select"])
        const confirmation = control("confirmation-dialog")
        if (!confirmation) return
        semanticDebug.registerControl("confirmation-cancel", confirmation.cancelControl,
            "button", "Cancel confirmation", ["focus"], null, false, controlWindow("confirmation-dialog"))
        semanticDebug.registerControl("confirmation-confirm", confirmation.confirmControl,
            "button", "Confirm action", ["focus"], null, false, controlWindow("confirmation-dialog"))
        Qt.callLater(debug.registerFooterControls)
    }
    Connections {
        target: debug.window
        function onFeedbackHostChanged() { Qt.callLater(debug.registerHostControls) }
        function onDecisionHostChanged() { Qt.callLater(debug.registerHostControls) }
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
    function registerHotkeyRecoveryControls() {
        const panel = control("hotkey-recovery-panel")
        if (!panel) return
        if (control("recovery-query"))
            register("recovery-query", "textbox", "Search shortcuts with registration problems", ["focus", "replace", "select"])
        const list = control("recovery-list")
        if (list) {
            const handle = register("recovery-list", "list", "Shortcuts with registration problems", ["focus", "select"])
            handle.inspect = function() { return panel.inspect().collection }
            handle.select = function(text) {
                if (!/^[0-9]+$/.test(text)) return false
                const index = Number(text)
                return index >= 0 && index < panel.filteredKeys.length && panel.select(panel.filteredKeys[index])
            }
        }
        if (control("recovery-detail"))
            register("recovery-detail", "document", "Selected shortcut problem", ["focus"])
    }
    Connections {
        target: debug.find("hotkey-recovery-panel", window.contentItem)
        function onLoaded() { Qt.callLater(debug.registerHotkeyRecoveryControls) }
    }
    Connections {
        target: debug.find("application-preview-panel", window.contentItem)
        function onLoaded() { Qt.callLater(debug.registerApplicationPreviewControls) }
    }
    function registerShortcutGroupsControls() {
        delete semanticDebug.controls["groups-query"]
        delete semanticDebug.controls["groups-list"]
        const panel = control("shortcut-groups-panel")
        if (!panel) return
        if (control("groups-query"))
            register("groups-query", "textbox", "Search shortcut groups", ["focus", "replace", "select"])
        if (control("groups-list")) {
            const list = register("groups-list", "list", "Shortcut groups", ["focus", "select"])
            list.inspect = function() { return panel.inspect().list }
            list.select = function(text) {
                if (!/^[0-9]+$/.test(text)) return false
                const index = Number(text)
                const rows = panel.visibleRows || []
                if (index < 0 || index >= rows.length) return false
                panel.select(rows[index].id, index)
                return true
            }
        }
    }
    Connections {
        target: debug.window
        function onCurrentScreenChanged() { Qt.callLater(debug.registerShortcutGroupsControls) }
    }
    Connections {
        target: debug.find("shortcut-groups-panel", window.contentItem)
        function onLoaded() { Qt.callLater(debug.registerShortcutGroupsControls) }
        function onItemChanged() { Qt.callLater(debug.registerShortcutGroupsControls) }
    }
    function registerShortcutGroupFormControls() {
        for (const id of ["group-form-name", "group-form-icon", "group-form-root", "group-form-search"])
            delete semanticDebug.controls[id]
        const panel = control("shortcut-group-form-panel")
        if (!panel || !panel.info.active) return
        if (control("group-form-name"))
            register("group-form-name", "textbox", "Name", ["focus", "replace", "select"])
        if (control("group-form-icon")) register("group-form-icon", "button", "Choose group icon", ["focus"])
        if (control("group-form-root")) register("group-form-root", "checkbox", "Show in Root Search", ["focus"])
        if (control("group-form-search")) register("group-form-search", "checkbox", "Include in Search Shortcuts", ["focus"])
    }
    Connections {
        target: debug.window
        function onCurrentScreenChanged() { Qt.callLater(debug.registerShortcutGroupFormControls) }
    }
    Connections {
        target: debug.find("shortcut-group-form-panel", window.contentItem)
        function onLoaded() { Qt.callLater(debug.registerShortcutGroupFormControls) }
        function onItemChanged() { Qt.callLater(debug.registerShortcutGroupFormControls) }
    }
    Component.onCompleted: {
        semanticDebug.window = window
        semanticDebug.windowID = "runix"
        semanticDebug.inspectWindow = function() {
            const results = control("search-results")
            const recovery = control("hotkey-recovery-panel")
            const appearance = control("settings-appearance-panel")
            const network = control("settings-network-panel")
            const translator = control("settings-translator-panel")
			function safeProxySnapshot() {
				if (!network || !network.info) return null
				const value = network.info
				return {revision: value.revision, busy: value.busy,
					config: {mode: value.config.mode, url: value.config.url || ""},
					endpoint: value.endpoint, has_profile: value.has_profile, summary: value.summary,
					auth_available: value.auth_available, has_password: value.has_password,
					warning: value.warning, error_present: !!value.error,
					field_errors: value.field_errors || ({}),
					saved: value.saved, connection_checked: value.connection_checked,
					secret_storage: {mode: value.secret_mode, requested_mode: value.secret_requested_mode,
						pending: !!value.secret_busy, error_present: !!value.secret_error,
						warning: value.secret_warning || ""},
					editor_open: network.inspection.editor_open, dirty: network.inspection.dirty,
					activate: network.inspection.activate}
			}
            const browser = control("settings-browser-panel")
            const translatePanel = control("translate-panel")
            const comparisonOpen = translatePanel && translatePanel.comparisonMode
            return {screen: window.currentScreen.type === "hotkey-recovery" ? "hotkey-recovery"
                        : window.aliasFormOpen ? (window.aliasFormInfo.editing ? "edit-alias" : "assign-alias")
                        : window.shortcutFormOpen ? (window.shortcutFormInfo.editing ? "edit-shortcut" : "create-shortcut")
                        : window.onboarding ? "onboarding"
                        : window.translateOpen ? (comparisonOpen ? "translate-comparison" : "translate")
                        : window.notesOpen ? window.currentScreen.type
                        : window.applicationPreviewOpen ? "application-preview"
                        : window.historyOpen ? "notifications-history"
                        : window.currentScreen.type === "applications-search" ? "applications-search"
                        : window.currentScreen.type === "commands-search" ? "commands-search"
						: window.currentScreen.type === "shortcut-groups" ? "shortcut-groups"
						: window.currentScreen.type === "shortcut-group-form" ? "shortcut-group-form"
                        : window.currentScreen.type === "shortcuts-search" ? "shortcuts-search" : "search",
                    ready: window.shortcutStartupResolved,
                    navigation: {current_id: window.currentScreen.id, current_type: window.currentScreen.type,
                        stack: window.screenStack.map(function(screen) { return {id: screen.id, type: screen.type} })},
                    search_scope: window.searchInfo.scope || "all",
                    search_session_id: window.searchInfo.session_id || "",
                    hotkey_recovery: window.currentScreen.type === "hotkey-recovery" && recovery
                        ? recovery.inspect() : null,
                    search: results ? results.inspect() : null,
                    ranking_reset: window.rankingResetInfo,
                    calculator: window.calculatorInfo,
                    notification_history: control("notifications-history-panel")
                        ? control("notifications-history-panel").inspect() : window.historyInfo,
                    notes: control("notes-panel") ? control("notes-panel").inspect() : null,
                    application_preview: window.applicationPreviewOpen && control("application-preview-panel")
                        ? control("application-preview-panel").inspect() : null,
                    translation: {active: !!window.translateInfo.active, state: window.translateInfo.state,
                        contextKey: window.translateInfo.contextKey, provider: window.translateInfo.provider,
                        sourceMode: window.translateInfo.sourceMode, targetMode: window.translateInfo.targetMode,
                        detectedSource: window.translateInfo.detectedSource, effectiveTarget: window.translateInfo.effectiveTarget,
                        sourceChoice: window.translateInfo.sourceChoice, targetChoice: window.translateInfo.targetChoice,
                        actualSource: window.translateInfo.actualSource, actualTarget: window.translateInfo.actualTarget,
                        canCopy: !!window.translateInfo.canCopy, canSwap: !!window.translateInfo.canSwap,
                        resultStale: !!window.translateInfo.resultStale,
                        comparison: {run: Number(window.translateInfo.comparison && window.translateInfo.comparison.run || 0),
                            items: (window.translateInfo.comparison && window.translateInfo.comparison.items || []).map(function(item) {
                                return {provider: item.provider, state: item.state}
                            })}},
                    translation_view: translatePanel && translatePanel.inspectViewState
                        ? translatePanel.inspectViewState() : null,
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
                        footer_height: control("context-footer").footerHeight,
                        status_height: control("context-footer").statusHeight
                    } : null,
                    alias_form: window.aliasFormInfo,
                    shortcut_form: window.shortcutFormInfo,
					shortcut_groups: control("shortcut-groups-panel")
						? control("shortcut-groups-panel").inspect() : null,
					shortcut_group_form: control("shortcut-group-form-panel")
						? control("shortcut-group-form-panel").inspect() : window.shortcutGroupFormInfo,
                    shortcut_settings: window.shortcutInfo,
                    hotkey_recorder: {recording: !!window.shortcutInfo.recording,
                        label: window.shortcutInfo.recorder_label || "",
                        phase: window.shortcutInfo.recorder_phase || "waiting",
                        title: window.shortcutInfo.recorder_title || "",
                        item_title: window.shortcutInfo.recorder_item_title || "",
                        source_instance: window.shortcutInfo.recorder_source_instance || "",
                        error: window.shortcutInfo.recorder_error || ""},
                    action_context: {surface: window.feedbackHost === settingsWindow
                            ? settingsWindow.page : window.actionSurface,
                        key: Qt.md5((window.feedbackHost === settingsWindow ? settingsWindow : window).actionContextKey),
                        allowed: (window.feedbackHost === settingsWindow ? settingsWindow.inputAllowed : window.actionInputAllowed),
                        modal: window.confirmationActive || (window.feedbackHost === settingsWindow
                            ? settingsWindow.nativePopupActive : window.nativePopupActive),
                        recording: !!window.shortcutInfo.recording,
                        descriptors: (window.feedbackHost === settingsWindow ? settingsWindow.contextActions
                            : window.contextActions).map(function(value) {
                                const descriptor = Object.assign({}, value)
                                delete descriptor.context // Already reported once as action_context.key.
                                return descriptor
                            })},
                    rendering: {frames: frames, frame_swapped: frames > 0, requests: frameRequests,
                                renderer_api: debug.GraphicsInfo.api},
                    launcher: {visible: window.visible, width: window.width, height: window.height,
                              active: window.active},
                    settings_window: {id: "runix-settings-window", title: settingsWindow.title,
                        visible: settingsWindow.visible, active: settingsWindow.active,
                        width: settingsWindow.width, height: settingsWindow.height,
                        page: settingsWindow.page, navigation: settingsWindow.navigation,
                        screens: {current_id: settingsWindow.currentScreen.id,
                            current_type: settingsWindow.currentScreen.type,
                            stack: settingsWindow.screenStack.map(screen => ({id: screen.id, type: screen.type}))},
                        highlighted_anchor: settingsWindow.highlightedAnchor,
                        third_party_licenses: settingsWindow.inspectLicenses(),
                        notes: {retention_days: window.notesInfo.retentionDays,
                            ready: !!window.notesInfo.retentionReady, busy: !!window.notesInfo.retentionBusy,
                            error: window.notesInfo.retentionError || ""},
	                        storage: settingsWindow.page === "storage"
	                            ? settingsWindow.storageInfo : {busy: false},
	                        data_editing_paused: settingsWindow.dataEditingPaused,
	                        data_editors_busy: settingsWindow.dataEditorsBusy,
                        translator: translator && translator.inspect ? translator.inspect() : null,
                        content_language: {
                            info: {committed: settingsWindow.contentLanguageInfo.committed,
                                effective: settingsWindow.contentLanguageInfo.effective,
                                pending: settingsWindow.contentLanguageInfo.pending,
                                restart_required: settingsWindow.contentLanguageInfo.restart_required,
                                invalid: settingsWindow.contentLanguageInfo.invalid,
                                error: settingsWindow.contentLanguageInfo.error,
                                operation_error: settingsWindow.contentLanguageInfo.operation_error},
                            value: control("settings-content-language").displayText,
                            popup: control("settings-content-language").popup.visible,
                            filter: control("settings-content-language").filterText,
                            matches: control("settings-content-language").visibleModelIndices.slice(0, 8).map(index => ({
                                index: index, code: control("settings-content-language").model[index].code,
                                label: control("settings-content-language").model[index].label})),
                            current_index: control("settings-content-language").currentIndex},
                        formatting_locale: {
                            info: {committed: settingsWindow.formattingLocaleInfo.committed,
                                effective: settingsWindow.formattingLocaleInfo.effective,
                                pending: settingsWindow.formattingLocaleInfo.pending,
                                restart_required: settingsWindow.formattingLocaleInfo.restart_required,
                                invalid: settingsWindow.formattingLocaleInfo.invalid,
                                categories: settingsWindow.formattingLocaleInfo.categories,
                                preview: settingsWindow.formattingLocaleInfo.preview,
                                running_preview: settingsWindow.formattingLocaleInfo.running_preview,
                                status: settingsWindow.formattingLocaleInfo.status,
                                error: settingsWindow.formattingLocaleInfo.error,
                                operation_error: settingsWindow.formattingLocaleInfo.operation_error},
                            value: control("settings-formatting-locale").displayText,
                            popup: control("settings-formatting-locale").popup.visible,
                            filter: control("settings-formatting-locale").filterText,
                            matches: control("settings-formatting-locale").visibleModelIndices.slice(0, 8).map(index => ({
                                index: index, code: control("settings-formatting-locale").model[index].code,
                                label: control("settings-formatting-locale").model[index].label})),
                            current_index: control("settings-formatting-locale").currentIndex},
                        geometry: {width: settingsWindow.width, height: settingsWindow.height},
                        rendering: {frames: settingsFrames, frame_swapped: settingsFrames > 0,
                                    requests: settingsFrameRequests},
                        default_browser: browser && browser.browserInfo ? browser.browserInfo : null,
                        appearance: appearance && appearance.inspect ? appearance.inspect() : null,
						proxy: safeProxySnapshot()},
                    calculator_settings: window.calculatorInfo.settings}
        }
        register("search-query", "textbox", "Search applications, shortcuts and commands", ["focus", "replace", "select"])
        register("calculator-card", "button", "Calculator answer", [])
        register("calculator-help", "button", "Calculator help", ["focus"])
        semanticDebug.registerControl("footer-notification", control("context-footer").notificationControl,
                                      "button", "Notification details", [], null, false)
        const results = register("search-results", "list", "Search results", ["focus", "select"])
        // The full result model is already reported as snapshot.search.
        results.select = function(text) {
            if (!/^[0-9]+$/.test(text)) return false
            return control("search-results").select(Number(text))
        }
        registerSearchEmptyAction()
        registerFooterControls()
        registerAliasFormControls()
        registerShortcutFormControls()
        registerTranslateControls()
        registerNotesControls()
        registerHistoryControls()
        registerHotkeyRecoveryControls()
        const confirmation = control("confirmation-dialog")
        semanticDebug.registerControl("confirmation-cancel", confirmation.cancelControl,
                                      "button", "Cancel confirmation", ["focus"], null, false)
        semanticDebug.registerControl("confirmation-confirm", confirmation.confirmControl,
                                      "button", "Confirm action", ["focus"], null, false)
        semanticDebug.registerControl("confirmation-fixture", window.contentItem,
                                      "fixture", "Private confirmation fixture", [], null, false)
        semanticDebug.controls["confirmation-fixture"].handleAction = function(request) {
            if (!["default", "warning", "destructive", "cancel-source", "notify", "notify-settings", "motion"].includes(request.action))
                return semanticDebug.fail("unsupported_action", "Choose a supported confirmation fixture")
            if (request.action === "motion") confirmation.reducedMotion = request.text === "reduced"
            else confirmationFixtures.itemAt(0).send(request.action, request.text === "long")
            return {result: {classification: "semantic", target: request.target, action: request.action}}
        }
        registerShortcutControls()
		Qt.callLater(registerSecretStorageControls)
        const contentLanguage = register("settings-content-language", "combobox", "Content language", ["focus"])
        contentLanguage.readValue = function() { return control("settings-content-language").displayText }
        register("settings-search", "textbox", "Search settings", ["focus", "replace", "select"])
        const settingsResults = register("settings-search-results", "list", "Settings search results", ["focus", "select"])
        settingsResults.inspect = function() { return settingsWindow.inspectSearch() }
        settingsResults.select = function(text) {
            return /^[0-9]+$/.test(text) && settingsWindow.selectSearch(Number(text))
        }
        semanticDebug.registerControl("settings-back", settingsWindow.actionFooter.backControl,
            "button", "Back", ["activate"], function() {
                settingsWindow.requestScreenExit(settingsWindow.currentScreen.id)
            }, false, settingsWindow)
        register("settings-general", "button", "General", ["focus", "activate"], function() {
            control("settings-general").clicked()
        })
        register("settings-appearance", "button", "Appearance", ["focus", "activate"], function() {
            control("settings-appearance").clicked()
        })
        register("settings-calculator", "button", "Calculator", ["focus", "activate"], function() {
            control("settings-calculator").clicked()
        })
        register("settings-translator", "button", "Translator", ["focus", "activate"], function() {
            control("settings-translator").clicked()
        })
        register("settings-notes", "button", "Notes", ["focus", "activate"], function() {
            control("settings-notes").clicked()
        })
        register("settings-about", "button", "About", ["focus", "activate"], function() {
            control("settings-about").clicked()
        })
        register("settings-window-reset", "button", "Reset launcher layout", ["focus", "activate"], function() {
	        control("settings-window-reset").clicked()
	    })
        semanticDebug.registerControl("settings-anchor", settingsWindow.contentItem, "navigation",
                                      "Reveal Settings anchor", ["activate"], null, false, settingsWindow)
        semanticDebug.controls["settings-anchor"].handleAction = function(request) {
            if (request.action !== "activate")
                return semanticDebug.fail("unsupported_action", "This control does not support this action")
            let route
            try { route = JSON.parse(request.text) }
            catch (error) { return semanticDebug.fail("invalid_route", "Provide a Settings page and anchor") }
            if (!route || typeof route.page !== "string" || typeof route.anchor !== "string")
                return semanticDebug.fail("invalid_route", "Provide a Settings page and anchor")
            if (!settingsWindow.requestNavigation({action: "route", route: route}))
                return semanticDebug.fail("unavailable", "Settings navigation is not available")
            return {result: {classification: "semantic", target: request.target, action: request.action}}
        }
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
        registerHostControls()
        Qt.callLater(debug.registerBrowserControls)
        Qt.callLater(debug.registerNetworkControls)
        semanticDebug.controls["render-frame"].handleAction = function(request) {
            if (request.action !== "activate")
                return semanticDebug.fail("unsupported_action", "This control does not support this action")
            if (request.text === "settings") {
                settingsFrameRequests++
                settingsWindow.update()
            } else if (!request.text || request.text === "launcher") {
                frameRequests++
                window.update()
            } else return semanticDebug.fail("invalid_window", "Choose launcher or settings")
            return {result: {classification: "semantic", target: request.target, action: request.action}}
        }
    }
}
