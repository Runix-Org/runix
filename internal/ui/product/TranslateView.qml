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
        property bool helpInRail: false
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
                if (control.helpInRail) {
                    item.x = Qt.binding(() => -item.width - runixControlStyle.spacing)
                    item.y = Qt.binding(() => (control.item.height - item.height) / 2)
                }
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
    readonly property var actions: {
        const values = info.actions || []
        return values.map(function(value) {
            return {id: value.id, label: value.label, enabled: !!value.enabled, busy: !!value.busy,
                destructive: value.id === "clear", shortcut: value.shortcut || "", context: root.contextKey,
                role: !comparisonMode && (value.id === "primary" || value.id === "copy") ? "primary" : "",
                contextKey: root.contextKey}
        })
    }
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
            const view = scroller.contentItem
            const point = viewport.mapToItem(view.contentItem, 0, 0)
            let y = view.contentY
            if (point.y < y) y = point.y
            else if (point.y + viewport.height > y + view.height)
                y = point.y + viewport.height - view.height
            view.contentY = Math.max(0, Math.min(y, view.contentHeight - view.height))
        })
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
        return choice && choice.open ? choice.open() : false
    }
    function inspect() {
        const pickers = [providerPickerLoader.item, sourcePickerLoader.item,
            targetPickerLoader.item, comparisonPickerLoader.item]
        for (const picker of pickers) {
            if (picker && picker.opened && picker.inspect) return picker.inspect()
        }
        return null
    }
    function pickerAllowed() {
        return !!owner && owner.visible && !owner.modalActive && !owner.confirmationActive
            && !(owner.shortcutInfo && owner.shortcutInfo.recording) && !owner.notificationFocused
            && !owner.nativePopupActive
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
    function statusCaption() {
        if (info.error) return info.error
        if (info.status) return info.status
		return ({idle: "Enter text to translate.", disabled: "This provider is off. Enable it in Settings to send text.",
			awaiting_input: "Enter text to translate.", pending: "Waiting to translate.", loading: "Translating…",
			ready: "Translation ready.", same_language: "Source and target languages match.",
			invalid: "Check the source text.", error: "Translation failed."})[info.state] || ""
    }



    ScrollView {
        id: page
        anchors.fill: parent
        clip: true
        ScrollBar.vertical: runixScrollBarComponent.createObject(null)
        background: Item {}
        contentWidth: availableWidth
        contentHeight: content.implicitHeight + 12
        ColumnLayout {
            id: content
            x: 4; y: 4
            width: Math.max(0, page.availableWidth - page.effectiveScrollBarWidth - 8)
            spacing: runixControlStyle.spacing

            ColumnLayout {
                visible: !root.comparisonMode && (root.info.sourceMode === "auto" && !!root.info.detectedSource
                    || root.info.targetMode === "automatic")
                Layout.fillWidth: true
                spacing: 0
                Label {
                    visible: root.info.sourceMode === "auto" && !!root.info.detectedSource
                    Layout.fillWidth: true
                    text: "Auto-detected source: " + root.choiceName(root.choiceSnapshot(choiceSourceBridge),
                        root.info.detectedSource, root.info.detectedSource)
                    textFormat: Text.PlainText
                    wrapMode: Text.Wrap
                    color: runixControlStyle.secondary
                    Accessible.name: text
                }
                Label {
                    visible: root.info.targetMode === "automatic"
                    Layout.fillWidth: true
                    text: root.info.effectiveTarget
                        ? "Automatic target: " + root.choiceName(root.choiceSnapshot(choiceTargetBridge),
                            root.info.effectiveTarget, root.info.effectiveTarget)
                        : "No suitable target language. Open the picker and choose a target language."
                    textFormat: Text.PlainText
                    wrapMode: Text.Wrap
                    color: runixControlStyle.secondary
                    Accessible.name: text
                }
            }
            RowLayout {
                visible: !root.comparisonMode
                Layout.fillWidth: true
                spacing: runixControlStyle.spacing
                Label {
                    visible: root.width >= 560
                    text: "Provider"
                    textFormat: Text.PlainText
                    color: runixControlStyle.secondary
                }
                TranslateButton {
                    id: providerButton
                    objectName: "translate-provider"
                    Layout.fillWidth: true
                    Layout.minimumWidth: 0
                    label: root.choiceName(root.choiceSnapshot(choiceProviderBridge), root.info.provider, "None")
                    accessibleLabel: "Provider"
                    onActivated: root.openChoice(providerPickerLoader.item)
                }
                TranslateButton {
                    objectName: "translate-source-language"
                    Layout.fillWidth: true
                    Layout.minimumWidth: 0
                    label: root.info.sourceMode === "auto"
                        ? root.choiceName(root.choiceSnapshot(choiceSourceBridge), root.info.detectedSource, "Auto-detect")
                        : root.choiceName(root.choiceSnapshot(choiceSourceBridge), root.info.sourceChoice, "Source")
                    accessibleLabel: "Source language"
                    onActivated: root.openChoice(sourcePickerLoader.item)
                }
                TranslateButton {
                    objectName: "translate-swap"
                    Layout.preferredWidth: 36
                    Layout.minimumWidth: 36
                    iconName: "arrow-left-right"
                    iconOnly: true
                    accessibleLabel: "Swap Languages and Texts"
                    helpText: root.info.canSwap ? accessibleLabel
                        : (root.info.swapReason || "A current translation is required to swap languages and texts.")
                    focusScroll: page
                    available: !!root.info.canSwap
                    onActivated: root.request("swap")
                }
                TranslateButton {
                    objectName: "translate-target-language"
                    Layout.fillWidth: true
                    Layout.minimumWidth: 0
                    label: root.info.targetMode === "automatic"
                        ? root.choiceName(root.choiceSnapshot(choiceTargetBridge), root.info.effectiveTarget, "Automatic")
                        : root.choiceName(root.choiceSnapshot(choiceTargetBridge), root.info.targetChoice, "Target")
                    accessibleLabel: "Target language"
                    onActivated: root.openChoice(targetPickerLoader.item)
                }
            }
            Label {
                objectName: "translate-provider-route-status"
                Layout.fillWidth: true
                visible: !root.comparisonMode && !!root.info.routeLabel
                text: "Route: " + (root.info.routeLabel || "Unavailable")
                    + (root.info.routeReason ? ". " + root.info.routeReason : "")
                textFormat: Text.PlainText
                wrapMode: Text.Wrap
                color: runixControlStyle.secondary
                Accessible.name: text
            }
            RowLayout {
                visible: !root.comparisonMode
                Layout.fillWidth: true
                Label {
                    Layout.fillWidth: true
                    text: "Source" + (root.info.detectedSource ? " · Detected: "
                        + root.choiceName(root.choiceSnapshot(choiceSourceBridge), root.info.detectedSource, root.info.detectedSource) : "")
                    font.bold: true
                    color: runixControlStyle.text
                    textFormat: Text.PlainText
                    elide: Text.ElideRight
                }
                Label {
                    text: String(root.info.codePoints || 0) + " / 5,000"
                    color: runixControlStyle.secondary
                    textFormat: Text.PlainText
                    Accessible.name: "Source character count"
                }
                TranslateButton {
                    objectName: "translate-clear"
                    label: "Clear"
                    accessibleLabel: "Clear source"
                    available: !!root.info.source
                    destructive: true
                    onActivated: root.request("clear")
                }
            }
            Rectangle {
                id: sourceField
                visible: !root.comparisonMode
                Layout.fillWidth: true
                Layout.preferredHeight: Math.max(runixControlStyle.textAreaHeight, (page.availableHeight - 228
                    - (root.info.unknownSource ? 36 : 0) - (root.info.unchangedWarning ? 36 : 0)) / 2) + 40
                Layout.minimumHeight: runixControlStyle.textAreaHeight + 40
                radius: runixControlStyle.radius
                color: runixControlStyle.surface
                border.width: sourceEditor.item && sourceEditor.item.activeFocus
                    || sourceCopyButton.item && sourceCopyButton.item.activeFocus ? 2 : 1
                border.color: sourceEditor.item && sourceEditor.item.activeFocus
                    || sourceCopyButton.item && sourceCopyButton.item.activeFocus
                    ? runixControlStyle.focus
                    : sourceEditor.item && sourceEditor.item.hovered
                        || sourceCopyButton.item && sourceCopyButton.item.hovered
                        ? runixControlStyle.hoverBorder : runixControlStyle.fieldBorder
                ColumnLayout {
                    anchors.fill: parent
                    anchors.margins: 2
                    spacing: 0
                    ScrollView {
                        id: sourceScroll
                        visible: !root.comparisonMode
                        Layout.fillWidth: true
                        Layout.fillHeight: true
                        Layout.preferredHeight: Math.max(runixControlStyle.textAreaHeight, (page.availableHeight - 228
                            - (root.info.unknownSource ? 36 : 0) - (root.info.unchangedWarning ? 36 : 0)) / 2)
                        Layout.minimumHeight: runixControlStyle.textAreaHeight
                        clip: true
                        contentWidth: availableWidth
                        ScrollBar.vertical: runixScrollBarComponent.createObject(null)
                        QtObject {
                            id: sourceEditor
                            readonly property Item item: runixTextAreaComponent.createObject(
                                sourceScroll.contentItem.contentItem, {
                                    objectName: "translate-source",
                                    wrapMode: TextEdit.Wrap,
                                    persistentSelection: true,
                                    textFormat: TextEdit.PlainText,
                                    placeholderText: "Type or paste text"
                                })
                            Component.onCompleted: {
                                item.background = null
                                item.Accessible.name = "Source text"
                                item.KeyNavigation.priority = KeyNavigation.BeforeItem
                                item.KeyNavigation.tab = Qt.binding(() => sourceCopyButton.item)
                                item.textChanged.connect(root.sendEdit)
                                item.inputMethodComposingChanged.connect(root.sendEdit)
                                item.text = root.info.source || ""
                            }
                        }
                        Connections {
                            target: sourceEditor.item
                            function onActiveFocusChanged() {
                                if (sourceEditor.item && sourceEditor.item.activeFocus)
                                    root.reveal(sourceEditor.item, sourceScroll)
                            }
                            function onCursorRectangleChanged() {
                                root.revealCursor(sourceEditor.item, sourceScroll)
                            }
                        }
                    }
                    RowLayout {
                        objectName: "translate-source-copy-rail"
                        Layout.fillWidth: true
                        Layout.preferredHeight: 36
                        spacing: 0
                        Item { Layout.fillWidth: true }
                        TranslateButton {
                            id: sourceCopyButton
                            objectName: "translate-copy-source"
                            focusScroll: page
                            Layout.preferredWidth: 36
                            Layout.preferredHeight: 36
                            iconOnly: true
                            iconName: sourceCopyTimer.running ? "check" : "copy"
                            accessibleLabel: sourceCopyTimer.running ? "Source text copied" : "Copy Original Text"
                            helpText: accessibleLabel
                            helpInRail: true
                            available: root.actionEnabled("copy-source")
                            onActivated: root.request("copy-source")
                        }
                    }
                }
            }
            RowLayout {
                Layout.fillWidth: true
                Label {
                    visible: !root.comparisonMode
                    text: root.info.resultPreliminary ? "Preliminary text (not verified)"
                        : root.info.resultStale ? "Previous result (outdated)" : "Result"
                    font.bold: true
                    color: runixControlStyle.text
                    textFormat: Text.PlainText
                }
                Loader {
                    objectName: "translate-result-busy"
                    visible: root.info.state === "pending" || root.info.state === "loading"
                    Layout.preferredWidth: visible ? 16 : 0
                    Layout.preferredHeight: 16
                    sourceComponent: visible ? runixIconComponent : null
                    onLoaded: { item.name = "loader-circle"; item.size = 16; item.color = Qt.binding(() => runixControlStyle.loader) }
                    RotationAnimator on rotation { from: 0; to: 360; duration: 900; loops: Animation.Infinite; running: parent.visible }
                }
                Item { Layout.fillWidth: true }
                Label {
                    objectName: "translate-result-origin"
                    Layout.fillWidth: true
                    Layout.minimumWidth: 0
                    wrapMode: Text.Wrap
                    horizontalAlignment: Text.AlignRight
                    visible: !!root.info.actualSource || !!root.info.actualTarget
                    text: root.info.resultPreliminary
                        ? "Unverified reverse text · " + root.choiceName(root.choiceSnapshot(choiceSourceBridge),
                            root.info.actualSource, root.info.actualSource) + " to "
                            + root.choiceName(root.choiceSnapshot(choiceTargetBridge), root.info.actualTarget, root.info.actualTarget)
                            + (root.info.resultProvider ? " · " + root.info.resultProvider : "")
                        : root.info.resultStale
                            ? "Previous result · " + root.choiceName(root.choiceSnapshot(choiceSourceBridge),
                                root.info.actualSource, root.info.actualSource) + " to "
                                + root.choiceName(root.choiceSnapshot(choiceTargetBridge), root.info.actualTarget, root.info.actualTarget)
                                + (root.info.resultProvider ? " · " + root.info.resultProvider : "")
                            : "Translation to "
                                + root.choiceName(root.choiceSnapshot(choiceTargetBridge), root.info.actualTarget, root.info.actualTarget)
                    color: runixControlStyle.secondary
                    textFormat: Text.PlainText
                }
            }
            Flow {
                Layout.fillWidth: true
                visible: !!root.info.canCompare && !root.comparisonMode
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
                Label {
                    objectName: "translate-status"
                    Layout.fillWidth: true
                    visible: !root.comparisonMode && root.statusCaption().length > 0
                    text: root.statusCaption()
                    textFormat: Text.PlainText
                    wrapMode: Text.Wrap
                    color: root.info.error || root.info.state === "invalid" || root.info.state === "error"
                        ? runixControlStyle.error : runixControlStyle.secondary
                }
            Label {
                Layout.fillWidth: true
                visible: !root.comparisonMode && !!root.info.unknownSource
                text: "Source language is unknown; Auto Detect was used. Choose a source language to compare providers."
                textFormat: Text.PlainText
                wrapMode: Text.Wrap
                color: runixControlStyle.hueText("yellow")
            }
            Label {
                Layout.fillWidth: true
                visible: !root.comparisonMode && !!root.info.unchangedWarning
                text: "The result matches the source; check the language choices."
                textFormat: Text.PlainText
                wrapMode: Text.Wrap
                color: runixControlStyle.hueText("yellow")
            }
            Rectangle {
                id: resultField
                visible: !root.comparisonMode
                Layout.fillWidth: true
                Layout.preferredHeight: sourceScroll.Layout.preferredHeight + 40
                Layout.minimumHeight: runixControlStyle.textAreaHeight + 40
                radius: runixControlStyle.radius
                color: runixControlStyle.surface
                border.width: resultEditor.item && resultEditor.item.activeFocus
                    || translationCopyButton.item && translationCopyButton.item.activeFocus ? 2 : 1
                border.color: resultEditor.item && resultEditor.item.activeFocus
                    || translationCopyButton.item && translationCopyButton.item.activeFocus
                    ? runixControlStyle.focus
                    : resultEditor.item && resultEditor.item.hovered
                        || translationCopyButton.item && translationCopyButton.item.hovered
                        ? runixControlStyle.hoverBorder : runixControlStyle.fieldBorder
                ColumnLayout {
                    anchors.fill: parent
                    anchors.margins: 2
                    spacing: 0
                    ScrollView {
                        id: resultScroll
                        visible: !root.comparisonMode
                        Layout.fillWidth: true
                        Layout.fillHeight: true
                        Layout.preferredHeight: sourceScroll.Layout.preferredHeight
                        Layout.minimumHeight: runixControlStyle.textAreaHeight
                        clip: true
                        contentWidth: availableWidth
                        ScrollBar.vertical: runixScrollBarComponent.createObject(null)
                        QtObject {
                            id: resultEditor
                            readonly property Item item: runixTextAreaComponent.createObject(
                                resultScroll.contentItem.contentItem, {
                                    objectName: "translate-result",
                                    readOnly: true,
                                    selectByMouse: true,
                                    persistentSelection: true,
                                    wrapMode: TextEdit.Wrap,
                                    textFormat: TextEdit.PlainText,
                                    placeholderText: "Translation appears here"
                                })
                            Component.onCompleted: {
                                item.background = null
                                item.Accessible.name = Qt.binding(() => root.info.resultPreliminary
                                    ? "Previous text, not yet verified"
                                    : root.info.resultStale ? "Previous translation, outdated" : "Translation result")
                                item.KeyNavigation.priority = KeyNavigation.BeforeItem
                                item.KeyNavigation.tab = Qt.binding(() => translationCopyButton.item)
                                item.text = root.info.result || ""
                            }
                        }
                        Connections {
                            target: resultEditor.item
                            function onActiveFocusChanged() {
                                if (resultEditor.item && resultEditor.item.activeFocus)
                                    root.reveal(resultEditor.item, resultScroll)
                            }
                            function onCursorRectangleChanged() {
                                root.revealCursor(resultEditor.item, resultScroll)
                            }
                        }
                    }
                    RowLayout {
                        objectName: "translate-result-copy-rail"
                        Layout.fillWidth: true
                        Layout.preferredHeight: 36
                        spacing: 0
                        Item { Layout.fillWidth: true }
                        TranslateButton {
                            id: translationCopyButton
                            objectName: "translate-copy"
                            focusScroll: page
                            Layout.preferredWidth: 36
                            Layout.preferredHeight: 36
                            iconOnly: true
                            iconName: translationCopyTimer.running ? "check" : "copy"
                            accessibleLabel: translationCopyTimer.running ? "Translation copied" : "Copy Translation"
                            helpText: accessibleLabel
                            helpInRail: true
                            available: root.actionEnabled("copy")
                            onActivated: root.request("copy")
                        }
                    }
                }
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
                                visible: modelData.state === "loading"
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
            item.title = "Add comparison provider"
            item.fallbackFocus = sourceEditor.item
        }
    }
    Connections {
        target: comparisonPickerLoader.item
        function onFilterRequested(query) { root.sendChoice(comparisonChoiceBridge, "filter", {query: query}) }
        function onChosen(id, generation) { root.sendChoice(comparisonChoiceBridge, "choose", {id: id, generation: generation}) }
    }
    Loader {
        id: providerPickerLoader
        anchors.fill: parent
        sourceComponent: runixSearchableChoiceComponent
        onLoaded: {
            item.objectName = "translate-provider-choice"
            item.allowed = Qt.binding(() => root.pickerAllowed())
            item.visible = Qt.binding(() => root.info.active)
            item.snapshot = Qt.binding(() => root.choiceSnapshot(choiceProviderBridge))
            item.currentId = Qt.binding(() => String(root.info.provider || ""))
            item.contextKey = Qt.binding(() => root.contextKey)
            item.title = "Choose provider"
            item.fallbackFocus = sourceEditor.item
        }
    }
    Connections {
        target: providerPickerLoader.item
        function onFilterRequested(query) { root.sendChoice(choiceProviderBridge, "filter", {query: query}) }
        function onChosen(id, generation) { root.sendChoice(choiceProviderBridge, "choose", {id: id, generation: generation}) }
    }
    Loader {
        id: sourcePickerLoader
        anchors.fill: parent
        sourceComponent: runixSearchableChoiceComponent
        onLoaded: {
            item.objectName = "translate-source-choice"
            item.preserveOpenOnCatalogChange = true
            item.allowed = Qt.binding(() => root.pickerAllowed())
            item.visible = Qt.binding(() => root.info.active)
            item.snapshot = Qt.binding(() => root.choiceSnapshot(choiceSourceBridge))
            item.currentId = Qt.binding(() => String(root.info.sourceChoice || "auto"))
            item.contextKey = Qt.binding(() => root.contextKey)
            item.title = "Choose source language"
            item.fallbackFocus = sourceEditor.item
        }
    }
    Connections {
        target: sourcePickerLoader.item
        function onFilterRequested(query) { root.sendChoice(choiceSourceBridge, "filter", {query: query}) }
        function onChosen(id, generation) { root.sendChoice(choiceSourceBridge, "choose", {id: id, generation: generation}) }
    }
    Loader {
        id: targetPickerLoader
        anchors.fill: parent
        sourceComponent: runixSearchableChoiceComponent
        onLoaded: {
            item.objectName = "translate-target-choice"
            item.preserveOpenOnCatalogChange = true
            item.allowed = Qt.binding(() => root.pickerAllowed())
            item.visible = Qt.binding(() => root.info.active)
            item.snapshot = Qt.binding(() => root.choiceSnapshot(choiceTargetBridge))
            item.currentId = Qt.binding(() => String(root.info.targetChoice || "automatic"))
            item.contextKey = Qt.binding(() => root.contextKey)
            item.title = "Choose target language"
            item.fallbackFocus = sourceEditor.item
        }
    }
    Connections {
        target: targetPickerLoader.item
        function onFilterRequested(query) { root.sendChoice(choiceTargetBridge, "filter", {query: query}) }
        function onChosen(id, generation) { root.sendChoice(choiceTargetBridge, "choose", {id: id, generation: generation}) }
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
