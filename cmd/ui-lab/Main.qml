import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

ApplicationWindow {
    id: window
    color: "transparent"
    property var formItem: null
    property var preferredEdit: runixSettingsEditComponent.createObject(window, {committedValue: ["en", "ru"]})
    property var searchInput: null
    property int renderedFrameRevision: 0
    property string specimenMode: "search"
    property bool detailContext: false
    property var searchItem: null
    property var tableItem: null
    property var detailItem: null
    property var detailSpecimenItem: null
    property var searchInfo: ({})
    property var tableInfo: ({})
    property int modeRevision: 1
    property int leaveSequence: 0
    property var leaveIntent: null
    property var confirmationInfo: ({active: false})
    property var decisionFocus: null
    property var decisionEditor: null
    property var decisionScroll: []
    readonly property var actionsPanel: actionsLoader.item
    readonly property var actionHost: runixActionHostComponent.createObject(contentItem, {host: window})
    readonly property var contextActions: actionHost ? actionHost.actions : []
    readonly property bool confirmationActive: !!confirmationInfo.active
        || !!decisionLoader.item && decisionLoader.item.active
    readonly property bool nativePopupActive: {
        const children = Overlay.overlay ? Overlay.overlay.children : []
        for (const child of children)
            if (child.visible && !(child.children || []).some(item => item.runixTooltipContent)) return true
        return false
    }
    readonly property bool inputComposing: !!activeFocusItem && activeFocusItem.inputMethodComposing === true
        || specimenMode === "form" && !!formItem && formItem.composing
    readonly property bool contextualInputAllowed: visible && !confirmationActive && !nativePopupActive
        && !inputComposing && specimenMode !== "gallery"
    readonly property string actionInteraction: specimenMode === "form" ? "form"
        : specimenMode === "detail" || detailContext ? "detail" : "list"
    readonly property string screenTitle: specimenMode === "form" ? "Form specimen"
        : specimenMode === "table" ? "Table specimen" : specimenMode === "gallery" ? "Control specimens"
            : specimenMode === "detail" ? "Detail specimen"
            : specimenMode === "languages" ? "Preferred languages"
            : detailContext ? "Detail specimen" : "Search specimen"
    readonly property string screenIcon: "runix-icon:" + (specimenMode === "table" ? "table-2"
        : specimenMode === "form" || specimenMode === "detail" || detailContext ? "file-text" : "search")
    readonly property string actionContextKey: JSON.stringify([modeRevision, specimenMode, detailContext,
        specimenMode === "form" && formItem ? formItem.info.revision : 0,
        specimenMode === "detail" ? "detail-specimen" : specimenMode === "table" ? tableInfo
            : [searchInfo.selected_id, searchInfo.generation, searchInfo.applied_generation, searchInfo.loading]])
    readonly property var rawContextActions: {
        if (specimenMode === "gallery" || specimenMode === "languages") return []
        if (specimenMode === "form") return [{id: "submit", semantic: "save", role: "primary", label: "Submit",
            enabled: !!formItem && !formItem.info.busy, busy: !!formItem && !!formItem.info.busy}]
        if (specimenMode === "table") return [{id: "open-table", semantic: "open", role: "primary", label: "Open Record",
            enabled: !!tableInfo.selected_id}]
        if (specimenMode === "detail") return [{id: "copy-detail-source", semantic: "copy",
            label: "Copy Technical Source", enabled: !!detailSpecimenItem}]
        if (detailContext) return [{id: "copy-detail", semantic: "copy", role: "primary", label: "Copy Selection",
            enabled: !!detailItem && detailItem.focusControl.selectedText.length > 0}]
        return [{id: "open-search", semantic: "open", role: "primary", label: "Open Record",
            enabled: !!searchInfo.activation_enabled && !searchInfo.loading}]
    }
    readonly property var searchContext: ({activatePrimary: function(target) {
        if (!window.searchItem || target.id !== window.searchInfo.selected_id
                || target.generation !== window.searchInfo.applied_generation) return false
        window.detailContext = false
        return window.actionHost.invokeRole("primary")
    }})
    function executeContextAction(current, captured) {
        if (current.id === "submit" && formItem) formItem.submit()
        else if (current.id === "open-table" && tableItem) tableItem.activate()
        else if (current.id === "open-search" && searchItem) searchItem.activateCaptured()
        else if (current.id === "copy-detail" && detailItem) detailItem.copyContent()
        else if (current.id === "copy-detail-source" && detailSpecimenItem)
            detailSpecimenItem.copyValue(detailSpecimenItem.source.text)
        else return false
        return true
    }
    function sendDecision(command) {
        const bridge = decisionBridge.itemAt(0)
        if (bridge) bridge.send(command)
    }
    function updateDecisionAvailability() {
        sendDecision({action: "availability", visible: visible, allowed: !nativePopupActive && !inputComposing})
    }
    function cancelLeave() {
        if (!leaveIntent) return
        leaveIntent = null
        sendDecision({action: "cancel-leave"})
    }
    function requestExit(intent) {
        if (confirmationActive || nativePopupActive || inputComposing) return false
        if (actionsPanel && actionsPanel.opened) { actionsPanel.close(); return false }
        if (specimenMode === "languages" && preferredEdit && preferredEdit.pending) return false
        if (specimenMode === "form" && formItem) {
            if (formItem.info.busy) return false
            if (formItem.dirty) {
                const token = ++leaveSequence
                leaveIntent = {token: token, revision: formItem.info.revision, intent: intent}
                decisionFocus = activeFocusItem
                decisionEditor = decisionFocus && decisionFocus.cursorPosition !== undefined ? {
                    cursor: decisionFocus.cursorPosition, start: decisionFocus.selectionStart,
                    end: decisionFocus.selectionEnd} : null
                const scroll = []
                for (let item = decisionFocus ? decisionFocus.parent : null; item; item = item.parent)
                    if (item.contentY !== undefined) scroll.push({item: item, y: item.contentY})
                decisionScroll = scroll
                sendDecision({action: "leave", token: token, source: "lab-form-" + modeRevision,
                    title: "Discard unsaved changes?", message: "Your form changes will not be saved."})
                return false
            }
        }
        finishExit(intent)
        return true
    }
    function finishExit(intent) {
        if (intent === "quit") Qt.quit()
        else if (intent === "hide") requestVisibility("hide")
        else setMode(intent)
    }
    function requestMode(mode) {
        if (mode === specimenMode) return
        requestExit(mode)
    }
    function setMode(mode) {
        if (formItem && specimenMode === "form") formItem.cancel()
        specimenMode = mode
        detailContext = false
        modeRevision++
        const target = mode === "languages" && preferredEditor.editorControl
            ? preferredEditor.editorControl.addControl
            : mode === "form" && formItem ? formItem.initialFocus
            : mode === "table" && tableItem ? tableItem.view
            : mode === "detail" && detailSpecimenLoader.item ? detailSpecimenLoader.item.view.focusControl
            : mode === "gallery" && controlsGallery.item ? controlsGallery.item.firstInput : searchInput
        launcher.query = target
        if (target) target.forceActiveFocus(Qt.TabFocusReason)
    }
    function restoreDecisionFocus() {
        const target = decisionFocus
        if (!visible || confirmationActive || !target || !target.visible || !target.enabled) return
        target.forceActiveFocus(Qt.TabFocusReason)
        if (decisionEditor) {
            if (decisionEditor.cursor === decisionEditor.start) target.select(decisionEditor.end, decisionEditor.start)
            else target.select(decisionEditor.start, decisionEditor.end)
        }
        for (const scroll of decisionScroll) if (scroll.item) scroll.item.contentY = scroll.y
        decisionFocus = null
        decisionEditor = null
        decisionScroll = []
    }
    onNativePopupActiveChanged: updateDecisionAvailability()
    onInputComposingChanged: updateDecisionAvailability()
    Connections {
        target: window
        function onFrameSwapped() { window.renderedFrameRevision++ }
    }
    // Hosts keep native controls as the focus/editing and debug targets.
    component Action: Loader {
        id: host
        property string text: ""
        property bool checkable: false
        property bool checked: false
        property bool destructive: false
        signal clicked()
        sourceComponent: runixButtonComponent
        onLoaded: {
            item.text = Qt.binding(function() { return host.text })
            item.checkable = Qt.binding(function() { return host.checkable })
            item.checked = Qt.binding(function() { return host.checked })
            item.destructive = Qt.binding(function() { return host.destructive })
            item.focusPolicy = Qt.TabFocus
            item.clicked.connect(host.clicked)
        }
    }
    function registerControl(id, control, role, label, actions, activate, secret) {
        semanticDebug.registerControl(id, control instanceof Loader ? control.item : control,
            role, label, actions, activate, secret)
    }
    readonly property var appearanceMode: appearanceModeLoader.item
    readonly property var improveContrast: improveContrastLoader.item
    readonly property var lightTheme: lightThemeLoader.item
    readonly property var darkTheme: darkThemeLoader.item
    readonly property var passwordFixture: passwordFixtureLoader.item
    readonly property var geometry: geometryLoader.item
    palette.window: activeAppearance.surfaces.b0
    palette.windowText: activeAppearance.foregrounds.primary
    palette.text: activeAppearance.foregrounds.primary
    palette.buttonText: activeAppearance.foregrounds.primary
    palette.placeholderText: activeAppearance.foregrounds.placeholder
    palette.base: activeAppearance.surfaces.b1
    palette.button: activeAppearance.surfaces.b0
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
    onVisibleChanged: {
        updateDecisionAvailability()
        if (!visible) {
            cancelLeave()
            if (actionsPanel) actionsPanel.close(false)
            if (formItem) formItem.cancel()
            if (controlsGallery.item) controlsGallery.item.closeChoice()
        }
    }
    visible: !launcherStartHidden
    flags: Qt.Window | Qt.FramelessWindowHint
    title: "runix UI lab"
    onClosing: function(event) { event.accepted = false; requestExit("quit") }
    Component.onCompleted: {
        windowPolicy.attach(window)
        launcher.window = window
        if (typeof semanticDebug !== "undefined") {
            semanticDebug.window = window
            semanticDebug.dismiss = function() { window.requestExit("hide") }
            window.registerControl("quit", quit, "button", "Quit",
                ["focus", "activate", "key"], function() { quit.clicked() }, false)
            window.registerControl("password-fixture", passwordFixture, "password", "Password fixture", [], null, true)
            window.registerControl("disabled-fixture", disabledFixture, "button", "Disabled fixture",
                ["activate"], function() { disabledFixture.clicked() }, false)
            window.registerControl("capture-status", captureStatus, "status", "Capture readiness", ["activate"],
                function() { captureStatus.requestRevision++ }, false)
            semanticDebug.controls["capture-status"].inspect = function() {
                return {frames: window.renderedFrameRevision, frame_swapped: window.renderedFrameRevision > 0,
                    graphics_api: captureStatus.GraphicsInfo.api, resize_status: windowCommandStatus.text,
                    renderer: captureStatus.GraphicsInfo.api === GraphicsInfo.Software ? "software" : "other"}
            }
            window.registerControl("geometry-open", geometryButton, "button", "Open geometry window", ["activate"],
                function() { geometry.open() }, false)
        }
    }
    function requestVisibility(command) {
        if (command === "hide" && formMode.checked && formItem) formItem.cancel()
        visibilityCommand.itemAt(0).request(command)
    }
    Repeater {
        id: visibilityCommand
        model: launcherCommands
        delegate: Item { function request(command) { model.command = command } }
    }
    Connections {
        target: window.contentItem
        Component.onCompleted: {
            window.contentItem.Keys.priority = Keys.AfterItem
            window.contentItem.Keys.shortcutOverride.connect(function(event) {
                if (event.key === Qt.Key_Escape && !window.inputComposing) event.accepted = true
            })
            window.contentItem.Keys.pressed.connect(function(event) {
                if (window.inputComposing) return
                if (window.actionHost && window.actionHost.handleKey(event)) return
                if (event.key !== Qt.Key_Escape || event.modifiers !== Qt.NoModifier) return
                event.accepted = true
                if (event.isAutoRepeat) return
                if (window.actionsPanel && window.actionsPanel.handleEscape(event)) return
                if (controlsGallery.item && controlsGallery.item.closeChoice()) return true
                if (preferredEditor.editorControl && preferredEditor.editorControl.closeChoice()) return true
                if (controlsGallery.item && controlsGallery.item.closeContextActions()) return
                window.requestExit("hide")
            })
        }
    }
    Timer { id: showAgain; interval: 1000; onTriggered: window.requestVisibility("show") }

    ColumnLayout {
        anchors.top: parent.top
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.bottom: contextFooter.top
        anchors.margins: window.specimenMode === "detail" ? 0 : runixControlStyle.contentInset
        spacing: runixControlStyle.spacing
        RowLayout {
            Layout.leftMargin: window.specimenMode === "detail" ? runixControlStyle.contentInset : 0
            Layout.rightMargin: window.specimenMode === "detail" ? runixControlStyle.contentInset : 0
            Label {
                Layout.fillWidth: true
                Layout.minimumWidth: 0
                elide: Text.ElideRight
                text: "Component probes"
                font.pixelSize: 20
                MouseArea { anchors.fill: parent; onPressed: windowPolicy.startMove() }
            }
            Action { id: geometryButton; text: "Window specimen"; onClicked: geometry.open() }
            Action {
                id: quit
                text: "Quit"
                onClicked: window.requestExit("quit")
            }
        }
        ColumnLayout {
            id: appearanceControls
            visible: galleryMode.checked && specimenMode !== "detail"
            function save(key, value) {
                if (activeAppearance.mutationBusy) return
                const next = Object.assign({}, activeAppearance.preferences)
                next[key] = value
                activeAppearance.setPreferences(next)
            }
            GridLayout {
                Layout.fillWidth: true
                columns: width >= runixControlStyle.formLabelWidth + runixControlStyle.formColumnGap
                    + runixControlStyle.formControlMinWidth ? 2 : 1
                columnSpacing: runixControlStyle.formColumnGap
                rowSpacing: runixControlStyle.spacing
                Label {
                    text: "Appearance (dev)"
                    Layout.preferredWidth: parent.columns === 2 ? runixControlStyle.formLabelWidth : -1
                    wrapMode: Text.Wrap
                }
                Loader {
                    id: appearanceModeLoader
                    Layout.fillWidth: true
                    Layout.minimumWidth: 0
                    sourceComponent: runixComboBoxComponent
                    onLoaded: {
                        item.Accessible.name = "Appearance mode"
                        item.model = ["System", "Light", "Dark"]
                        item.currentIndex = Qt.binding(function() {
                            return ["system", "light", "dark"].indexOf(activeAppearance.preferences.mode)
                        })
                        item.activated.connect(function(index) {
                            appearanceControls.save("mode", ["system", "light", "dark"][index])
                        })
                    }
                }
                Label { text: "Light theme" }
                Loader {
                    id: lightThemeLoader
                    Layout.fillWidth: true
                    Layout.minimumWidth: 0
                    sourceComponent: runixComboBoxComponent
                    onLoaded: {
                        item.Accessible.name = "Light theme"
                        item.model = Qt.binding(function() { return activeAppearance.lightThemes })
                        item.textRole = "name"
                        item.currentIndex = Qt.binding(function() {
                            return item.model.findIndex(function(entry) {
                                return entry.id === activeAppearance.preferences.light_id
                            })
                        })
                        item.activated.connect(function(index) {
                            appearanceControls.save("light_id", item.model[index].id)
                        })
                    }
                }
                Label { text: "Dark theme" }
                Loader {
                    id: darkThemeLoader
                    Layout.fillWidth: true
                    Layout.minimumWidth: 0
                    sourceComponent: runixComboBoxComponent
                    onLoaded: {
                        item.Accessible.name = "Dark theme"
                        item.model = Qt.binding(function() { return activeAppearance.darkThemes })
                        item.textRole = "name"
                        item.currentIndex = Qt.binding(function() {
                            return item.model.findIndex(function(entry) {
                                return entry.id === activeAppearance.preferences.dark_id
                            })
                        })
                        item.activated.connect(function(index) {
                            appearanceControls.save("dark_id", item.model[index].id)
                        })
                    }
                }
                Loader {
                    id: improveContrastLoader
                    Layout.columnSpan: parent.columns
                    sourceComponent: runixCheckBoxComponent
                    onLoaded: {
                        item.text = "Improve contrast"
                        item.checked = Qt.binding(function() { return activeAppearance.preferences.improve_contrast })
                        item.clicked.connect(function() { appearanceControls.save("improve_contrast", item.checked) })
                    }
                }
            }
            Label {
                id: appearanceStatus
                Layout.fillWidth: true
                wrapMode: Text.Wrap
                textFormat: Text.PlainText
                color: activeAppearance.foregrounds.secondary
                text: activeAppearance.name + " | System: " + activeAppearance.scheme
                    + (activeAppearance.fallbackReason ? " | " + activeAppearance.fallbackReason : "")
                    + (activeAppearance.error ? " | " + activeAppearance.error : "")
            }
            Loader {
                id: collectionSpecimen
                Layout.fillWidth: true
                Layout.preferredHeight: 112
                sourceComponent: runixCollectionListComponent
                onLoaded: {
                    item.sourceModel = [
                        {key: "with-options", title: "Optional content example", iconSource: "runix-icon:settings",
                            iconTone: "info", markerText: "Unread",
                            badges: [{text: "sample", accessibleText: "Sample badge"}],
                            accessories: [{kind: "text", text: "Example", accessibleText: "Example label"},
                                {kind: "keycaps", text: window.actionHost.binding("primary").hint,
                                    accessibleText: "Current Primary binding; specimen is not interactive"}]},
                        {key: "without-options", title: "No optional content", iconSource: "runix-icon:file"}
                    ]
                    item.rowKeys = ["with-options", "without-options"]
                    item.selectedKey = "with-options"
                    item.selectedIndex = 0
                    item.inputAllowed = false
                    item.mapRow = function(value) { return value.modelData }
                }
            }
            Component.onCompleted: {
                if (typeof semanticDebug === "undefined") return
                window.registerControl("appearance-mode", appearanceMode, "combobox", "Appearance mode",
                    ["focus", "select"], null, false)
                semanticDebug.controls["appearance-mode"].select = function(text) {
                    const index = ["system", "light", "dark"].indexOf(text)
                    if (index < 0) return false
                    appearanceMode.activated(index)
                    return true
                }
                window.registerControl("appearance-contrast", improveContrast, "checkbox", "Improve contrast",
                    ["focus", "activate"], function() { improveContrast.toggle(); improveContrast.clicked() }, false)
                for (const pair of [["appearance-light", lightTheme], ["appearance-dark", darkTheme]]) {
                    const control = pair[1]
                    window.registerControl(pair[0], control, "combobox", pair[0], ["focus", "select"], null, false)
                    semanticDebug.controls[pair[0]].select = function(text) {
                        const index = control.model.findIndex(function(entry) { return entry.id === text })
                        if (index < 0) return false
                        control.currentIndex = index
                        control.activated(index)
                        return true
                    }
                }
                window.registerControl("appearance-status", appearanceStatus, "status", "Active appearance", [], null, false)
                semanticDebug.controls["appearance-status"].inspect = function() {
                    const state = activeAppearance.snapshot
                    return {
                        preferences: state.preferences, active_id: state.active_id, name: state.name,
                        appearance: state.appearance, scheme: state.scheme,
                        fallback_reason: state.fallback_reason, error: state.error,
                        roles: {
                            original: state.roles.original, improve_contrast: state.roles.improve_contrast,
                            surfaces: state.roles.surfaces,
                            foregrounds: state.roles.foregrounds.map(function(role) {
                                return {name: role.name, original: role.original,
                                    effective: role.effective, diagnostic: role.diagnostic}
                            })
                        }
                    }
                }
                if (collectionSpecimen.item) {
                    window.registerControl("collection-specimen", collectionSpecimen.item, "list",
                        "Collection specimen", ["scroll"], null, false)
                    semanticDebug.controls["collection-specimen"].inspect = function() {
                        return collectionSpecimen.item.inspect()
                    }
                }
            }
        }
        GridLayout {
            Layout.fillWidth: true
            columns: width < 560 ? 3 : 6
            Layout.leftMargin: window.specimenMode === "detail" ? runixControlStyle.contentInset : 0
            Layout.rightMargin: window.specimenMode === "detail" ? runixControlStyle.contentInset : 0
            Action {
                id: searchMode
                text: "Search"
                checked: window.specimenMode === "search"
                onClicked: window.requestMode("search")
            }
            Action {
                id: tableMode
                text: "Table"
                checked: window.specimenMode === "table"
                onClicked: window.requestMode("table")
            }
            Action {
                id: formMode
                text: "Form"
                checked: window.specimenMode === "form"
                onClicked: window.requestMode("form")
            }
            Action {
                id: galleryMode
                text: "Controls"
                checked: window.specimenMode === "gallery"
                onClicked: window.requestMode("gallery")
            }
            Action {
                id: detailMode
                text: "Detail"
                checked: window.specimenMode === "detail"
                onClicked: window.requestMode("detail")
            }
            Action {
                id: languageMode
                text: "Languages"
                checked: window.specimenMode === "languages"
                onClicked: window.requestMode("languages")
            }
            Component.onCompleted: {
                if (typeof semanticDebug === "undefined") return
                window.registerControl("search-mode", searchMode, "button", "Search mode", ["activate"], function() { searchMode.clicked() }, false)
                window.registerControl("table-mode", tableMode, "button", "Table mode", ["activate"], function() { tableMode.clicked() }, false)
                window.registerControl("form-mode", formMode, "button", "Form mode", ["activate"], function() { formMode.clicked() }, false)
                window.registerControl("gallery-mode", galleryMode, "button", "Control specimens", ["activate"], function() { galleryMode.clicked() }, false)
                window.registerControl("detail-mode", detailMode, "button", "Detail specimen", ["activate"],
                    function() { detailMode.clicked() }, false)
                window.registerControl("language-mode", languageMode, "button", "Preferred languages", ["activate"],
                    function() { languageMode.clicked() }, false)
            }
        }
        Repeater {
            id: languageOperationsBridge
            property var view: null
            onItemAdded: (index, item) => view = item
            model: galleryPreferredLanguageOps
            delegate: Item {
                readonly property var snapshot: JSON.parse(model.snapshot)
                function apply(action, id, current, index) {
                    model.command = JSON.stringify({action: action, id: id, current: current, index: index})
                }
            }
        }
        Repeater {
            id: languageChoiceBridge
            property var view: null
            onItemAdded: (index, item) => view = item
            model: galleryLanguageChoices
            delegate: Item {
                readonly property var snapshot: JSON.parse(model.snapshot)
                function filter(query) { model.command = JSON.stringify({action: "filter", query: query}) }
                function choose(id, generation) {
                    model.command = JSON.stringify({action: "choose", id: id, generation: generation})
                }
            }
        }
        Loader {
            id: preferredEditor
            property var editorControl: null
            Layout.minimumWidth: 0
            visible: window.specimenMode === "languages"
            active: true
            Layout.fillWidth: true
            Layout.fillHeight: true
            sourceComponent: Component {
                ColumnLayout {
                    id: languageFixture
                    property bool failNextSave: false
                    property var editorControl: null
                    property var failControl: null
                    Label {
                        Layout.fillWidth: true
                        text: "Preferred languages"
                        font.pixelSize: runixControlStyle.headingSize
                        color: runixControlStyle.text
                    }


                    function exposeControls() {
                        if (typeof semanticDebug === "undefined" || !editorControl || !editorControl.addControl) return
                        const editorInstance = editorControl
                        window.registerControl("preferred-list", editorInstance, "list", "Preferred languages",
                            ["inspect"], null, false)
                        semanticDebug.controls["preferred-list"].inspect = () => editorInstance.inspect()
                        window.registerControl("preferred-add", editorInstance.addControl, "button", "Add language",
                            ["focus", "activate"], () => editorInstance.addControl.clicked(), false)
                        if (failControl)
                            window.registerControl("preferred-fail-save", failControl, "checkbox", "Fail next save",
                                ["focus", "activate"], () => failControl.clicked(), false)
                        if (editorInstance.filterControl)
                            window.registerControl("preferred-filter", editorInstance.filterControl, "textbox",
                                "Search preferred languages", ["focus", "replace", "select", "key"], null, false)
                        for (const id of window.preferredEdit.localValue) {
                            for (const action of ["up", "down", "remove"]) {
                                const key = "preferred-" + id + "-" + action
                                const control = editorInstance.findControl(editorInstance, key)
                                if (!control) continue
                                window.registerControl(key, control, "button", action + " language",
                                    ["focus", "activate"], () => control.clicked(), false)
                            }
                        }
                    }
                    Loader {
                        id: orderedEditor
                        Layout.fillWidth: true
                        Layout.minimumWidth: 0
                        Layout.fillHeight: true
                        sourceComponent: runixOrderedLanguageEditorComponent
                        onLoaded: {
                            item.languages = JSON.parse(galleryLanguages)
                            item.editState = window.preferredEdit
                            item.choiceView = Qt.binding(() => languageChoiceBridge.view)
                            item.operationView = Qt.binding(() => languageOperationsBridge.view)
                            languageFixture.editorControl = item
                            preferredEditor.editorControl = item
                            item.pickerOpened.connect(languageFixture.exposeControls)
                            Qt.callLater(languageFixture.exposeControls)
                        }
                    }
                    Label {
                        Layout.fillWidth: true
                        text: "Languages are used in this order when choosing a target language automatically."
                        color: runixControlStyle.secondary
                        wrapMode: Text.Wrap
                    }
                    Label {
                        objectName: "preferred-language-error"
                        Layout.fillWidth: true
                        visible: !!window.preferredEdit.errorText
                        text: window.preferredEdit.errorText
                        textFormat: Text.PlainText
                        color: runixControlStyle.error
                        wrapMode: Text.Wrap
                    }

                    Connections {
                        target: languageFixture.editorControl
                        function onAddControlChanged() { Qt.callLater(languageFixture.exposeControls) }
                    }
                    RowLayout {
                        Loader {
                            sourceComponent: runixButtonComponent
                            onLoaded: {
                                item.text = "Fail next save"
                                item.objectName = "preferred-fail-save"
                                item.checkable = true
                                item.checked = Qt.binding(() => languageFixture.failNextSave)
                                languageFixture.failControl = item
                                item.clicked.connect(() => languageFixture.failNextSave = item.checked)
                                Qt.callLater(languageFixture.exposeControls)
                            }
                        }
                        Label {
                            Layout.fillWidth: true
                            text: "This sample uses an in-memory owner. It does not write app settings."
                            color: runixControlStyle.secondary
                            wrapMode: Text.Wrap
                        }
                    }
                    Timer {
                        id: saveCompletion
                        property var candidate: []
                        property int token: 0
                        interval: 180
                        onTriggered: {
                            const failure = parent.failNextSave
                            parent.failNextSave = false
                            window.preferredEdit.complete(token, candidate,
                                failure ? "The sample save failed. Your previous list was restored." : "")
                        }
                    }
                    Connections {
                        target: window.preferredEdit
                        function onCommitRequested(candidate, token) {
                            saveCompletion.candidate = candidate
                            saveCompletion.token = token
                            saveCompletion.restart()
                        }
                        function onLocalValueChanged() { Qt.callLater(languageFixture.exposeControls) }
                    }
                }
            }
        }
        Loader {
            id: detailSpecimenLoader
            Layout.fillWidth: true
            Layout.fillHeight: true
            visible: window.specimenMode === "detail"
            active: true
            sourceComponent: detailSpecimenComponent
            onLoaded: { detailSpecimenItem = item; registerDetail() }
            onVisibleChanged: registerDetail()
            function registerDetail() {
                if (typeof semanticDebug === "undefined") return
                if (!visible || !item) {
                    for (const id of ["detail-specimen", "detail-identifier", "detail-identifier-copy",
                            "detail-unbroken", "detail-unbroken-copy", "detail-source", "detail-source-copy", "detail-link"])
                        delete semanticDebug.controls[id]
                    return
                }
                window.registerControl("detail-specimen", item.view.focusControl, "detail", "Detail specimen",
                    ["focus", "scroll"], null, false)
                semanticDebug.controls["detail-specimen"].scroll = function(value) {
                    if (value === "top") { item.view.scrollTo(0); return true }
                    if (value === "bottom") {
                        item.view.scrollTo(item.view.scrollView.contentHeight)
                        return true
                    }
                    const y = Number(value)
                    if (!isFinite(y) || y < 0) return false
                    item.view.scrollTo(y)
                    return true
                }
                semanticDebug.controls["detail-specimen"].inspect = function() {
                    return {content_y: item.view.scrollView.contentY,
                        content_height: item.view.scrollView.contentHeight,
                        viewport: item.view.scrollView.height, feedback: item.feedback}
                }
                for (const pair of [["detail-identifier", item.identifier],
                        ["detail-unbroken", item.unbroken], ["detail-source", item.source]]) {
                    const block = pair[1]
                    const editor = block.editor
                    window.registerControl(pair[0], editor, "text", block.label,
                        ["focus", "select"], null, false)
                    semanticDebug.controls[pair[0]].readValue = function() { return "" }
                    semanticDebug.controls[pair[0]].select = function(value) {
                        if (value !== "all") return false
                        editor.selectAll()
                        return true
                    }
                    semanticDebug.controls[pair[0]].inspect = function() {
                        return {text: editor.text, selection_start: editor.selectionStart,
                            selection_end: editor.selectionEnd, cursor_position: editor.cursorPosition,
                            block_x: block.x, block_width: block.width,
                            copy_rail_width: block.reservedCopyWidth,
                            copy_visible: block.copyRevealed,
                            copy_opacity: block.copyRevealed ? 1 : 0}
                    }
                    window.registerControl(pair[0] + "-copy", block.copyControl, "button",
                        block.copyLabel, ["activate"], function() { block.copyControl.clicked() }, false)
                }
                window.registerControl("detail-link", item.linkControl, "link", "Open the specimen reference",
                    ["focus", "activate"], function() { item.linkControl.clicked() }, false)
            }
        }
        Loader {
            id: controlsGallery
            Layout.fillWidth: true
            Layout.fillHeight: true
            visible: galleryMode.checked
            active: true
            sourceComponent: controlsGalleryComponent
            onLoaded: {
                if (galleryMode.checked && item.firstInput) {
                    launcher.query = item.firstInput
                    launcher.query.forceActiveFocus(Qt.TabFocusReason)
                }
            }
        }
        Connections {
            target: window
            function onVisibleChanged() {
                if (!window.visible && controlsGallery.item) controlsGallery.item.clearPassword()
            }
        }
        Repeater {
            model: searchState
            delegate: ColumnLayout {
                id: screen
                Layout.fillWidth: true
                visible: window.specimenMode === "search" || window.specimenMode === "table"
                Layout.fillHeight: true
                readonly property var info: JSON.parse(model.snapshot)
                readonly property var query: queryLoader.item
                onInfoChanged: window.searchInfo = info
                readonly property var iconSize: iconSizeLoader.item
                function submit() { model.command = JSON.stringify({op: "query", text: query.editor.text}) }
                Component.onCompleted: {
                    launcher.query = query.editor
                    window.searchInput = query.editor
                    if (typeof semanticDebug === "undefined") return
                    window.registerControl("query", query.editor, "textbox", "Query",
                        ["focus", "replace", "select", "key"], null, false)
                    window.registerControl("status", status, "status", "Search status", [], null, false)
                    window.registerControl("run-query", runQuery, "button", "Run query",
                        ["focus", "activate", "key"], function() { runQuery.clicked() }, false)
                    window.registerControl("results", results, "list", "Search results",
                        ["focus", "select", "scroll", "activate"], function() { results.item.activate() }, false)
                    semanticDebug.controls.results.inspect = function() { return results.item.inspect() }
                    semanticDebug.controls.results.select = function(text) {
                        if (!/^[0-9]+$/.test(text)) return false
                        return results.item.select(Number(text))
                    }
                    semanticDebug.controls.results.scroll = function(text) {
                        if (!/^[0-9]+$/.test(text)) return false
                        const index = Number(text)
                        if (index >= results.item.view.count) return false
                        results.item.view.positionViewAtIndex(index, ListView.Beginning)
                        return true
                    }
                }
                RowLayout {
                    visible: searchMode.checked
                    Loader {
                        id: queryLoader
                        Layout.fillWidth: true
                        sourceComponent: runixCollectionQueryComponent
                        onLoaded: {
                            item.placeholderText = "Search by title, workspace, category or ID"
                            item.editor.objectName = "lab-search-query-editor"
                            item.editor.focus = true
                            item.queryEdited.connect(screen.submit)
                            item.moveRequested.connect(delta => results.item.move(delta))
                            item.primaryRequested.connect(() => window.actionHost.invokeRole("primary"))
                            item.pageNavigation = true
                            item.pageRequested.connect(delta => results.item.move(delta * 5))
                            item.editor.activeFocusChanged.connect(function() {
                                if (item.editor.activeFocus) window.detailContext = false
                            })
                        }
                    }
                    Action { id: runQuery; text: "Search"; onClicked: screen.submit() }
                }
                RowLayout {
                    visible: searchMode.checked
                    Action {
                        id: iconTheme
                        text: "Switch icon theme"
                        onClicked: model.command = JSON.stringify({op: "icons-theme"})
                    }
                    Action {
                        id: iconRefresh
                        text: "Refresh icons"
                        onClicked: model.command = JSON.stringify({op: "icons-refresh"})
                    }
                    Loader {
                        id: iconSizeLoader
                        sourceComponent: runixComboBoxComponent
                        onLoaded: {
                            item.model = [16, 24, 32, 48]
                            item.currentIndex = 2
                            item.activated.connect(function() {
                                if (results.item) results.item.iconSize = Number(item.currentText)
                            })
                        }
                    }
                    Component.onCompleted: {
                        if (typeof semanticDebug === "undefined") return
                        window.registerControl("icon-theme", iconTheme, "button", "Switch icon theme",
                            ["activate"], function() { iconTheme.clicked() }, false)
                        window.registerControl("icon-refresh", iconRefresh, "button", "Refresh icons",
                            ["activate"], function() { iconRefresh.clicked() }, false)
                        window.registerControl("icon-size", iconSizeLoader.item, "combobox", "Icon size",
                            ["focus", "key"], null, false)
                    }
                }
                Label {
                    visible: searchMode.checked
                    id: status
                    color: runixControlStyle.secondary
                    Layout.fillWidth: true
                    text: screen.info.loading ? "Searching…" : screen.info.count + " results · "
                        + screen.info.latency_ms.toFixed(2) + " ms · Selected ID: " + (screen.info.selected_id || "none")
                    textFormat: Text.PlainText
                    elide: Text.ElideRight
                }
                Repeater {
                    model: tableState
                    delegate: ColumnLayout {
                        id: tableScreen
                        visible: tableMode.checked
                        Layout.fillWidth: true
                        Layout.fillHeight: true
                        readonly property var tableInfo: JSON.parse(model.snapshot)
                        onTableInfoChanged: window.tableInfo = tableInfo
                        RowLayout {
                            Action { id: updateRecord; text: "Update"; enabled: !!tableScreen.tableInfo.selected_id
                                onClicked: model.command = JSON.stringify({op: "update", id: tableScreen.tableInfo.selected_id}) }
                            Action { id: deleteRecord; text: "Delete"; destructive: true; enabled: !!tableScreen.tableInfo.selected_id
                                onClicked: model.command = JSON.stringify({op: "remove", id: tableScreen.tableInfo.selected_id}) }
                            Action { id: emptyFixture; text: "Empty"; onClicked: model.command = JSON.stringify({op: "fixture", index: 0}) }
                            Action { id: singleFixture; text: "Single"; onClicked: model.command = JSON.stringify({op: "fixture", index: 1}) }
                            Action { id: resetFixture; text: "Reset"; onClicked: model.command = JSON.stringify({op: "fixture", index: 10000}) }
                        }
                        Label {
                            Layout.fillWidth: true
                            text: tableScreen.tableInfo.count + " records · Selected ID: "
                                + (tableScreen.tableInfo.selected_id || "none") + " · Activated ID: "
                                + (tableScreen.tableInfo.activated_id || "none")
                            elide: Text.ElideRight
                        }
                        Loader {
                            id: tableViewLoader
                            Layout.fillWidth: true
                            Layout.fillHeight: true
                            sourceComponent: tableViewComponent
                            onLoaded: { item.state = model; item.actionHost = window.actionHost; window.tableItem = item }
                        }
                        Connections {
                            target: tableMode
                            function onCheckedChanged() {
                                if (tableMode.checked && tableViewLoader.item)
                                    launcher.query = tableViewLoader.item.view
                                else if (!formMode.checked)
                                    launcher.query = query
                            }
                        }
                        Component.onCompleted: {
                            if (typeof semanticDebug === "undefined") return
                            window.registerControl("table", tableViewLoader, "table", "Records",
                                ["focus", "select", "scroll", "activate"],
                                function() { tableViewLoader.item.activate() }, false)
                            semanticDebug.controls.table.inspect = function() {
                                const result = tableViewLoader.item.inspect()
                                result.hovered_row = tableViewLoader.item.hoveredRow
                                result.pressed_row = tableViewLoader.item.pressedRow
                                return result
                            }
                            semanticDebug.controls.table.select = function(text) {
                                if (!/^[0-9]+$/.test(text)) return false
                                return tableViewLoader.item.select(Number(text))
                            }
                            semanticDebug.controls.table.scroll = function(text) {
                                if (!/^[0-9]+$/.test(text)) return false
                                const index = Number(text)
                                if (index >= tableViewLoader.item.view.rows) return false
                                tableViewLoader.item.view.positionViewAtRow(index, TableView.Beginning)
                                return true
                            }
                            window.registerControl("table-update", updateRecord, "button", "Update record",
                                ["activate"], function() { updateRecord.clicked() }, false)
                            window.registerControl("table-delete", deleteRecord, "button", "Delete record",
                                ["activate"], function() { deleteRecord.clicked() }, false)
                            window.registerControl("table-empty", emptyFixture, "button", "Empty table fixture",
                                ["activate"], function() { emptyFixture.clicked() }, false)
                            window.registerControl("table-single", singleFixture, "button", "Single table fixture",
                                ["activate"], function() { singleFixture.clicked() }, false)
                            window.registerControl("table-reset", resetFixture, "button", "Reset table fixture",
                                ["activate"], function() { resetFixture.clicked() }, false)
                            semanticDebug.controls.table.activate = function() { tableViewLoader.item.activate() }
                        }
                    }
                }
                SplitView {
                    visible: searchMode.checked
                    Layout.fillWidth: true
                    Layout.fillHeight: true
                    Layout.minimumHeight: 54
                    orientation: Qt.Horizontal
                    handle: Rectangle {
                        implicitWidth: 6
                        color: SplitHandle.pressed ? runixControlStyle.press
                            : SplitHandle.hovered ? runixControlStyle.hover : runixControlStyle.separator
                    }
                    Loader {
                        id: results
                        SplitView.preferredWidth: 380
                        SplitView.minimumWidth: 180
                        SplitView.fillHeight: true
                        sourceComponent: resultListComponent
                        onLoaded: {
                            item.state = model
                            item.keyRouter = function(event, editor) {
                                return screen.query ? screen.query.routeKey(event, editor) : false
                            }
                            item.activationHost = window
                            item.onPointerSelection = function() { window.detailContext = false }
                            item.activeFocusChanged.connect(function() { if (item.activeFocus) window.detailContext = false })
                            window.searchItem = item
                        }
                    }
                    Repeater {
                        model: detailState
                        delegate: Loader {
                            SplitView.fillWidth: true
                            SplitView.minimumWidth: 180
                            SplitView.fillHeight: true
                            sourceComponent: detailPanelComponent
                            onLoaded: {
                                item.state = model
                                item.semanticDebug = typeof semanticDebug !== "undefined" ? semanticDebug : null
                                item.contentID = Qt.binding(function() { return screen.info.selected_id })
                                window.detailItem = item
                                item.focusControl.activeFocusChanged.connect(function() {
                                    if (item.focusControl.activeFocus) window.detailContext = true
                                })
                            }
                        }
                    }
                }
                Label {
                    visible: searchMode.checked
                    Layout.fillWidth: true
                    text: "Activated ID: " + (screen.info.activated_id || "none")
                    textFormat: Text.PlainText
                }
            }
        }
        Repeater {
            model: formState
            delegate: Loader {
                id: formLoader
                visible: formMode.checked
                Layout.fillWidth: true
                Layout.fillHeight: true
                sourceComponent: formViewComponent
                onLoaded: {
                    item.state = model
                    window.formItem = item
                }
                Connections {
                    target: formLoader.item
                    function onSubmitSucceeded() {
                        if (window.specimenMode === "form") {
                            window.formItem.discardDraft()
                            window.setMode("search")
                        }
                    }
                    function onInfoChanged() {
                        if (window.leaveIntent && window.formItem.info.revision !== window.leaveIntent.revision)
                            window.cancelLeave()
                    }
                }
            }
        }
        RowLayout {
            Layout.alignment: Qt.AlignRight
            Layout.rightMargin: window.specimenMode === "detail" ? runixControlStyle.contentInset : 0
            Label {
                id: captureStatus
                property int requestRevision: 0
                color: runixControlStyle.secondary
                text: "Capture request " + requestRevision + " · Resize"
            }
            Loader {
                Layout.preferredWidth: 16
                Layout.preferredHeight: 16
                sourceComponent: runixIconComponent
                onLoaded: {
                    item.name = "move-diagonal-2"
                    item.color = Qt.binding(function() { return runixControlStyle.secondary })
                }
            }
            MouseArea { anchors.fill: parent; onPressed: windowPolicy.startResize() }
        }
    }
    Loader {
        id: contextFooter
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.bottom: parent.bottom
        height: item ? item.implicitHeight : 0
        sourceComponent: runixActionFooterComponent
        onLoaded: {
            item.actions = Qt.binding(() => window.contextActions)
            item.actionHost = window.actionHost
            item.contextLabel = Qt.binding(() => window.screenTitle)
            item.contextIcon = Qt.binding(() => window.screenIcon)
            item.screenIdentity = Qt.binding(() => window.modeRevision)
            item.backAvailable = Qt.binding(() => window.specimenMode !== "search" || window.detailContext)
            item.cancelExit = Qt.binding(() => window.specimenMode === "form")
            item.backAllowed = Qt.binding(() => window.contextualInputAllowed
                && !(window.specimenMode === "form" && window.formItem && window.formItem.info.busy))
            item.allowed = Qt.binding(() => window.contextualInputAllowed)
            item.toggleAllowed = Qt.binding(() => window.contextualInputAllowed)
            item.backRequested.connect(function(instance) {
                if (instance === window.modeRevision) window.requestExit("hide")
            })
            item.toggleRequested.connect(() => window.actionHost.toggleActions())
            if (typeof semanticDebug !== "undefined") {
                window.registerControl("context-primary-action", item.primaryControl, "button", "Primary action", [], null, false)
                window.registerControl("context-actions-toggle", item.actionsControl, "button", "Actions", [], null, false)
                window.registerControl("screen-back", item.backControl, "button", "Back", [], null, false)
                semanticDebug.controls["context-actions-toggle"].inspect = function() {
                    return {panel: window.actionsPanel ? window.actionsPanel.inspect() : null,
                        mode: window.specimenMode, context: window.actionContextKey}
                }
            }
        }
    }
    Loader {
        parent: contextFooter.item ? contextFooter.item.statusControl : window.contentItem
        anchors.fill: parent
        visible: window.specimenMode === "detail" && !!window.detailSpecimenItem
            && window.detailSpecimenItem.feedback.length > 0
        sourceComponent: runixDetailStatusComponent
        onLoaded: {
            item.text = Qt.binding(() => window.detailSpecimenItem ? window.detailSpecimenItem.feedback : "")
            item.kind = "blue"
        }
    }
    Loader {
        id: actionsLoader
        anchors.fill: parent
        sourceComponent: runixActionPanelComponent
        onLoaded: {
            item.host = window.actionHost
            item.actions = Qt.binding(() => window.contextActions)
            item.contextKey = Qt.binding(() => window.actionContextKey)
            item.allowed = Qt.binding(() => window.contextualInputAllowed)
            item.fallbackFocus = Qt.binding(() => launcher.query)
            item.bottomInset = Qt.binding(() => contextFooter.height)
        }
    }
    Repeater {
        id: decisionBridge
        model: labConfirmationState
        delegate: Item {
            readonly property var info: JSON.parse(model.snapshot)
            function send(command) { model.command = JSON.stringify(command) }
            Component.onCompleted: window.updateDecisionAvailability()
            onInfoChanged: {
                window.confirmationInfo = info
                if (decisionLoader.item) {
                    if (info.active && decisionLoader.item.requestId !== Number(info.id)) decisionLoader.item.present(info)
                    else if (!info.active) decisionLoader.item.dismiss()
                }
                const intent = window.leaveIntent
                if (intent && info.leave_token === intent.token) {
                    window.leaveIntent = null
                    if (info.leave_confirmed && window.formItem
                            && window.formItem.info.revision === intent.revision && !window.formItem.info.busy) {
                        window.formItem.discardDraft()
                        window.finishExit(intent.intent)
                    }
                }
            }
        }
    }
    Loader {
        id: decisionLoader
        anchors.fill: parent
        sourceComponent: runixConfirmationDialogComponent
        onLoaded: {
            item.hostWindow = window
            item.decided.connect(function(id, outcome) { window.sendDecision({action: "resolve", id: id, outcome: outcome}) })
            item.closed.connect(function() { Qt.callLater(window.restoreDecisionFocus) })
            if (typeof semanticDebug !== "undefined") {
                window.registerControl("confirmation-cancel", item.cancelControl, "button", "Cancel", [], null, false)
                window.registerControl("confirmation-confirm", item.confirmControl, "button", "Discard changes", [], null, false)
            }
        }
    }
    Loader {
        id: geometryLoader
        sourceComponent: runixPopupComponent
        onLoaded: {
            item.parent = window.contentItem
            item.anchors.centerIn = window.contentItem
            item.width = Qt.binding(function() { return Math.min(440, window.width - 32) })
            item.height = Qt.binding(function() { return Math.min(420, window.height - 32) })
            item.modalScrim = true
            geometryContent.parent = item.contentItem
            if (typeof semanticDebug !== "undefined") {
                window.registerControl("geometry-popup", geometryContent, "popup", "Geometry window", [], null, false)
                semanticDebug.controls["geometry-popup"].inspect = function() {
                    return {opened: item.opened, requested: windowPolicy.requestedSize,
                        constrained: windowPolicy.constrainedSize, observed: {width: window.width, height: window.height},
                        scale: windowPolicy.scale, output: window.Screen.name}
                }
            }
        }
    }
    ScrollView {
            id: geometryContent
            visible: geometry && geometry.opened
            anchors.fill: parent
            ScrollBar.vertical: runixScrollBarComponent.createObject(null, {policy: ScrollBar.AsNeeded})
            ScrollBar.horizontal: runixScrollBarComponent.createObject(null, {policy: ScrollBar.AsNeeded})
            contentWidth: availableWidth
            contentHeight: geometryLayout.implicitHeight + 8
            ColumnLayout {
                id: geometryLayout
                x: 4
                y: 4
                width: Math.max(0, geometryContent.availableWidth - 8)
                Label {
                    Layout.fillWidth: true
                    text: "Requested: " + windowPolicy.requestedSize.width + " × " + windowPolicy.requestedSize.height
                        + "\nConstrained: " + windowPolicy.constrainedSize.width + " × " + windowPolicy.constrainedSize.height
                        + "\nObserved: " + window.width + " × " + window.height
                        + "\nQt screen DPR: " + windowPolicy.scale + " | Output: " + window.Screen.name
                        + "\nLimits: " + window.minimumWidth + " × " + window.minimumHeight
                        + " — " + window.maximumWidth + " × " + window.maximumHeight
                        + "\nAvailable: " + windowPolicy.availableWidth + " × " + windowPolicy.availableHeight
                        + "\nMove: " + windowPolicy.moveResult + "\nResize: " + windowPolicy.resizeResult
                    wrapMode: Text.Wrap
                }
                Label {
                    id: windowCommandStatus
                    Layout.fillWidth: true
                    wrapMode: Text.Wrap
                    textFormat: Text.PlainText
                }
                RowLayout {
                    Action { text: "Compact"; onClicked: windowPolicy.expanded = false }
                    Action { text: "Expanded"; onClicked: windowPolicy.expanded = true }
                }
                Action {
                    text: "Hide for 1 second"
                    onClicked: { geometry.close(); window.requestVisibility("hide"); showAgain.start() }
                }
                Loader {
                    id: passwordFixtureLoader
                    Layout.fillWidth: true
                    visible: typeof semanticDebug !== "undefined"
                    sourceComponent: runixTextFieldComponent
                    onLoaded: {
                        item.placeholderText = "Password fixture"
                        item.text = "SEMANTIC_PASSWORD_SECRET"
                        item.echoMode = TextInput.Password
                    }
                }
                Action {
                    id: disabledFixture
                    text: "Disabled action fixture"
                    enabled: false
                    visible: typeof semanticDebug !== "undefined"
                }
                Action { text: "Close"; onClicked: geometry.close() }
            }
    }
    Repeater {
        model: windowCommands
        delegate: Label {
            visible: false
            text: model.status
            onTextChanged: function() { windowCommandStatus.text = model.status }
            Connections {
                target: windowPolicy
                function onConstrainedSizeChanged() {
                    if (windowPolicy.attached && window.visible) model.request = windowPolicy.constrainedSize
                }
                function onAttachedChanged() {
                    if (windowPolicy.attached && window.visible) model.request = windowPolicy.constrainedSize
                }
            }
            Connections {
                target: window
                function onVisibleChanged() {
                    if (windowPolicy.attached && window.visible) model.request = windowPolicy.constrainedSize
                }
                function onDevicePixelRatioChanged() {
                    if (windowPolicy.attached && window.visible) model.request = windowPolicy.constrainedSize
                }
            }
        }
    }
}
