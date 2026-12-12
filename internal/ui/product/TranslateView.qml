import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

Item {
    id: root
    component TranslateButton: Loader {
        id: control
        property string label: ""
        property string accessibleLabel: ""
        property string helpText: ""
        property string iconName: ""
        property bool iconOnly: false
        property bool available: true
        property bool destructive: false
        property var focusScroll: null
        signal activated()
        sourceComponent: runixButtonComponent
        Loader {
            active: !!control.item && !!control.helpText
            sourceComponent: runixToolTipComponent
            onLoaded: {
                item.parent = control.item
                item.text = Qt.binding(() => control.helpText)
                item.visible = Qt.binding(() => !!control.item && control.item.hovered)
            }
        }
        onLoaded: {
            item.objectName = control.objectName
            item.text = Qt.binding(() => control.label)
            item.iconName = Qt.binding(() => control.iconName)
            item.iconOnly = Qt.binding(() => control.iconOnly)
            item.enabled = Qt.binding(() => control.available)
            item.destructive = Qt.binding(() => control.destructive)
            item.Accessible.name = Qt.binding(() => control.accessibleLabel || control.label)
            if (control.helpText) item.Accessible.description = Qt.binding(() => control.helpText)
            item.focusPolicy = Qt.TabFocus
            item.clicked.connect(control.activated)
            item.activeFocusChanged.connect(function() {
                if (item.activeFocus && control.focusScroll)
                    root.reveal(item, item, control.focusScroll)
            })
        }
    }
    property var owner: null
    readonly property bool comparisonMode: !!owner && !!owner.currentScreen
        && owner.currentScreen.type === "translate-comparison"
    property int comparisonRequestedRun: 0
    property var snapshotInfo: ({active: false, contextKey: "", source: "", result: "", actions: []})
    readonly property var info: snapshotInfo
    readonly property bool popupOpen: !!providerPickerLoader.item && providerPickerLoader.item.opened
        || !!sourcePickerLoader.item && sourcePickerLoader.item.opened
        || !!comparisonPickerLoader.item && comparisonPickerLoader.item.opened
        || !!targetPickerLoader.item && targetPickerLoader.item.opened
    readonly property var semantics: ({primary: "play", copy: "copy", "copy-source": "copy", "paste-source": "paste",
        "change-provider": "configure", "change-source": "language", "change-target": "language",
        swap: "swap", clear: "clear", compare: "compare", "default-provider": "check", "open-settings": "configure"})
    readonly property var actions: (info.actions || []).map(function(value) {
        const configuration = ["change-provider", "default-provider", "open-settings"].includes(value.id)
        return {id: value.id, label: value.label, enabled: !!value.enabled, busy: !!value.busy,
            semantic: semantics[value.id], group: configuration ? "Configuration" : value.id === "clear" ? "Maintenance" : "",
            shortcut: value.shortcut || "", context: root.contextKey,
            role: !comparisonMode && value.id === "primary" ? "primary" : "", contextKey: root.contextKey}
    })
    readonly property string contextKey: String(info.contextKey || "")
    readonly property Item focusControl: comparisonMode ? comparisonScroll : sourceEditor.item
    readonly property bool sourceCopyFeedbackVisible: sourceCopyTimer.running
    readonly property bool translationCopyFeedbackVisible: translationCopyTimer.running
    property bool applyingSnapshot: false
    property string observedSource: ""
    property string observedEffect: ""
    property bool hasSnapshot: false


    Timer { id: sourceCopyTimer; interval: 1200 }
    Timer { id: translationCopyTimer; interval: 1200 }

    Connections {
        target: root.owner
        function onCurrentScreenChanged() {
            sourceCopyTimer.stop()
            translationCopyTimer.stop()
        }
    }

    Repeater {
        id: stateBridge
        model: translationState
        delegate: Item {
            readonly property var snapshot: JSON.parse(model.snapshot)
            onSnapshotChanged: root.updateSnapshot(snapshot)
            Component.onCompleted: root.updateSnapshot(snapshot)
            function send(action, values) {
                model.command = JSON.stringify(Object.assign({action: action, contextKey: root.contextKey}, values || ({})))
                return true
            }
        }
    }

    function isCurrentTranslate(instanceID) {
        return !!owner && owner.visible && owner.currentScreen
            && owner.currentScreen.type === "translate" && !(owner.settingsWindow && owner.settingsWindow.active)
            && (instanceID === undefined || owner.currentScreen.id === instanceID)
    }
    function updateSnapshot(value) {
        const nextSource = String(value.source || "")
        const previousActive = !!info.active
        const previousRun = Number(info.comparison && info.comparison.run || 0)
        const sourceChanged = nextSource !== observedSource
        const contextChanged = String(value.contextKey || "") !== String(info.contextKey || "")
        const initialSnapshot = !hasSnapshot
        hasSnapshot = true
        const run = Number(value.comparison && value.comparison.run || 0)
        if (!value.active || !previousActive || run === 0) {
            comparisonRequestedRun = 0
        }
        applyingSnapshot = true
        snapshotInfo = value
        if (sourceChanged && sourceEditor.item && sourceEditor.item.text !== nextSource) {
            const editor = sourceEditor.item
            const cursor = editor.cursorPosition
            const start = editor.selectionStart
            const end = editor.selectionEnd
            editor.text = nextSource
            if (start !== end) editor.select(start, end)
            else editor.cursorPosition = Math.min(cursor, nextSource.length)
        }
        observedSource = nextSource
        if (resultEditor.item && resultEditor.item.text !== String(value.result || ""))
            resultEditor.item.text = String(value.result || "")
        applyingSnapshot = false
        if (run === 0 && previousRun > 0 && comparisonMode && owner.screenStack.length > 1) {
            const screen = owner.screenStack[owner.screenStack.length - 1]
            if (screen.domainInstance === previousRun) owner.popScreen(screen.id)
        }
        if (run > 0 && previousRun !== run && isCurrentTranslate()
                && comparisonRequestedRun !== run && owner.openTranslationComparison) {
            comparisonRequestedRun = run
            owner.openTranslationComparison(run)
        }
        if (value.active && !previousActive) {
            const instanceID = owner && owner.currentScreen ? owner.currentScreen.id : ""
            Qt.callLater(function() {
                if (root.isCurrentTranslate(instanceID)) root.focusSource()
            })
        }
        const sequence = String(value.effectSequence || "")
        const effectContext = String(value.effectContextKey || "")
        const isNewEffect = !initialSnapshot && sequence !== observedEffect
        observedEffect = sequence
        if (contextChanged || !value.active) {
            sourceCopyTimer.stop()
            translationCopyTimer.stop()
        }
        if (!isNewEffect || !value.active || !value.effect || effectContext !== root.contextKey) return
        const instanceID = owner && owner.currentScreen ? owner.currentScreen.id : ""
        if (!isCurrentTranslate(instanceID)) return
        switch (value.effect) {
        case "copy-source-ok": sourceCopyTimer.restart(); break
        case "copy-ok": translationCopyTimer.restart(); break
        case "copy-source-failed": sourceCopyTimer.stop(); break
        case "copy-failed": translationCopyTimer.stop(); break
        default:
            Qt.callLater(function() {
                if (root.isCurrentTranslate(instanceID) && root.info.active
                        && root.contextKey === effectContext && root.observedEffect === sequence)
                    root.applyEffect(value.effect)
            })
        }
    }
    function captureViewState() {
        const source = sourceEditor.item
        return {sourceSelectionStart: source ? source.selectionStart : 0,
            sourceSelectionEnd: source ? source.selectionEnd : 0,
            sourceScrollY: sourceScroll.contentItem ? sourceScroll.contentItem.contentY : 0,
            resultScrollY: resultScroll.contentItem ? resultScroll.contentItem.contentY : 0,
            pageScrollY: page.contentItem ? page.contentItem.contentY : 0,
            focus: source && source.activeFocus ? "source" : resultEditor.item && resultEditor.item.activeFocus ? "result" : "",
            sourceCursor: source ? source.cursorPosition : 0,
            resultCursor: resultEditor.item ? resultEditor.item.cursorPosition : 0,
            resultSelectionStart: resultEditor.item ? resultEditor.item.selectionStart : 0,
            resultSelectionEnd: resultEditor.item ? resultEditor.item.selectionEnd : 0}
    }
    function restoreViewState(state) {
        if (!state || !sourceEditor.item) return
        const instanceID = owner && owner.currentScreen ? owner.currentScreen.id : ""
        Qt.callLater(function() {
            if (!root.isCurrentTranslate(instanceID) || root.comparisonMode || !sourceEditor.item) return
            const editor = sourceEditor.item
            const length = editor.length
            const start = Math.max(0, Math.min(Number(state.sourceSelectionStart) || 0, length))
            const end = Math.max(0, Math.min(Number(state.sourceSelectionEnd) || 0, length))
            const cursor = Math.max(0, Math.min(Number(state.sourceCursor) || 0, length))
            if (start !== end) editor.select(cursor === start ? end : start, cursor === start ? start : end)
            else editor.cursorPosition = cursor
            if (sourceScroll.contentItem) sourceScroll.contentItem.contentY = state.sourceScrollY || 0
            if (resultScroll.contentItem) resultScroll.contentItem.contentY = state.resultScrollY || 0
            if (page.contentItem) page.contentItem.contentY = state.pageScrollY || 0
            const result = resultEditor.item
            if (result && state.focus === "result") {
                const resultLength = result.length
                const resultStart = Math.max(0, Math.min(Number(state.resultSelectionStart) || 0, resultLength))
                const resultEnd = Math.max(0, Math.min(Number(state.resultSelectionEnd) || 0, resultLength))
                const resultCursor = Math.max(0, Math.min(Number(state.resultCursor) || 0, resultLength))
                if (resultStart !== resultEnd)
                    result.select(resultCursor === resultStart ? resultEnd : resultStart,
                        resultCursor === resultStart ? resultStart : resultEnd)
                else result.cursorPosition = resultCursor
            }
            if (state.focus === "source") editor.forceActiveFocus(Qt.OtherFocusReason)
            else if (result && state.focus === "result") result.forceActiveFocus(Qt.OtherFocusReason)
        })
    }
    function inspectViewState() {
        const state = captureViewState()
        return {sourceCursor: state.sourceCursor, sourceSelectionStart: state.sourceSelectionStart,
            sourceSelectionEnd: state.sourceSelectionEnd, sourceScrollY: state.sourceScrollY,
            resultScrollY: state.resultScrollY, pageScrollY: state.pageScrollY,
            activePicker: inspect()}
    }
    function actionEnabled(id) {
        const values = info.actions || []
        const action = values.find(function(value) { return value.id === id })
        return !!action && !!action.enabled && !action.busy
    }
    function applyEffect(effect) {
        if (effect === "paste-source" && sourceEditor.item) {
            focusSource()
            sourceEditor.item.paste()
        } else if (effect === "change-provider") openChoice(providerPickerLoader.item)
        else if (effect === "change-source") openChoice(sourcePickerLoader.item)
        else if (effect === "change-target") openChoice(targetPickerLoader.item)
        else if (effect === "open-settings" && owner.requestSettingsRoute)
            owner.requestSettingsRoute("translator#translator-default-provider")
    }

    function request(action, values, capturedKey) {
        if (!owner || !stateBridge.itemAt(0)) return false
        if (action === "open" || action === "end")
            return stateBridge.itemAt(0).send(action, values || {})
        if (!owner.contextualInputAllowed || !info.active) return false
        if (action === "compare") {
            if (!actionEnabled(action) || capturedKey !== undefined && capturedKey !== contextKey) return false
            if (!(info.selectedRecipients || []).length) return openChoice(comparisonPickerLoader.item)
            values = {recipients: info.selectedRecipients}
        }
        const sent = stateBridge.itemAt(0).send(action,
            Object.assign({}, values || {}, {contextKey: capturedKey === undefined ? root.contextKey : capturedKey}))
        return sent
    }
    function sendEdit() {
        const editor = sourceEditor.item
        if (applyingSnapshot || !info.active || !owner || !owner.contextualInputAllowed
                || !editor || !stateBridge.itemAt(0)) return
        stateBridge.itemAt(0).send("edit", {text: editor.text, preedit: editor.inputMethodComposing})
    }
    function focusSource() {
        if (!isCurrentTranslate() || popupOpen || !sourceEditor.item) return
        sourceEditor.item.forceActiveFocus(Qt.OtherFocusReason)
    }
    function reveal(control, viewport, scroller) {
        scroller = scroller || page
        Qt.callLater(function() {
            if (!control || !control.activeFocus || !scroller.contentItem) return
            ensureVisible(viewport, scroller.contentItem)
        })
    }
    function ensureVisible(viewport, view) {
        const point = viewport.mapToItem(view.contentItem, 0, 0)
        let y = view.contentY
        if (point.y < y) y = point.y
        else if (point.y + viewport.height > y + view.height)
            y = point.y + viewport.height - view.height
        view.contentY = Math.max(0, Math.min(y, view.contentHeight - view.height))
    }
    function revealCursor(editor, scroll) {
        Qt.callLater(function() {
            if (!editor || !editor.activeFocus || !scroll.contentItem) return
            const view = scroll.contentItem
            const cursor = editor.cursorRectangle
            const point = editor.mapToItem(view.contentItem, cursor.x, cursor.y)
            let y = view.contentY
            if (point.y < y) y = point.y
            else if (point.y + cursor.height > y + view.height)
                y = point.y + cursor.height - view.height
            view.contentY = Math.max(0, Math.min(y, view.contentHeight - view.height))
        })
    }
    function openChoice(choice) {
        if (!owner || !owner.actionInputAllowed || !info.active) return false
        if (owner.closeActions) owner.closeActions()
        if (!choice || !choice.enabled) return false
        if (choice !== comparisonPickerLoader.item) ensureVisible(choice, page.contentItem)
        return choice.open()
    }
    function inspect() {
        const pickers = [providerPickerLoader.item, sourcePickerLoader.item,
            targetPickerLoader.item, comparisonPickerLoader.item]
        for (const picker of pickers) {
            if (picker && picker.opened && picker.inspect) return picker.inspect()
        }
        return null
    }
    function pickerAllowed(ownPopup) {
        return !!owner && owner.visible && !owner.modalActive && !owner.confirmationActive
            && !(owner.shortcutInfo && owner.shortcutInfo.recording) && !owner.notificationFocused
            && (ownPopup || !owner.nativePopupActive)
            && !(owner.settingsWindow && owner.settingsWindow.nativePopupActive)
    }
    function choiceName(snapshot, id, fallback) {
        const rows = snapshot && snapshot.rows ? snapshot.rows : []
        const row = rows.find(function(item) { return item.id === id })
        return row ? row.name : (root.info.languageNames && root.info.languageNames[id]) || id || fallback
    }
    function choiceSnapshot(bridge) {
        const row = bridge ? bridge.itemAt(0) : null
        return row ? row.snapshot : ({generation: "", query: "", rows: []})
    }
    function sendChoice(bridge, action, values) {
        const row = bridge ? bridge.itemAt(0) : null
        if (row) row.send(action, values)
    }
    property alias sourceEditor: sourceField.editorLoader
    property alias resultEditor: resultField.editorLoader
    property alias sourceScroll: sourceField.scroll
    property alias resultScroll: resultField.scroll
    readonly property bool outdated: !!info.resultStale || !!info.resultPreliminary
    Loader {
        id: translationDelay
        active: root.info.state === "loading" || root.info.state === "pending"
        sourceComponent: runixControlStyle.progressDelay
        onLoaded: item.operationKey = Qt.binding(() => root.contextKey)
    }
    readonly property string resultMessage: {
        const state = info.state
        const stale = outdated ? "Translation is out of date." : ""
        if (state === "disabled" && !info.provider && (choiceSnapshot(choiceProviderBridge).rows || []).length)
            return [stale, "Choose a provider."].filter(Boolean).join(" ")
        if (state === "loading" || state === "pending") {
            if (!translationDelay.item || !translationDelay.item.elapsed) return stale
            return stale ? stale + " Translating…" : "Translating…"
        }
        if (state === "error") return stale ? stale + " Could not translate text" : "Could not translate text"
        if (state === "awaiting_input") return stale || "Press Ctrl+Enter to translate"
        if (state === "ready" || state === "idle") return stale
        return [stale, info.status].filter(Boolean).join(" ")
    }

    component Picker: Loader {
        id: picker
        required property var bridge
        required property string title
        required property string currentId
        required property string displayLabel
        required property string actionId
        property string secondaryLabel: ""
        readonly property bool language: actionId !== "change-provider"
        Layout.minimumWidth: 0
        Layout.preferredWidth: runixControlStyle.formControlMinWidth
        Layout.fillWidth: true
        sourceComponent: runixSearchableComboBoxComponent
        onLoaded: {
            item.objectName = picker.objectName
            item.title = Qt.binding(() => picker.title)
            item.Accessible.name = Qt.binding(() => picker.title)
            item.allowed = Qt.binding(() => root.pickerAllowed(item.opened) && root.info.active && !root.comparisonMode)
            item.enabled = Qt.binding(() => root.actionEnabled(picker.actionId))
            item.snapshot = Qt.binding(() => root.choiceSnapshot(picker.bridge))
            item.currentId = Qt.binding(() => picker.currentId)
            item.displayLabel = Qt.binding(() => picker.displayLabel)
            item.secondaryLabel = Qt.binding(() => picker.secondaryLabel)
            item.emptyText = picker.language ? "No languages found" : "No providers found"
            item.preserveOpenOnCatalogChange = picker.language
            item.contextKey = Qt.binding(() => root.contextKey)
            item.fallbackFocus = Qt.binding(() => root.focusControl)
        }
        Connections {
            target: picker.item
            function onActiveFocusChanged() {
                if (picker.item && picker.item.activeFocus) root.reveal(picker.item, picker)
            }
            function onFilterRequested(query) { root.sendChoice(picker.bridge, "filter", {query: query}) }
            function onChosen(id, generation) { root.sendChoice(picker.bridge, "choose", {id: id, generation: generation}) }
        }
    }

    FontMetrics { id: metrics; font: sourceEditor.item ? sourceEditor.item.font : Qt.application.font }
    component TranslationField: Rectangle {
        id: field
        required property bool original
        property alias editorLoader: editor
        property alias scroll: viewport
        readonly property Item lastControl: copyButton.available ? copyButton.item : editor.item
        readonly property bool focused: editor.item && editor.item.activeFocus
        Layout.fillWidth: true
        Layout.fillHeight: true
        Layout.minimumWidth: 0
        Layout.preferredWidth: 1
        Layout.minimumHeight: Math.max(runixControlStyle.textAreaHeight, 2 * metrics.height + 20) + rail.implicitHeight + 4
        Layout.preferredHeight: Layout.minimumHeight
        radius: runixControlStyle.radius
        color: runixControlStyle.surface
        border.width: focused ? 2 : 1
        border.color: focused ? runixControlStyle.focus : editor.item && editor.item.hovered
            ? runixControlStyle.hoverBorder : runixControlStyle.fieldBorder
        ColumnLayout {
            anchors.fill: parent
            anchors.margins: 2
            spacing: 0
            ScrollView {
                id: viewport
                // The layout allocates the viewport; text only determines the scroll range.
                implicitHeight: 0
                Layout.fillWidth: true
                Layout.fillHeight: true
                Layout.minimumWidth: 0
                Layout.minimumHeight: 0
                clip: true
                contentWidth: availableWidth
                contentHeight: Math.max(availableHeight, editor.item
                    ? editor.item.contentHeight + editor.item.topPadding + editor.item.bottomPadding : 0)
                ScrollBar.vertical: runixScrollBarComponent.createObject(null)
                Loader {
                    id: editor
                    width: Math.max(0, viewport.availableWidth - viewport.effectiveScrollBarWidth)
                    height: viewport.contentHeight
                    sourceComponent: runixTextAreaComponent
                    onLoaded: {
                        item.objectName = field.original ? "translate-source" : "translate-result"
                        item.background = null
                        item.readOnly = !field.original
                        item.persistentSelection = true
                        item.wrapMode = TextEdit.Wrap
                        item.textFormat = TextEdit.PlainText
                        item.Accessible.name = field.original ? "Source text" : "Translation"
                        item.KeyNavigation.priority = KeyNavigation.BeforeItem
                        item.KeyNavigation.tab = Qt.binding(() => {
                            if (field.original && clearButton.available) return clearButton.item
                            if (copyButton.available) return copyButton.item
                            return field.original ? root.resultEditor.item : providerPickerLoader.item
                        })
                        item.KeyNavigation.backtab = Qt.binding(() => {
                            if (field.original) return targetPickerLoader.item
                            return sourceField.lastControl
                        })
                        item.placeholderText = Qt.binding(() => field.original ? "Type or paste text"
                            : root.resultMessage || "Translation")
                        item.text = (field.original ? root.info.source : root.info.result) || ""
                        if (field.original) {
                            item.textChanged.connect(root.sendEdit)
                            item.inputMethodComposingChanged.connect(root.sendEdit)
                        }
                    }
                }
                Connections {
                    target: editor.item
                    function onActiveFocusChanged() {
                        if (field.focused) root.reveal(editor.item, field)
                    }
                    function onCursorRectangleChanged() { root.revealCursor(editor.item, viewport) }
                }
                // Handle one delta once. Flickable otherwise consumes wheel events at its limits.
                MouseArea {
                    width: editor.width
                    height: editor.height
                    acceptedButtons: Qt.NoButton
                    onWheel: event => {
                        const delta = event.pixelDelta.y || event.angleDelta.y * metrics.height * Qt.styleHints.wheelScrollLines / 120
                        event.accepted = false
                        if (!delta) return
                        for (const view of [viewport.contentItem, page.contentItem]) {
                            const y = Math.max(0, Math.min(view.contentY - delta, view.contentHeight - view.height))
                            if (y === view.contentY) continue
                            view.cancelFlick()
                            view.contentY = y
                            event.accepted = true
                            return
                        }
                    }
                }
            }
            RowLayout {
                id: rail
                Layout.fillWidth: true
                Layout.leftMargin: runixControlStyle.spacing
                spacing: 0
                Label {
                    objectName: field.original ? "translate-count" : "translate-status"
                    Layout.fillWidth: true
                    Layout.minimumWidth: 0
                    text: field.original ? runixControlStyle.integer(root.info.codePoints || 0)
                        + (root.info.codePointLimit ? " / " + runixControlStyle.integer(root.info.codePointLimit) : "")
                        : root.info.result ? root.resultMessage : ""
                    textFormat: Text.PlainText
                    wrapMode: Text.Wrap
                    color: !field.original && root.info.state === "error" ? runixControlStyle.error : runixControlStyle.secondary
                    Accessible.name: field.original ? "Source character count: " + text : text
                }
                TranslateButton {
                    id: clearButton
                    visible: field.original
                    objectName: field.original ? "translate-clear" : ""
                    focusScroll: page
                    iconOnly: true
                    iconName: "circle-x"
                    accessibleLabel: "Clear source text"
                    helpText: accessibleLabel
                    available: root.actionEnabled("clear")
                    onActivated: {
                        if (item.activeFocus) root.focusSource()
                        root.request("clear")
                    }
                }
                TranslateButton {
                    id: copyButton
                    readonly property bool copied: field.original ? sourceCopyTimer.running : translationCopyTimer.running
                    objectName: field.original ? "translate-copy-source" : "translate-copy"
                    focusScroll: page
                    iconOnly: true
                    iconName: copied ? "check" : "copy"
                    accessibleLabel: field.original ? "Copy Source Text" : "Copy Translation"
                    helpText: field.original ? "Copy source text" : "Copy translation (Ctrl+Shift+C)"
                    available: root.actionEnabled(field.original ? "copy-source" : "copy")
                    onActivated: root.request(field.original ? "copy-source" : "copy")
                }
            }
        }
    }

    ScrollView {
        id: page
        anchors.fill: parent
        // The host sets the page height, including before the first layout pass.
        implicitHeight: 0
        clip: true
        ScrollBar.vertical: runixScrollBarComponent.createObject(null)
        background: Item {}
        contentWidth: availableWidth
        contentHeight: Math.max(availableHeight, content.implicitHeight + 8)
        ColumnLayout {
            id: content
            x: 4; y: 4
            width: Math.max(0, page.availableWidth - page.effectiveScrollBarWidth - 8)
            height: page.contentHeight - 8
            spacing: runixControlStyle.spacing
            RowLayout {
                visible: !root.comparisonMode
                Layout.fillWidth: true
                spacing: runixControlStyle.spacing
                Picker {
                    id: sourcePickerLoader
                    onLoaded: {
                        item.KeyNavigation.backtab = Qt.binding(() => providerPickerLoader.item)
                    }
                    objectName: "translate-source-language"
                    title: "Source Language"
                    actionId: "change-source"
                    bridge: choiceSourceBridge
                    currentId: root.info.sourceChoice || "auto"
                    displayLabel: root.choiceName(root.choiceSnapshot(bridge),
                        currentId === "auto" ? root.info.detectedSource : currentId, "Auto-detect")
                    secondaryLabel: currentId === "auto" && root.info.detectedSource ? "Detected" : ""
                }
                TranslateButton {
                    objectName: "translate-swap"
                    iconName: "arrow-left-right"
                    iconOnly: true
                    accessibleLabel: "Swap Languages"
                    helpText: "Swap languages (Ctrl+S)"
                    focusScroll: page
                    available: root.actionEnabled("swap")
                    onActivated: root.request("swap")
                }
                Picker {
                    id: targetPickerLoader
                    objectName: "translate-target-language"
                    title: "Target Language"
                    actionId: "change-target"
                    bridge: choiceTargetBridge
                    currentId: root.info.targetChoice || "automatic"
                    displayLabel: root.choiceName(root.choiceSnapshot(bridge),
                        currentId === "automatic" ? root.info.effectiveTarget : currentId, "Automatic")
                    secondaryLabel: currentId === "automatic" && root.info.effectiveTarget ? "Auto" : ""
                }
            }
            GridLayout {
                id: fields
                visible: !root.comparisonMode
                Layout.fillWidth: true
                Layout.fillHeight: true
                columns: content.width >= 2 * Math.max(runixControlStyle.formControlMinWidth,
                    32 * metrics.averageCharacterWidth) + columnSpacing ? 2 : 1
                rowSpacing: runixControlStyle.spacing
                columnSpacing: runixControlStyle.spacing
                uniformCellWidths: true
                uniformCellHeights: true
                TranslationField { id: sourceField; original: true }
                TranslationField { id: resultField; original: false }
            }
            Flow {
                Layout.fillWidth: true
                visible: !root.comparisonMode && root.actionEnabled("compare") && (root.info.selectedRecipients || []).length > 0
                spacing: runixControlStyle.spacing
                TranslateButton {
                    objectName: "translate-compare-recipients"
                    visible: !!root.info.canCompare && !root.comparisonMode
                    label: "Add provider"
                    accessibleLabel: "Choose comparison provider"
                    onActivated: root.openChoice(comparisonPickerLoader.item)
                }
                Repeater {
                    model: root.info.selectedRecipients || []
                    delegate: TranslateButton {
                        required property string modelData
                        objectName: "translate-comparison-remove-" + modelData
                        visible: !root.comparisonMode
                        label: modelData + " ×"
                        accessibleLabel: "Remove " + modelData + " from comparison"
                        onActivated: root.request("comparison-remove", {value: modelData})
                    }
                }
                TranslateButton {
                    objectName: "translate-compare"
                    visible: !!root.info.canCompare && !root.comparisonMode
                    available: (root.info.selectedRecipients || []).length > 0
                    label: "Compare"
                    accessibleLabel: "Compare translations"
                    onActivated: root.request("compare", {recipients: root.info.selectedRecipients || []})
                }
            }
            RowLayout {
                visible: !root.comparisonMode
                Layout.fillWidth: true
                spacing: runixControlStyle.spacing
                Label {
                    text: "Provider"
                    color: runixControlStyle.secondary
                }
                Picker {
                    id: providerPickerLoader
                    onLoaded: {
                        item.KeyNavigation.tab = Qt.binding(() => sourcePickerLoader.item)
                    }
                    objectName: "translate-provider"
                    title: "Provider"
                    actionId: "change-provider"
                    bridge: choiceProviderBridge
                    currentId: root.info.provider || ""
                    displayLabel: root.info.providerName || "None"
                    Layout.maximumWidth: runixControlStyle.formControlMinWidth
                }
                Item { Layout.fillWidth: true; Layout.preferredWidth: 0 }
            }
            ScrollView {
                id: comparisonScroll
                objectName: "translate-comparison-detail"
                visible: root.comparisonMode
                Layout.fillWidth: true
                Layout.preferredHeight: Math.max(100, page.availableHeight - 56)
                clip: true
                contentWidth: availableWidth
                contentHeight: comparisonContent.implicitHeight
                ScrollBar.vertical: runixScrollBarComponent.createObject(null)
                ColumnLayout {
                    id: comparisonContent
                    width: comparisonScroll.availableWidth
                    spacing: runixControlStyle.sectionSpacing
                    Repeater {
                        model: root.info.comparison ? (root.info.comparison.items || []).length : 0
                        delegate: ColumnLayout {
                            required property int index
                            readonly property var modelData: root.info.comparison && root.info.comparison.items[index] || ({})
                            Layout.fillWidth: true
                            spacing: runixControlStyle.spacing
                            Label {
                                Layout.fillWidth: true
                                text: root.choiceName(root.choiceSnapshot(choiceProviderBridge), modelData.provider, modelData.provider)
                                font.bold: true
                                color: runixControlStyle.text
                                textFormat: Text.PlainText
                            }
                            Label {
                                Layout.fillWidth: true
                                visible: !!modelData.routeLabel
                                text: "Route: " + (modelData.routeLabel || "Unavailable")
                                    + (modelData.routeReason ? ". " + modelData.routeReason : "")
                                textFormat: Text.PlainText
                                wrapMode: Text.Wrap
                                color: runixControlStyle.secondary
                            }
                            Label {
                                Layout.fillWidth: true
                                Loader {
                                    id: comparisonDelay
                                    active: modelData.state === "loading"
                                    sourceComponent: runixControlStyle.progressDelay
                                    onLoaded: item.operationKey = Qt.binding(() => String(root.info.comparison?.run))
                                }
                                visible: !!comparisonDelay.item && comparisonDelay.item.elapsed
                                text: "Translating…"
                                color: runixControlStyle.secondary
                            }
                            TextEdit {
                                objectName: "translate-comparison-text-" + modelData.provider
                                Layout.fillWidth: true
                                Layout.preferredHeight: Math.max(32, contentHeight)
                                readOnly: true
                                selectByMouse: true
                                persistentSelection: true
                                wrapMode: TextEdit.Wrap
                                textFormat: TextEdit.PlainText
                                text: modelData.state === "ready" ? (modelData.text || "") : ""
                                color: runixControlStyle.text
                                selectionColor: activeAppearance.surfaces.selection
                                selectedTextColor: runixControlStyle.selectedText
                                Accessible.name: modelData.provider + " translation"
                                onActiveFocusChanged: if (activeFocus) root.revealCursor(this, comparisonScroll)
                                onCursorRectangleChanged: root.revealCursor(this, comparisonScroll)
                            }
                            Label {
                                Layout.fillWidth: true
                                visible: modelData.state === "error"
                                text: modelData.error || "Translation failed."
                                textFormat: Text.PlainText
                                wrapMode: Text.Wrap
                                color: runixControlStyle.error
                            }
                            RowLayout {
                                visible: modelData.state === "ready" || modelData.state === "error"
                                TranslateButton {
                                    objectName: "translate-comparison-" + modelData.provider + "-copy"
                                    focusScroll: comparisonScroll
                                    visible: modelData.state === "ready"
                                    label: "Copy"
                                    accessibleLabel: "Copy " + modelData.provider + " translation"
                                    onActivated: root.request("comparison-copy", {run: root.info.comparison.run, provider: modelData.provider})
                                }
                                TranslateButton {
                                    objectName: "translate-comparison-" + modelData.provider + "-use"
                                    focusScroll: comparisonScroll
                                    visible: modelData.state === "ready"
                                    label: "Use This Translation"
                                    accessibleLabel: "Use " + modelData.provider + " translation"
                                    onActivated: root.request("comparison-use", {run: root.info.comparison.run, provider: modelData.provider})
                                }
                                TranslateButton {
                                    objectName: "translate-comparison-" + modelData.provider + "-retry"
                                    focusScroll: comparisonScroll
                                    visible: modelData.state === "error"
                                    label: "Retry"
                                    accessibleLabel: "Retry " + modelData.provider + " translation"
                                    onActivated: root.request("comparison-retry", {run: root.info.comparison.run, provider: modelData.provider})
                                }
                            }
                        }
                    }
                }
            }
        }
    }

    Loader {
        id: comparisonPickerLoader
        anchors.fill: parent
        sourceComponent: runixSearchableChoiceComponent
        onLoaded: {
            item.objectName = "translate-comparison-choice"
            item.allowed = Qt.binding(() => root.pickerAllowed())
            item.visible = Qt.binding(() => root.info.active && !root.comparisonMode)
            item.snapshot = Qt.binding(() => root.choiceSnapshot(comparisonChoiceBridge))
            item.currentId = ""
            item.contextKey = Qt.binding(() => root.contextKey)
            item.title = "Add Comparison Provider"
            item.fallbackFocus = sourceEditor.item
        }
    }
    Connections {
        target: comparisonPickerLoader.item
        function onFilterRequested(query) { root.sendChoice(comparisonChoiceBridge, "filter", {query: query}) }
        function onChosen(id, generation) { root.sendChoice(comparisonChoiceBridge, "choose", {id: id, generation: generation}) }
    }
    Repeater {
        id: choiceProviderBridge
        model: translateProviderChoices
        delegate: Item {
            property var snapshot: JSON.parse(model.snapshot)
            function send(action, values) { model.command = JSON.stringify(Object.assign({action: action}, values || ({}))) }
        }
    }
    Repeater {
        id: choiceSourceBridge
        model: translateSourceChoices
        delegate: Item {
            property var snapshot: JSON.parse(model.snapshot)
            function send(action, values) { model.command = JSON.stringify(Object.assign({action: action}, values || ({}))) }
        }
    }
    Repeater {
        id: choiceTargetBridge
        model: translateTargetChoices
        delegate: Item {
            property var snapshot: JSON.parse(model.snapshot)
            function send(action, values) { model.command = JSON.stringify(Object.assign({action: action}, values || ({}))) }
        }
    }
    Repeater {
        id: comparisonChoiceBridge
        model: translateComparisonChoices
        delegate: Item {
            property var snapshot: JSON.parse(model.snapshot)
            function send(action, values) { model.command = JSON.stringify(Object.assign({action: action}, values || ({}))) }
        }
    }
}
