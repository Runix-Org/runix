import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

Item {
    id: root
    component TranslateButton: Loader {
        id: control
        property string label: ""
        property string accessibleLabel: ""
        property bool available: true
        property bool destructive: false
        property var focusScroll: null
        signal activated()
        sourceComponent: runixButtonComponent
        onLoaded: {
            item.objectName = control.objectName
            item.text = Qt.binding(() => control.label)
            item.enabled = Qt.binding(() => control.available)
            item.destructive = Qt.binding(() => control.destructive)
            item.Accessible.name = Qt.binding(() => control.accessibleLabel || control.label)
            item.focusPolicy = Qt.TabFocus
            item.clicked.connect(control.activated)
            item.activeFocusChanged.connect(function() {
                if (item.activeFocus && control.focusScroll)
                    root.reveal(item, item, control.focusScroll)
            })
        }
    }
    property var owner: null
    property bool comparisonMode: false
    onComparisonModeChanged: Qt.callLater(function() {
        if (page.contentItem) page.contentItem.contentY = 0
        if (comparisonMode) comparisonScroll.forceActiveFocus(Qt.OtherFocusReason)
    })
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
                contextKey: root.contextKey}
        })
    }
    readonly property string contextKey: String(info.contextKey || "")
    readonly property Item focusControl: sourceEditor.item
    property bool applyingSnapshot: false
    property string observedSource: ""
    property Item footerControl: null
    property string observedEffect: ""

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

    function updateSnapshot(value) {
        const nextSource = String(value.source || "")
        const previousActive = !!info.active
        const previousRun = Number(info.comparison && info.comparison.run || 0)
        const sourceChanged = nextSource !== observedSource
        if (!value.active || !previousActive || Number(value.comparison && value.comparison.run || 0) === 0)
            comparisonMode = false
        if (Number(value.comparison && value.comparison.run || 0) > 0
                && previousRun !== Number(value.comparison.run)) comparisonMode = true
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
        if (value.active && !previousActive) Qt.callLater(root.focusSource)
        const sequence = String(value.effectSequence || "")
        if (sequence !== observedEffect) {
            observedEffect = sequence
            if (value.active && value.effect) {
                const effect = value.effect
                const key = String(value.contextKey)
                Qt.callLater(function() {
                    if (root.info.active && root.contextKey === key && root.observedEffect === sequence)
                        root.applyEffect(effect)
                })
            }
        }
    }

    function backFromComparison() {
        if (!comparisonMode) return false
        comparisonMode = false
        Qt.callLater(root.focusSource)
        return true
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
        if (action === "primary" || action === "compare") {
            if (!owner.prepareConfirmation) return false
            owner.prepareConfirmation(owner)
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
        if (!info.active || popupOpen || !sourceEditor.item) return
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
    function pickerAllowed() {
        return !!owner && owner.visible && !owner.modalActive && !owner.confirmationActive
            && !(owner.shortcutInfo && owner.shortcutInfo.recording) && !owner.notificationFocused
            && !owner.nativePopupActive
            && !(owner.settingsWindow && owner.settingsWindow.nativePopupActive)
    }
    function choiceName(snapshot, id, fallback) {
        const rows = snapshot && snapshot.rows ? snapshot.rows : []
        const row = rows.find(function(item) { return item.id === id })
        return row ? row.name : id || fallback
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
        return ({idle: "Enter text to translate.", consent_required: "Enable cloud translation to send text.",
            awaiting_input: "Enter text to translate.", pending: "Waiting to translate.", loading: "Translating…",
            ready: "Translation ready.", same_language: "Source and target are the same.",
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
                    objectName: "translate-provider"
                    Layout.fillWidth: true
                    Layout.minimumWidth: 0
                    label: root.choiceName(root.choiceSnapshot(choiceProviderBridge), root.info.provider, "Choose provider")
                    accessibleLabel: "Provider"
                    onActivated: root.openChoice(providerPickerLoader.item)
                }
                TranslateButton {
                    objectName: "translate-source-language"
                    Layout.fillWidth: true
                    Layout.minimumWidth: 0
                    label: root.choiceName(root.choiceSnapshot(choiceSourceBridge), root.info.sourceLanguage, "Source")
                    accessibleLabel: "Source language"
                    onActivated: root.openChoice(sourcePickerLoader.item)
                }
                TranslateButton {
                    objectName: "translate-swap"
                    Layout.maximumWidth: 64
                    Layout.minimumWidth: 0
                    label: "Swap"
                    accessibleLabel: "Swap languages"
                    available: !!root.info.canSwap
                    onActivated: root.request("swap")
                }
                TranslateButton {
                    objectName: "translate-target-language"
                    Layout.fillWidth: true
                    Layout.minimumWidth: 0
                    label: root.choiceName(root.choiceSnapshot(choiceTargetBridge), root.info.targetLanguage, "Target")
                    accessibleLabel: "Target language"
                    onActivated: root.openChoice(targetPickerLoader.item)
                }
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
            ScrollView {
                id: sourceScroll
                visible: !root.comparisonMode
                Layout.fillWidth: true
                Layout.preferredHeight: Math.max(runixControlStyle.textAreaHeight, (page.availableHeight - 148
                    - (root.info.unknownSource ? 36 : 0) - (root.info.unchangedWarning ? 36 : 0)) / 2)
                Layout.minimumHeight: runixControlStyle.textAreaHeight
                clip: true
                contentWidth: availableWidth
                contentHeight: sourceEditor.height
                ScrollBar.vertical: runixScrollBarComponent.createObject(null)
                Loader {
                    id: sourceEditor
                    width: sourceScroll.availableWidth
                    height: Math.max(sourceScroll.availableHeight,
                        item ? item.contentHeight + item.topPadding + item.bottomPadding : sourceScroll.availableHeight)
                    sourceComponent: runixTextAreaComponent
                    onLoaded: {
                        item.objectName = "translate-source"
                        item.wrapMode = TextEdit.Wrap
                        item.persistentSelection = true
                        item.textFormat = TextEdit.PlainText
                        item.placeholderText = "Type or paste text"
                        item.Accessible.name = "Source text"
                        item.KeyNavigation.priority = KeyNavigation.BeforeItem
                        item.KeyNavigation.tab = Qt.binding(() => resultEditor.item)
                        item.textChanged.connect(root.sendEdit)
                        item.inputMethodComposingChanged.connect(root.sendEdit)
                        item.text = root.info.source || ""
                    }
                }
                Connections {
                    target: sourceEditor.item
                    function onActiveFocusChanged() {
                        if (sourceEditor.item && sourceEditor.item.activeFocus) root.reveal(sourceEditor.item, sourceScroll)
                    }
                    function onCursorRectangleChanged() { root.revealCursor(sourceEditor.item, sourceScroll) }
                }
            }
            RowLayout {
                Layout.fillWidth: true
                Label {
                    text: root.comparisonMode ? "Compare Translations" : "Result"
                    font.bold: true
                    color: runixControlStyle.text
                    textFormat: Text.PlainText
                }
                TranslateButton {
                    objectName: "translate-comparison-back"
                    visible: root.comparisonMode
                    label: "Back"
                    accessibleLabel: "Back to translation"
                    onActivated: root.backFromComparison()
                }
                Item { Layout.fillWidth: true }
                Label {
                    Layout.fillWidth: true
                    Layout.minimumWidth: 0
                    wrapMode: Text.Wrap
                    horizontalAlignment: Text.AlignRight
                    visible: !!root.info.actualTarget
                    text: "Translation to "
                        + root.choiceName(root.choiceSnapshot(choiceTargetBridge), root.info.actualTarget, root.info.actualTarget)
                        + (root.info.reversed ? " (automatic reverse)" : "")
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
            ScrollView {
                id: resultScroll
				visible: !root.comparisonMode
                Layout.fillWidth: true
                Layout.preferredHeight: sourceScroll.Layout.preferredHeight
                Layout.minimumHeight: runixControlStyle.textAreaHeight
                clip: true
                contentWidth: availableWidth
                contentHeight: resultEditor.height
                ScrollBar.vertical: runixScrollBarComponent.createObject(null)
                Loader {
                    id: resultEditor
                    width: resultScroll.availableWidth
                    height: Math.max(resultScroll.availableHeight,
                        item ? item.contentHeight + item.topPadding + item.bottomPadding : resultScroll.availableHeight)
                    sourceComponent: runixTextAreaComponent
                    onLoaded: {
                        item.objectName = "translate-result"
                        item.readOnly = true
                        item.selectByMouse = true
                        item.persistentSelection = true
                        item.wrapMode = TextEdit.Wrap
                        item.textFormat = TextEdit.PlainText
                        item.Accessible.name = "Translation result"
                        item.KeyNavigation.priority = KeyNavigation.BeforeItem
                        item.KeyNavigation.tab = Qt.binding(() => root.footerControl)
                        item.text = root.info.result || ""
                    }
                }
                Connections {
                    target: resultEditor.item
                    function onActiveFocusChanged() {
                        if (resultEditor.item && resultEditor.item.activeFocus) root.reveal(resultEditor.item, resultScroll)
                    }
                    function onCursorRectangleChanged() { root.revealCursor(resultEditor.item, resultScroll) }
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
            item.allowed = Qt.binding(() => root.pickerAllowed())
            item.visible = Qt.binding(() => root.info.active)
            item.snapshot = Qt.binding(() => root.choiceSnapshot(choiceSourceBridge))
            item.currentId = Qt.binding(() => String(root.info.sourceLanguage || ""))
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
            item.allowed = Qt.binding(() => root.pickerAllowed())
            item.visible = Qt.binding(() => root.info.active)
            item.snapshot = Qt.binding(() => root.choiceSnapshot(choiceTargetBridge))
            item.currentId = Qt.binding(() => String(root.info.targetLanguage || ""))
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
