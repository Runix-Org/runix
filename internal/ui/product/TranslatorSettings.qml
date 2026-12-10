import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

Item {
    id: root
    property alias contentItem: scroller.contentItem
    property var info: ({revision: 0, busy: true, providers: [], languages: {preferredLanguages: [], choices: []}})
    property bool interactionActive: false
    property string providerErrorID: ""
    property Item defaultProviderControl: null
    property var preferredEdit: null
    property int preferredSaveToken: 0
    property Item preferredEditor: null
    readonly property Item actionFocusControl: defaultProviderControl
    readonly property bool choicePopupActive: !!defaultProviderControl && defaultProviderControl.popup.opened
        || !!preferredEditor && preferredEditor.pickerOpen
    readonly property var contextActions: []
    readonly property var inspection: ({controls: ["translator-default-provider", "translator-auto-translate",
        "translator-preferred-languages", "preferred-add", "preferred-language-picker",
        "translator-providers", "translator-settings-status"].concat(
            (info.languages.preferredLanguages || []).reduce((ids, id) => ids.concat(["preferred-" + id + "-up",
                "preferred-" + id + "-down", "preferred-" + id + "-remove"]), []),
            (info.providers || []).reduce((ids, provider) => ids.concat(["translator-provider-" + provider.id,
                "translator-provider-route-" + provider.id]), []))})

    function inspect() {
        return {busy: !!info.busy, error: info.error || "",
            settings: {default_provider: info.default_provider || "", auto_translate: !!info.auto_translate,
                preferred_languages: (info.languages.preferredLanguages || []).slice(),
                providers: (info.providers || []).map(provider => ({id: provider.id, enabled: !!provider.enabled,
                    admitted: !!provider.admitted, saved_route: provider.saved_route || "",
                    route_label: provider.effective_route || "Unavailable", route_reason: provider.route_reason || "",
                    route_anchor: provider.route_anchor || "",
                    evidence: provider.last_check || provider.admission || "Not checked", reason: provider.reason || ""}))},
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
        if (info.busy || !preferredEdit) return
        if (preferredSaveToken) {
            preferredEdit.complete(preferredSaveToken, info.languages.preferredLanguages || [], info.error || "")
            preferredSaveToken = 0
        } else if (!preferredEdit.pending) {
            preferredEdit.refresh(info.languages.preferredLanguages || [])
        }
    }
    function savePreferredLanguages(value, token) {
        if (!interactionActive || info.busy) return
        preferredSaveToken = token
        send({action: "set_preferred_languages", preferredLanguages: value})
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
    property string defaultProviderName: {
        const value = (info.providers || []).find(p => p.id === info.default_provider)
        if (value) return (value.name || value.id) + (value.available ? "" : " (Unavailable)")
        return info.default_provider || "None"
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
        id: preferredChoiceBridge
        property Item bridgeItem: null
        onItemAdded: (index, item) => { bridgeItem = item }
        model: translationSettingsPreferredChoices
        delegate: Item {
            readonly property var snapshot: JSON.parse(model.snapshot)
            function filter(query) { model.command = JSON.stringify({action: "filter", query: query}) }
            function choose(id, generation) { model.command = JSON.stringify({action: "choose", id: id, generation: generation}) }
        }
    }
    Repeater {
        id: operationBridge
        property Item bridgeItem: null
        onItemAdded: (index, item) => { bridgeItem = item }
        model: translationSettingsPreferredOperations
        delegate: Item {
            readonly property var snapshot: JSON.parse(model.snapshot)
            function apply(action, id, current, index) {
                model.command = JSON.stringify({action: action, id: id, current: current, index: index})
            }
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
    Connections {
        target: root.preferredEdit
        function onCommitRequested(value, token) { root.savePreferredLanguages(value, token) }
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
                onLoaded: { item.contentComponent = generalRows }
            }
            Loader {
                Layout.fillWidth: true
                Layout.maximumWidth: runixControlStyle.settingsGroupMaxWidth
                Layout.minimumWidth: 0
                sourceComponent: runixOrderedLanguageEditorComponent
                onLoaded: {
                    root.preferredEditor = item
                    item.objectName = "translator-preferred-languages"
                    item.anchorId = "translator-preferred-languages"
                    item.busy = Qt.binding(() => root.info.busy)
                    item.languages = Qt.binding(() => root.info.languages.choices || [])
                    item.choiceView = Qt.binding(() => preferredChoiceBridge.bridgeItem)
                    item.operationView = Qt.binding(() => operationBridge.bridgeItem)
                    root.preferredEdit = runixSettingsEditComponent.createObject(root, {
                        committedValue: root.info.languages.preferredLanguages || []})
                    item.editState = Qt.binding(() => root.preferredEdit)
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
                        sourceComponent: runixComboBoxComponent
                        onLoaded: {
                            root.defaultProviderControl = item
                            item.objectName = "translator-default-provider"
                            item.Accessible.name = "Default provider"
                            item.model = Qt.binding(() => providerChoiceBridge.bridgeItem.snapshot.rows
                                .filter(choice => choice.available))
                            item.textRole = "name"; item.valueRole = "id"
                            item.enabled = Qt.binding(() => item.count > 0)
                            item.currentIndex = Qt.binding(() => item.model.findIndex(choice => choice.id === root.info.default_provider))
                            item.displayText = Qt.binding(() => root.defaultProviderName)
                            item.activated.connect(index => {
                                const choices = item.model
                                if (choices[index] && root.interactionActive && !root.info.busy)
                                    root.send({action: "set_default", provider: choices[index].id})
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
                        controlID: "translator-auto-translate"
                        accessibleName: "Auto Translate"
                        label: "Translate as you type."
                        value: !!root.info.auto_translate
                        action: "set_auto_translate"
                        valueKey: "autoTranslate"
                    }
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
                                label: "Enable"; accessibleName: providerRow.modelData.name + ": Enable"
                                value: !!providerRow.modelData.enabled
                                available: !!providerRow.modelData.enabled || !!providerRow.modelData.available
                                action: "set_provider_enabled"; valueKey: "enabled"
                                provider: providerRow.modelData.id
                            }
                            ImmediateToggle {
                                controlID: "translator-provider-route-" + providerRow.modelData.id
                                label: "Use proxy"; accessibleName: providerRow.modelData.name + ": Use proxy"
                                value: providerRow.modelData.saved_route; routeChoice: true
                                action: "set_provider_route"; valueKey: "route"
                                provider: providerRow.modelData.id
                            }
                            Item { Layout.fillWidth: true }
                        }
                    }
                }
            }
        }
    }
}
