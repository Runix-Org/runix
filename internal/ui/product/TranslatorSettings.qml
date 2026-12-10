import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

Item {
    id: root
    property alias contentItem: scroller.contentItem
    property var info: ({revision: 0, busy: true, providers: [], languages: {
        sourceLanguage: "", targetLanguage: "", reverseTargetLanguage: "", autoReverse: false}})
    property bool interactionActive: false
    property var languages: ({source: "", preferred: "", reverse: "", auto_reverse: false})
    property string languageError: ""
    property string providerErrorID: ""
    property Item defaultProviderControl: null
    property Item sourceLanguageControl: null
    property Item preferredLanguageControl: null
    property Item reverseLanguageControl: null
    readonly property Item actionFocusControl: defaultProviderControl
    readonly property bool choicePopupActive: !!defaultProviderControl && defaultProviderControl.popup.opened
        || !!sourceChoicePopup.item && sourceChoicePopup.item.opened
        || !!targetChoicePopup.item && targetChoicePopup.item.opened
    readonly property var contextActions: []
    readonly property var inspection: ({controls: ["translator-default-provider", "translator-auto-translate",
            "translator-source-language", "translator-preferred-language",
            "translator-reverse-language", "translator-auto-reverse", "translator-providers",
            "translator-settings-status", "translator-source-choice", "translator-target-choice"].concat(
                (info.providers || []).reduce((ids, provider) => ids.concat(["translator-provider-" + provider.id,
                    "translator-provider-route-" + provider.id]), []))})
    function languageDraft(value) {
        return {source: value.sourceLanguage || "", preferred: value.targetLanguage || "",
            reverse: value.reverseTargetLanguage || "", auto_reverse: !!value.autoReverse}
    }
    function inspect() {
        return {busy: !!info.busy, error: info.error || "", language_error: languageError,
            settings: {default_provider: info.default_provider || "", auto_translate: !!info.auto_translate,
                languages: {sourceLanguage: info.languages.sourceLanguage || "", targetLanguage: info.languages.targetLanguage || "",
                    reverseTargetLanguage: info.languages.reverseTargetLanguage || "", autoReverse: !!info.languages.autoReverse},
                providers: (info.providers || []).map(provider => ({id: provider.id, enabled: !!provider.enabled,
                    admitted: !!provider.admitted, saved_route: provider.saved_route || "",
                    route_label: provider.effective_route || "Unavailable", route_reason: provider.route_reason || "",
                    route_anchor: provider.route_anchor || "",
                    evidence: provider.last_check || provider.admission || "Not checked", reason: provider.reason || ""}))},
            languages: languages,
            controls: inspection.controls}
    }
    function send(payload, revision) {
        const row = commands.itemAt(0)
        providerErrorID = payload.action === "set_provider_route" || payload.action === "set_provider_enabled"
            ? String(payload.provider || "") : ""
        if (row) row.send(Object.assign({revision: revision === undefined ? info.revision : revision}, payload))
    }
    function updateSnapshot(snapshot) {
        info = snapshot
        if (!info.busy) languages = languageDraft(info.languages || ({}))
    }
    function saveLanguage(field, value) {
        if (!interactionActive || info.busy) return false
        const next = Object.assign({}, languages, {[field]: value})
        if (next.auto_reverse && next.preferred === next.reverse) {
            if (field === "preferred") next.reverse = languages.preferred
            else if (field === "reverse") next.preferred = languages.reverse
        }
        const source = languageOption("source", next.source)
        const preferred = languageOption("preferred", next.preferred)
        const reverse = languageOption("reverse", next.reverse)
        languageError = (!source || !source.available) && next.source !== languages.source
            ? "Choose an available source language."
            : (!preferred || !preferred.available) && next.preferred !== languages.preferred
                ? "Choose an available preferred language."
            : next.auto_reverse && ((!reverse || !reverse.available) && next.reverse !== languages.reverse
                || next.preferred === next.reverse)
                ? "Choose different available preferred and reverse languages." : ""
        if (languageError) return false
        languages = next
        send({action: "set_languages", sourceLanguage: next.source, targetLanguage: next.preferred,
            reverseTargetLanguage: next.reverse, autoReverse: next.auto_reverse})
        return true
    }
    function chooseLanguage(id) {
        saveLanguage(languageChoiceField, id)
        languageChoiceField = ""
    }


    function reveal(control) {
        Qt.callLater(function() {
            if (!control || !control.visible) return
            const view = root.contentItem, point = control.mapToItem(view.contentItem, 0, 0)
            const margin = runixControlStyle.spacing
            let y = view.contentY
            if (point.y - margin < y) y = point.y - margin
            else if (point.y + control.height + margin > y + view.height)
                y = point.y + control.height + margin - view.height
            view.contentY = Math.max(0, Math.min(y, view.contentHeight - view.height))
        })
    }
    function openProviderChoice() {
        if (!interactionActive || info.busy || !defaultProviderControl || !defaultProviderControl.enabled) return false
        defaultProviderControl.popup.open()
        return true
    }
    property string languageChoiceField: ""
    function choiceBridge(kind) {
        if (kind === "provider") return providerChoiceBridge.bridgeItem
        if (kind === "source") return sourceChoiceBridge.bridgeItem
        if (kind === "preferred") return preferredChoiceBridge.bridgeItem
        return reverseChoiceBridge.bridgeItem
    }
    function choiceSnapshot(kind) {
        const row = choiceBridge(kind)
        return row ? row.snapshot : ({generation: "", query: "", rows: []})
    }
    function sendChoice(kind, action, values) {
        const row = choiceBridge(kind)
        if (row) row.send(action, values)
    }
    function languageOption(kind, id) {
        const languages = root.info.languages || ({})
        const choices = languages.choices || ({})
        const rows = kind === "source" ? choices.source : kind === "preferred" ? choices.preferred : choices.reverse
        return (rows || []).find(choice => choice.id === id) || null
    }
    function openLanguageChoice(field) {
        if (!interactionActive || info.busy) return false
        languageChoiceField = field
        const picker = field === "source" ? sourceChoicePopup.item : targetChoicePopup.item
        return picker ? picker.open() : false
    }
    Repeater {
        id: providerChoiceBridge
        property Item bridgeItem: null
        onItemAdded: (index, item) => { bridgeItem = item }
        model: translationSettingsProviderChoices
        delegate: Item {
            readonly property var snapshot: JSON.parse(model.snapshot)
            function send(action, values) { model.command = JSON.stringify(Object.assign({action: action}, values || ({}))) }
        }
    }
    Repeater {
        id: sourceChoiceBridge
        property Item bridgeItem: null
        onItemAdded: (index, item) => { bridgeItem = item }
        model: translationSettingsSourceChoices
        delegate: Item {
            readonly property var snapshot: JSON.parse(model.snapshot)
            function send(action, values) { model.command = JSON.stringify(Object.assign({action: action}, values || ({}))) }
        }
    }
    Repeater {
        id: preferredChoiceBridge
        property Item bridgeItem: null
        onItemAdded: (index, item) => { bridgeItem = item }
        model: translationSettingsPreferredChoices
        delegate: Item {
            readonly property var snapshot: JSON.parse(model.snapshot)
            function send(action, values) { model.command = JSON.stringify(Object.assign({action: action}, values || ({}))) }
        }
    }
    Repeater {
        id: reverseChoiceBridge
        property Item bridgeItem: null
        onItemAdded: (index, item) => { bridgeItem = item }
        model: translationSettingsReverseChoices
        delegate: Item {
            readonly property var snapshot: JSON.parse(model.snapshot)
            function send(action, values) { model.command = JSON.stringify(Object.assign({action: action}, values || ({}))) }
        }
    }
    Repeater {
        id: commands
        model: translationSettingsState
        delegate: Item {
            readonly property var snapshot: JSON.parse(model.snapshot)
            function send(value) { model.command = JSON.stringify(value) }
            onSnapshotChanged: root.updateSnapshot(snapshot)
            Component.onCompleted: root.updateSnapshot(snapshot)
        }
    }
    ScrollView {
        id: scroller
        anchors.fill: parent
        ScrollBar.vertical: runixScrollBarComponent.createObject(null)
        background: Item {}
        clip: true
        contentWidth: availableWidth
        contentHeight: content.implicitHeight + 16
        ColumnLayout {
            id: content
            x: 4; y: 4
            width: Math.max(0, scroller.availableWidth - scroller.effectiveScrollBarWidth - 8)
            spacing: runixControlStyle.sectionSpacing
            Loader {
                Layout.fillWidth: true; Layout.maximumWidth: runixControlStyle.settingsGroupMaxWidth; Layout.minimumWidth: 0
                sourceComponent: runixSettingsSectionComponent
                onLoaded: {
                    item.contentComponent = generalRows
                }
            }
            Loader {
                Layout.fillWidth: true; Layout.maximumWidth: runixControlStyle.settingsGroupMaxWidth; Layout.minimumWidth: 0
                sourceComponent: runixSettingsSectionComponent
                onLoaded: { item.title = "Providers"; item.contentComponent = providerRows }
            }
            Label {
                objectName: "translator-settings-status"
                Layout.fillWidth: true
                visible: !!info.error && !root.providerErrorID
                text: info.error || ""
                textFormat: Text.PlainText; color: runixControlStyle.error; wrapMode: Text.Wrap
            }
        }
    }
    component Row: Loader {
        id: settingsRow
        property string label: ""
        property string description: ""
        property string status: ""
        property string errorText: ""
        property string anchorId: ""
        property bool pending: false
        property bool separator: false
        property Component editor: null
        Layout.fillWidth: true
        Layout.minimumWidth: 0
        sourceComponent: runixSettingsRowComponent
        onLoaded: {
            item.label = Qt.binding(() => settingsRow.label)
            item.description = Qt.binding(() => settingsRow.description)
            item.status = Qt.binding(() => settingsRow.status)
            item.errorText = Qt.binding(() => settingsRow.errorText)
            item.anchorId = Qt.binding(() => settingsRow.anchorId)
            item.pending = Qt.binding(() => settingsRow.pending)
            item.separator = Qt.binding(() => settingsRow.separator)
            item.editorComponent = Qt.binding(() => settingsRow.editor)
            item.revealRequested.connect(root.reveal)
        }
    }
    component ImmediateToggle: Loader {
        id: toggle
        property string controlID: ""
        property string accessibleName: ""
        property string label: ""
        property string action: ""
        property string valueKey: ""
        property string provider: ""
        property var value: false
        property bool available: true
        property bool routeChoice: false
        readonly property var editState: runixSettingsEditComponent.createObject(toggle)
        sourceComponent: runixCheckBoxComponent
        function synchronize() {
            if (!editState) return
            editState.refresh(value)
            if (!root.info.busy && editState.pending)
                editState.complete(editState.activeToken, value, root.info.error || "")
        }
        function bindValue() {
            if (!item) return
            if (routeChoice) {
                item.checkState = Qt.binding(() => editState.localValue === "proxy" ? Qt.Checked
                    : editState.localValue === "direct" ? Qt.Unchecked : Qt.PartiallyChecked)
            } else {
                item.checked = Qt.binding(() => !!editState.localValue)
            }
        }
        onValueChanged: synchronize()
        Component.onCompleted: synchronize()
        Connections {
            target: root
            function onInfoChanged() { toggle.synchronize() }
        }
        Connections {
            target: toggle.editState
            function onCommitRequested(value, token) {
                root.send({action: toggle.action, provider: toggle.provider, [toggle.valueKey]: value})
            }
        }
        onLoaded: {
            item.objectName = controlID
            item.Accessible.name = accessibleName
            item.text = Qt.binding(() => toggle.label)
            item.enabled = Qt.binding(() => toggle.available)
            bindValue()
            item.toggled.connect(() => {
                if (root.interactionActive && !root.info.busy)
                    editState.activate(routeChoice ? (item.checked ? "proxy" : "direct") : !!item.checked)
                bindValue()
            })
        }
    }
    Component {
        id: generalRows
        ColumnLayout {
            spacing: 0
            Row {
                label: "Default provider"; anchorId: "translator-default-provider"
                status: !root.info.default_provider ? "Enable a provider below to choose a default." : ""
                editor: Component {
                    Loader {
                        id: defaultProviderControl
                        objectName: "translator-default-provider-row"
                        readonly property var choices: (root.choiceSnapshot("provider").rows || [])
                            .filter(choice => choice.available)
                        sourceComponent: runixComboBoxComponent
                        onLoaded: {
                            root.defaultProviderControl = item
                            item.objectName = "translator-default-provider"
                            item.Accessible.name = "Default provider"
                            item.enabled = Qt.binding(() => defaultProviderControl.choices.length > 0)
                            item.model = Qt.binding(() => defaultProviderControl.choices)
                            item.textRole = "name"
                            item.valueRole = "id"
                            item.currentIndex = Qt.binding(() => defaultProviderControl.choices
                                .findIndex(choice => choice.id === root.info.default_provider))
                            item.displayText = Qt.binding(() => root.defaultProviderName)
                            item.activated.connect(index => {
                                const choice = defaultProviderControl.choices[index]
                                if (choice && root.interactionActive && !root.info.busy)
                                    root.send({action: "set_default", provider: choice.id})
                                item.currentIndex = Qt.binding(() => defaultProviderControl.choices
                                    .findIndex(choice => choice.id === root.info.default_provider))
                            })
                        }
                    }
                }
            }
            Row {
                label: "Auto Translate"; anchorId: "translator-auto-translate"
                separator: true
                editor: Component {
                    ImmediateToggle {
                        objectName: "translator-auto-translate-row"
                        controlID: "translator-auto-translate"
                        accessibleName: "Auto Translate"
                        label: "Translate automatically when you submit text."
                        value: !!root.info.auto_translate
                        action: "set_auto_translate"
                        valueKey: "autoTranslate"
                    }
                }
            }
            Row {
                label: "Source language"; anchorId: "translator-languages"
                separator: true
                errorText: root.languageError
                editor: Component {
                    Loader {
                        sourceComponent: languageSelect
                        onLoaded: {
                            item.label = "Source language"; item.key = "source"
                            root.sourceLanguageControl = item.control
                        }
                    }
                }
            }
            Row {
                label: "Preferred language"; anchorId: "translator-preferred-language"
                separator: true
                editor: Component {
                    Loader {
                        sourceComponent: languageSelect
                        onLoaded: {
                            item.label = "Preferred language"; item.key = "preferred"
                            root.preferredLanguageControl = item.control
                        }
                    }
                }
            }
            Row {
                label: "Reverse target"; anchorId: "translator-reverse-language"
                separator: true
                editor: Component {
                    Loader {
                        sourceComponent: languageSelect
                        onLoaded: {
                            item.label = "Reverse target"; item.key = "reverse"
                            root.reverseLanguageControl = item.control
                        }
                    }
                }
            }
            Row {
                label: "Auto Reverse"; anchorId: "translator-auto-reverse"
                separator: true
                editor: Component {
                    Loader {
                        sourceComponent: runixCheckBoxComponent
                        function bindValue() { item.checked = Qt.binding(() => !!root.languages.auto_reverse) }
                        onLoaded: {
                            item.objectName = "translator-auto-reverse"
                            item.text = "Use the reverse target when the source matches the preferred language."
                            item.Accessible.name = "Auto Reverse"
                            bindValue()
                            item.toggled.connect(() => {
                                root.saveLanguage("auto_reverse", item.checked)
                                bindValue()
                            })
                        }
                    }
                }
            }
        }
    }
    Component {
        id: languageSelect
        ColumnLayout {
            property string label: ""
            property string key: ""
            readonly property Item control: languageButton.item
            Loader {
                id: languageButton
                Layout.fillWidth: true
                sourceComponent: runixButtonComponent
                onLoaded: {
                    item.objectName = Qt.binding(() => parent.key === "source" ? "translator-source-language"
                        : parent.key === "preferred" ? "translator-preferred-language" : "translator-reverse-language")
                    item.text = Qt.binding(() => root.languageName(root.languages[parent.key], parent.key))
                    item.Accessible.name = Qt.binding(() => parent.label + ": " + item.text)
                    item.activeFocusChanged.connect(() => {
                        if (item.activeFocus && (item.focusReason === Qt.TabFocusReason
                                || item.focusReason === Qt.BacktabFocusReason)) root.reveal(parent)
                    })
                    item.enabled = Qt.binding(() => !root.info.busy
                        && (parent.key !== "reverse" || !!root.languages.auto_reverse))
                    item.clicked.connect(() => root.openLanguageChoice(parent.key))
                }
            }
        }
    }
    Component {
        id: providerRows
        ColumnLayout {
            spacing: 0
            Repeater {
                model: (root.info.providers || []).length
                delegate: Row {
                    id: providerRow
                    required property int index
                    readonly property var modelData: (root.info.providers || [])[index] || ({})
                    label: modelData.name
                    anchorId: index === 0 ? "translator-providers" : ""
                    separator: index > 0
                    errorText: root.providerErrorID === modelData.id ? root.info.error || "" : ""
                    editor: Component {
                        RowLayout {
                            spacing: runixControlStyle.formColumnGap
                            ImmediateToggle {
                                controlID: "translator-provider-" + providerRow.modelData.id
                                label: "Enable"
                                accessibleName: providerRow.modelData.name + ": Enable"
                                value: !!providerRow.modelData.enabled
                                available: !!providerRow.modelData.enabled || !!providerRow.modelData.available
                                action: "set_provider_enabled"
                                valueKey: "enabled"
                                provider: providerRow.modelData.id
                            }
                            ImmediateToggle {
                                controlID: "translator-provider-route-" + providerRow.modelData.id
                                label: "Use proxy"
                                accessibleName: providerRow.modelData.name + ": Use proxy"
                                value: providerRow.modelData.saved_route
                                routeChoice: true
                                action: "set_provider_route"
                                valueKey: "route"
                                provider: providerRow.modelData.id
                            }
                            Item { Layout.fillWidth: true }
                        }
                    }
                }
            }
        }
    }
    property string defaultProviderName: {
        const value = (info.providers || []).find(p => p.id === info.default_provider)
        if (value) return (value.name || value.id) + (value.available ? "" : " (Unavailable)")
        return info.default_provider || "None"
    }
    function languageName(id, field) {
        const value = languageOption(field, id)
        return value ? value.name + (value.code ? " (" + value.code + ")" : "") : id || "Unavailable"
    }
    Loader {
        id: sourceChoicePopup
        anchors.fill: root
        sourceComponent: runixSearchableChoiceComponent
        onLoaded: {
            item.objectName = "translator-source-choice"
            item.title = "Choose source language"
            item.allowed = Qt.binding(() => root.interactionActive && !root.info.busy)
            item.visible = Qt.binding(() => root.interactionActive)
            item.snapshot = Qt.binding(() => root.choiceSnapshot("source"))
            item.currentId = Qt.binding(() => String(root.languages.source || ""))
            item.contextKey = "translator-settings-source"
            item.fallbackFocus = root.actionFocusControl
        }
    }
    Connections {
        target: sourceChoicePopup.item
        function onFilterRequested(query) { root.sendChoice("source", "filter", {query: query}) }
        function onChosen(id, generation) {
            root.sendChoice("source", "choose", {id: id, generation: generation})
            root.chooseLanguage(id)
        }
    }
    Loader {
        id: targetChoicePopup
        anchors.fill: root
        sourceComponent: runixSearchableChoiceComponent
        onLoaded: {
            item.objectName = "translator-target-choice"
            item.title = Qt.binding(() => root.languageChoiceField === "preferred"
                ? "Choose preferred language" : "Choose reverse target language")
            item.allowed = Qt.binding(() => root.interactionActive && !root.info.busy)
            item.visible = Qt.binding(() => root.interactionActive)
            item.snapshot = Qt.binding(() => root.choiceSnapshot(root.languageChoiceField))
            item.currentId = Qt.binding(() => String(root.languages[root.languageChoiceField] || ""))
            item.contextKey = Qt.binding(() => "translator-settings-" + root.languageChoiceField)
            item.fallbackFocus = root.actionFocusControl
        }
    }
    Connections {
        target: targetChoicePopup.item
        function onFilterRequested(query) { root.sendChoice(root.languageChoiceField, "filter", {query: query}) }
        function onChosen(id, generation) {
            root.sendChoice(root.languageChoiceField, "choose", {id: id, generation: generation})
            root.chooseLanguage(id)
        }
    }
}
