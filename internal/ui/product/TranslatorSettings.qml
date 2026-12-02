import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

Item {
    id: root
    property alias contentItem: scroller.contentItem
    property var info: ({revision: 0, busy: true, providers: [], languages: {
        sourceLanguage: "", targetLanguage: "", reverseTargetLanguage: "", autoReverse: false}, integration: {}})
    property bool interactionActive: false
    property bool editorOpen: false
    property int draftRevision: 0
    property bool snapshotInitialized: false
    property int observedSaved: 0
    property int draftBaseRevision: 0
    property var draft: ({source: "", preferred: "", reverse: "", auto_reverse: false})
    property var draftBase: ({source: "", preferred: "", reverse: "", auto_reverse: false})
    property bool validationRevealed: false
    property bool submittingLanguages: false
    property string editorError: ""
    property Item languageSummaryControl: null
    property Item defaultProviderControl: null
    property Item sourceLanguageControl: null
    property Item preferredLanguageControl: null
    property Item reverseLanguageControl: null
    readonly property Item actionFocusControl: editorOpen ? sourceLanguageControl
        : languageSummaryControl || defaultProviderControl
    readonly property bool choicePopupActive: !!providerChoicePopup.item && providerChoicePopup.item.opened
        || !!sourceChoicePopup.item && sourceChoicePopup.item.opened
        || !!targetChoicePopup.item && targetChoicePopup.item.opened
    readonly property bool dirty: editorOpen && (draft.source !== (draftBase.source || "")
        || draft.preferred !== (draftBase.preferred || "") || draft.reverse !== (draftBase.reverse || "")
        || !!draft.auto_reverse !== !!draftBase.auto_reverse)
    readonly property string languageError: {
        const source = languageOption("source", draft.source)
        const preferred = languageOption("preferred", draft.preferred)
        const reverse = languageOption("reverse", draft.reverse)
        if (!source || !source.available) return source && source.reason ? source.reason : "Choose an available source language."
        if (!preferred || !preferred.available) return preferred && preferred.reason ? preferred.reason : "Choose an available preferred language."
        if (draft.auto_reverse && (!reverse || !reverse.available))
            return reverse && reverse.reason ? reverse.reason : "Choose an available reverse target."
        if (draft.auto_reverse && draft.preferred === draft.reverse)
            return "Choose different preferred and reverse languages, or turn off Auto Reverse."
        return ""
    }
    readonly property bool canSubmitLanguages: dirty && !info.busy && !languageError
    readonly property string actionRevision: JSON.stringify([info.revision, info.busy, editorOpen, draftRevision])
    readonly property var contextActions: editorOpen ? [
        {id: "save", label: "Submit", role: "primary", enabled: canSubmitLanguages, busy: info.busy}
    ] : []
    readonly property var inspection: ({editor_open: editorOpen, dirty: dirty,
        draft_revision: draftRevision, controls: ["translator-default-provider", "translator-auto-translate",
            "translator-languages", "translator-source-language", "translator-preferred-language",
            "translator-reverse-language", "translator-auto-reverse", "translator-providers",
            "translator-cloud", "translator-integration", "translator-settings-status",
            "translator-provider-choice", "translator-source-choice", "translator-target-choice"].concat(
                (info.providers || []).map(provider => "translator-provider-" + provider.id),
                (info.providers || []).map(provider => "translator-provider-notice-" + provider.id))})
    signal editorOpening()
    signal consentRequested(string target)
    function languageDraft(value) {
        return {source: value.sourceLanguage || "", preferred: value.targetLanguage || "",
            reverse: value.reverseTargetLanguage || "", auto_reverse: !!value.autoReverse}
    }
    function inspect() {
        return {editor_open: editorOpen, dirty: dirty, draft_revision: draftRevision, busy: !!info.busy,
            error: editorOpen ? editorError : info.error || "",
            language_error: editorOpen && validationRevealed ? languageError : "",
            settings: {default_provider: info.default_provider || "", auto_translate: !!info.auto_translate,
                languages: {sourceLanguage: info.languages.sourceLanguage || "", targetLanguage: info.languages.targetLanguage || "",
                    reverseTargetLanguage: info.languages.reverseTargetLanguage || "", autoReverse: !!info.languages.autoReverse},
                cloud_enabled: !!info.cloud_enabled,
                enabled_provider_ids: (info.providers || []).filter(provider => !!provider.enabled).map(provider => provider.id),
                providers: (info.providers || []).map(provider => ({id: provider.id, enabled: !!provider.enabled,
                    admitted: !!provider.admitted, route_label: provider.effective_route || "Unavailable",
                    evidence: provider.last_check || provider.admission || "Not checked", reason: provider.reason || ""}))},
            draft: editorOpen ? {sourceLanguage: draft.source || "", targetLanguage: draft.preferred || "",
                reverseTargetLanguage: draft.reverse || "", autoReverse: !!draft.auto_reverse} : null,
            controls: inspection.controls}
    }
    function send(payload, revision) {
        const row = commands.itemAt(0)
        if (row) row.send(Object.assign({revision: revision === undefined ? info.revision : revision}, payload))
    }
    function updateSnapshot(snapshot) {
        info = snapshot
        if (editorOpen && submittingLanguages && !info.busy) {
            editorError = info.error || ""
            submittingLanguages = false
        }
        if (!snapshotInitialized) {
            observedSaved = Number(info.language_saved || 0)
            snapshotInitialized = true
        }
        if (!editorOpen) {
            draft = languageDraft(info.languages || ({}))
            draftBase = Object.assign({}, draft)
            draftBaseRevision = Number(info.revision || 0)
        }
        if (Number(info.language_saved || 0) > observedSaved) {
            observedSaved = Number(info.language_saved || 0)
            editorOpen = false
            validationRevealed = false
            draft = languageDraft(info.languages || ({}))
            draftBase = Object.assign({}, draft)
            draftBaseRevision = Number(info.revision || 0)
            draftRevision++
        }
    }
    function openEditor() {
        if (info.busy || !interactionActive || editorOpen) return false
        editorOpening()
        draft = languageDraft(info.languages || ({}))
        draftBase = Object.assign({}, draft)
        draftBaseRevision = Number(info.revision || 0)
        validationRevealed = false
        editorError = ""
        editorOpen = true
        draftRevision++
        Qt.callLater(function() {
            if (editorOpen && sourceLanguageControl) {
                sourceLanguageControl.forceActiveFocus()
                reveal(sourceLanguageControl)
            }
        })
        return true
    }
    function closeEditor() {
        if (info.busy) return false
        editorOpen = false
        validationRevealed = false
        draft = languageDraft(info.languages || ({}))
        draftBase = Object.assign({}, draft)
        draftBaseRevision = Number(info.revision || 0)
        draftRevision++
        editorError = ""
        return true
    }
    function discardDraft() { return closeEditor() }
    function dispatchAction(id) {
        if (!interactionActive || info.busy) return false
        if (id === "save" && editorOpen) {
            validationRevealed = true
            if (!canSubmitLanguages) {
                const source = languageOption("source", draft.source)
                const preferred = languageOption("preferred", draft.preferred)
                const control = !source || !source.available ? sourceLanguageControl
                    : !preferred || !preferred.available ? preferredLanguageControl : reverseLanguageControl
                if (control) { control.forceActiveFocus(); reveal(control) }
                return false
            }
            editorError = ""
            submittingLanguages = true
            send({action: "submit_languages", sourceLanguage: draft.source, targetLanguage: draft.preferred,
                reverseTargetLanguage: draft.reverse, autoReverse: !!draft.auto_reverse}, draftBaseRevision)
            return true
        }
        return false
    }
    function chooseLanguage(id) {
        draft = Object.assign({}, draft, {[languageChoiceField]: id})
        validationRevealed = true
        draftRevision++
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
    function requestConsent(target) {
        if (!interactionActive || info.busy) return false
        consentRequested(target)
        send({action: "consent", provider: target === "cloud" ? "" : target,
            cloudEnabled: target === "cloud"})
        return true
    }
    function openProviderChoice() {
        if (!interactionActive || info.busy || !providerChoicePopup.item) return false
        return providerChoicePopup.item.open()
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
            Label {
                visible: !root.editorOpen
                text: "Translator"; font.pixelSize: runixControlStyle.titleSize; font.bold: true
            }
            Label {
                Layout.fillWidth: true
                visible: !root.editorOpen
                text: "Choose translation defaults and provider privacy settings. These settings never send sample text."
                color: runixControlStyle.secondary; wrapMode: Text.Wrap
            }
            Loader {
                Layout.fillWidth: true; Layout.maximumWidth: runixControlStyle.settingsGroupMaxWidth; Layout.minimumWidth: 0
                sourceComponent: runixSettingsSectionComponent
                onLoaded: {
                    item.title = Qt.binding(() => root.editorOpen ? "" : "General")
                    item.description = Qt.binding(() => root.editorOpen ? "" : "Set the default behavior for translation.")
                    item.contentComponent = generalRows
                }
            }
            Loader {
                visible: !root.editorOpen
                Layout.fillWidth: true; Layout.maximumWidth: runixControlStyle.settingsGroupMaxWidth; Layout.minimumWidth: 0
                sourceComponent: runixSettingsSectionComponent
                onLoaded: { item.title = "Providers"; item.description = "Enable providers independently. Enabling does not authorize or send text."; item.contentComponent = providerRows }
            }
            Loader {
                visible: !root.editorOpen
                Layout.fillWidth: true; Layout.maximumWidth: runixControlStyle.settingsGroupMaxWidth; Layout.minimumWidth: 0
                sourceComponent: runixSettingsSectionComponent
                onLoaded: { item.title = "Privacy & Integration"; item.description = "Control cloud translation and text integration."; item.contentComponent = privacyRows }
            }
            Label {
                objectName: "translator-settings-status"
                Layout.fillWidth: true
                visible: !!info.error && !editorOpen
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
    Component {
        id: generalRows
        ColumnLayout {
            spacing: 0
            Row {
                visible: !root.editorOpen
                label: "Default provider"; anchorId: "translator-default-provider"
                status: root.defaultProviderUnavailable ? "The saved default is unavailable. Choose an available provider; it will not be replaced automatically." : ""
                editor: Component {
                    Loader {
                        id: defaultProviderControl
                        objectName: "translator-default-provider-row"
                        sourceComponent: runixButtonComponent
                        onLoaded: {
                            root.defaultProviderControl = item
                            item.objectName = "translator-default-provider"
                            item.Accessible.name = "Default provider"
                            item.text = Qt.binding(() => root.defaultProviderName)
                            item.enabled = Qt.binding(() => !root.info.busy)
                            item.clicked.connect(() => root.openProviderChoice())
                        }
                    }
                }
            }
            Row {
                visible: !root.editorOpen
                label: "Auto Translate"; anchorId: "translator-auto-translate"
                description: "Translate automatically when you submit text."
                editor: Component {
                    Loader {
                        objectName: "translator-auto-translate-row"
                        sourceComponent: runixSwitchComponent
                        onLoaded: {
                            item.objectName = "translator-auto-translate"
                            item.Accessible.name = "Auto Translate"
                            item.checked = Qt.binding(() => !!root.info.auto_translate)
                            item.enabled = Qt.binding(() => !root.info.busy)
                            item.toggled.connect(() => root.send({action: "set_auto_translate", autoTranslate: item.checked}))
                        }
                    }
                }
            }
            Row {
                visible: !root.editorOpen
                label: "Languages"; anchorId: "translator-languages"
                description: "Source, preferred language and reverse translation defaults."
                status: root.languageName(root.info.languages.sourceLanguage, "source") + " → "
                    + root.languageName(root.info.languages.targetLanguage, "preferred")
                editor: Component {
                    Loader {
                        sourceComponent: runixButtonComponent
                        onLoaded: {
                            root.languageSummaryControl = item
                            item.objectName = "translator-languages"
                            item.text = "Configure"
                            item.enabled = Qt.binding(() => !root.info.busy && !root.editorOpen)
                            item.clicked.connect(() => root.openEditor())
                        }
                    }
                }
            }
            ColumnLayout {
                visible: root.editorOpen
                Layout.fillWidth: true; Layout.leftMargin: 16; Layout.rightMargin: 16
                Label {
                    Layout.fillWidth: true
                    text: "Submit saves all language defaults together. Back keeps the saved values."
                    color: runixControlStyle.secondary; wrapMode: Text.Wrap
                }
                Label {
                    id: languageFeedback
                    objectName: "translator-languages-error"
                    Layout.fillWidth: true
                    visible: text.length > 0
                    text: root.editorError || (root.validationRevealed ? root.languageError : "")
                    textFormat: Text.PlainText
                    color: runixControlStyle.error
                    wrapMode: Text.Wrap
                    onHeightChanged: if (visible) root.reveal(languageFeedback)
                }
                Loader {
                    Layout.fillWidth: true; sourceComponent: languageSelect
                    onLoaded: {
                        item.label = "Source language"; item.key = "source"; item.objectName = "translator-source-language-row"
                        root.sourceLanguageControl = item.control
                    }
                }
                Loader {
                    Layout.fillWidth: true; sourceComponent: languageSelect
                    onLoaded: {
                        item.label = "Preferred language"; item.key = "preferred"; item.objectName = "translator-preferred-language-row"
                        root.preferredLanguageControl = item.control
                    }
                }
                Loader {
                    Layout.fillWidth: true; sourceComponent: languageSelect
                    onLoaded: {
                        item.label = "Reverse target"; item.key = "reverse"; item.objectName = "translator-reverse-language-row"
                        root.reverseLanguageControl = item.control
                    }
                }
                Loader {
                    objectName: "translator-auto-reverse-loader"
                    sourceComponent: runixCheckBoxComponent
                    onLoaded: {
                        item.objectName = "translator-auto-reverse"
                        item.text = "Auto Reverse"
                        item.Accessible.name = "Auto Reverse"
                        item.checked = Qt.binding(() => !!root.draft.auto_reverse)
                        item.enabled = Qt.binding(() => root.editorOpen && !root.info.busy)
                        item.activeFocusChanged.connect(() => { if (item.activeFocus) root.reveal(item) })
                        item.toggled.connect(() => {
                            root.draft = Object.assign({}, root.draft, {auto_reverse: item.checked})
                            root.draftRevision++
                            root.validationRevealed = true
                        })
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
            Label { text: parent.label; color: runixControlStyle.secondary }
            Loader {
                id: languageButton
                Layout.fillWidth: true
                sourceComponent: runixButtonComponent
                onLoaded: {
                    item.objectName = Qt.binding(() => parent.key === "source" ? "translator-source-language"
                        : parent.key === "preferred" ? "translator-preferred-language" : "translator-reverse-language")
                    item.text = Qt.binding(() => root.languageName(root.draft[parent.key], parent.key))
                    item.Accessible.name = Qt.binding(() => parent.label + ": " + item.text)
                    item.activeFocusChanged.connect(() => { if (item.activeFocus) root.reveal(parent) })
                    item.enabled = Qt.binding(() => root.editorOpen && !root.info.busy
                        && (parent.key !== "reverse" || !!root.draft.auto_reverse))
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
                    description: (modelData.experimental ? "Experimental. " : "")
                        + (modelData.cloud ? "Cloud provider. " : "") + (modelData.reason || "")
                    status: "Admission: " + (modelData.admission || "No admission evidence saved")
                        + "\nLast explicit check: " + (modelData.last_check || "No check recorded")
                        + "\nEffective route: " + (modelData.effective_route || "Unavailable")
                    editor: Component {
                        ColumnLayout {
                            Loader {
                                sourceComponent: runixSwitchComponent
                                onLoaded: {
                                    item.objectName = "translator-provider-" + modelData.id
                                    item.text = "Enabled"
                                    item.Accessible.name = modelData.name + " enabled"
                                    item.checked = Qt.binding(() => !!modelData.enabled)
                                    item.enabled = Qt.binding(() => !root.info.busy
                                        && (!!modelData.enabled || !!modelData.available))
                                    item.toggled.connect(() => root.send({action: "set_provider_enabled",
                                        provider: modelData.id, enabled: item.checked}))
                                }
                            }
                            Loader {
                                visible: modelData.enabled && !!modelData.consent_required
                                sourceComponent: runixButtonComponent
                                onLoaded: {
                                    item.objectName = "translator-provider-notice-" + modelData.id
                                    item.text = modelData.available ? "Review provider notice" : "Provider unavailable"
                                    item.Accessible.name = item.text + " for " + modelData.name
                                    item.enabled = Qt.binding(() => !root.info.busy && !!modelData.available)
                                    item.clicked.connect(() => root.requestConsent(modelData.id))
                                }
                            }
                            RowLayout {
                                visible: !!modelData.terms_url || !!modelData.privacy_url
                                Repeater {
                                    model: ["Terms", "Privacy"]
                                    delegate: Loader {
                                        required property string modelData
                                        readonly property string linkURL: modelData === "Terms"
                                            ? providerRow.modelData.terms_url || "" : providerRow.modelData.privacy_url || ""
                                        visible: !!linkURL
                                        sourceComponent: runixButtonComponent
                                        onLoaded: {
                                            item.objectName = "translator-provider-" + modelData.toLowerCase() + "-" + providerRow.modelData.id
                                            item.text = modelData
                                            item.Accessible.name = Qt.binding(() => modelData + " for " + linkURL)
                                            item.clicked.connect(() => Qt.openUrlExternally(linkURL))
                                        }
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }
    }
    Component {
        id: privacyRows
        ColumnLayout {
            spacing: 0
            Row {
                label: "Cloud translation"; anchorId: "translator-cloud"
                description: "Cloud translation sends text to the selected provider."
                editor: Component {
                    Loader {
                        objectName: "translator-cloud-loader"
                        sourceComponent: runixSwitchComponent
                        onLoaded: {
                            item.objectName = "translator-cloud"
                            item.text = "Enabled"
                            item.Accessible.name = "Cloud translation enabled"
                            item.checked = Qt.binding(() => !!root.info.cloud_enabled)
                            item.enabled = Qt.binding(() => !root.info.busy || !!root.info.cloud_enabled)
                            item.toggled.connect(() => {
                                if (item.checked) root.requestConsent("cloud")
                                else root.send({action: "set_cloud_enabled", cloudEnabled: false})
                            })
                        }
                    }
                }
            }
            Row {
                objectName: anchorId
                label: "Text integration"; anchorId: "translator-integration"
                description: "Selection and paste-back support depends on desktop integration."
                status: root.info.integration && root.info.integration.available
                    ? "Available." : ((root.info.integration && root.info.integration.reason)
                        ? root.info.integration.reason + " Select text manually, then use Copy and Paste."
                        : "Selection and paste-back are unavailable. Select text manually, then use Copy and Paste.")
            }
        }
    }
    property bool defaultProviderUnavailable: !(info.providers || []).some(p => p.id === info.default_provider && p.available)
    property string defaultProviderName: {
        const value = (info.providers || []).find(p => p.id === info.default_provider)
        if (value) return (value.name || value.id) + (value.available ? "" : " (Unavailable)")
        return info.default_provider || "Unavailable"
    }
    function languageName(id, field) {
        const value = languageOption(field, id)
        return value ? value.name + (value.code ? " (" + value.code + ")" : "") : id || "Unavailable"
    }
    Loader {
        id: providerChoicePopup
        anchors.fill: root
        sourceComponent: runixSearchableChoiceComponent
        onLoaded: {
            item.objectName = "translator-provider-choice"
            item.title = "Choose default provider"
            item.allowed = Qt.binding(() => root.interactionActive && !root.info.busy)
            item.visible = Qt.binding(() => root.interactionActive)
            item.snapshot = Qt.binding(() => root.choiceSnapshot("provider"))
            item.currentId = Qt.binding(() => String(root.info.default_provider || ""))
            item.contextKey = "translator-settings-provider"
            item.fallbackFocus = root.defaultProviderControl
        }
    }
    Connections {
        target: providerChoicePopup.item
        function onFilterRequested(query) { root.sendChoice("provider", "filter", {query: query}) }
        function onChosen(id, generation) {
            root.sendChoice("provider", "choose", {id: id, generation: generation})
            root.send({action: "set_default", provider: id})
        }
    }
    Loader {
        id: sourceChoicePopup
        anchors.fill: root
        sourceComponent: runixSearchableChoiceComponent
        onLoaded: {
            item.objectName = "translator-source-choice"
            item.title = "Choose source language"
            item.allowed = Qt.binding(() => root.interactionActive && root.editorOpen && !root.info.busy)
            item.visible = Qt.binding(() => root.interactionActive && root.editorOpen)
            item.snapshot = Qt.binding(() => root.choiceSnapshot("source"))
            item.currentId = Qt.binding(() => String(root.draft.source || ""))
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
            item.allowed = Qt.binding(() => root.interactionActive && root.editorOpen && !root.info.busy)
            item.visible = Qt.binding(() => root.interactionActive && root.editorOpen)
            item.snapshot = Qt.binding(() => root.choiceSnapshot(root.languageChoiceField))
            item.currentId = Qt.binding(() => String(root.draft[root.languageChoiceField] || ""))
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
