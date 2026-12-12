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
                Layout.fillWidth: true; Layout.maximumWidth: runixControlStyle.settingsGroupMaxWidth; Layout.minimumWidth: 0
                sourceComponent: runixSettingsSectionComponent
                onLoaded: { item.title = "Providers"; item.contentComponent = providerRows }
            }
            Label {
                objectName: "translator-settings-status"
                Layout.fillWidth: true
                visible: !!info.error && !(root.preferredEdit && root.preferredEdit.errorText === info.error)
                text: root.providerErrorID && info.error ? ((info.providers || []).find(p => p.id === root.providerErrorID)?.name
                    || root.providerErrorID) + ": " + info.error : info.error || ""
                textFormat: Text.PlainText; color: runixControlStyle.error; wrapMode: Text.Wrap
            }
        }
    }
    component Row: Loader {
        id: settingsRow
        property string label: ""

        property string status: ""
        property string errorText: ""
        property string anchorId: ""

        property bool separator: false
        property Component editor: null
        Layout.fillWidth: true
        Layout.minimumWidth: 0
        sourceComponent: runixSettingsRowComponent
        onLoaded: {
            item.label = Qt.binding(() => settingsRow.label)

            item.status = Qt.binding(() => settingsRow.status)
            item.errorText = Qt.binding(() => settingsRow.errorText)
            item.anchorId = Qt.binding(() => settingsRow.anchorId)

            item.separator = Qt.binding(() => settingsRow.separator)
            item.editorComponent = Qt.binding(() => settingsRow.editor)
            item.revealRequested.connect(root.reveal)
        }
    }
    component ImmediateCheck: Loader {
        id: toggle
        property string controlID: ""
        property string accessibleName: ""
        property string label: ""
        property string action: ""
        property string valueKey: ""
        property string provider: ""
        property var value: false
        property bool available: true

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
            item.checkState = Qt.binding(() => editState.localValue === null ? Qt.PartiallyChecked
                : editState.localValue ? Qt.Checked : Qt.Unchecked)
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
                const setting = toggle.action === "set_provider_route" ? (value ? "global" : "direct") : value
                root.send({action: toggle.action, provider: toggle.provider, [toggle.valueKey]: setting})
            }
        }
        onLoaded: {
            item.objectName = Qt.binding(() => toggle.controlID)
            item.Accessible.name = Qt.binding(() => toggle.accessibleName)
            item.activeFocusChanged.connect(() => { if (item && item.activeFocus) root.reveal(item) })
            item.text = Qt.binding(() => toggle.label)
            item.enabled = Qt.binding(() => toggle.available)
            bindValue()
            item.toggled.connect(() => {
                if (root.interactionActive && !root.info.busy)
                    editState.activate(!!item.checked)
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

                editor: Component {
                    Loader {
                        id: defaultProviderControl
                        sourceComponent: runixComboBoxComponent
                        onLoaded: {
                            root.defaultProviderControl = item
                            item.objectName = "translator-default-provider"
                            item.Accessible.name = "Default provider"
                            item.model = Qt.binding(() => providerChoiceBridge.bridgeItem?.snapshot.rows || [])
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
                label: "Translation"; anchorId: "translator-auto-translate"
                separator: true
                editor: Component {
                    ImmediateCheck {
                        controlID: "translator-auto-translate"
                        accessibleName: label
                        label: "Translate as you type"
                        value: !!root.info.auto_translate
                        action: "set_auto_translate"
                        valueKey: "autoTranslate"
                    }
                }
            }
            Row {
                label: "Preferred languages"; separator: true
                status: "Languages are used in this order when choosing a target language automatically."
                errorText: root.preferredEdit ? root.preferredEdit.errorText : ""
                editor: Component {
                    Loader {
                        sourceComponent: runixOrderedLanguageEditorComponent
                        onLoaded: {
                            item.pickerHost = root
                            root.preferredEditor = item
                            item.objectName = "translator-preferred-languages"
                            item.busy = Qt.binding(() => root.info.busy)
                            item.languages = Qt.binding(() => root.info.languages.choices || [])
                            item.choiceView = Qt.binding(() => preferredChoiceBridge.bridgeItem)
                            item.operationView = Qt.binding(() => operationBridge.bridgeItem)
                            root.preferredEdit = runixSettingsEditComponent.createObject(root, {
                                committedValue: root.info.languages.preferredLanguages || []})
                            item.editState = Qt.binding(() => root.preferredEdit)
                        }
                    }
                }
            }
        }
    }
    Component {
        id: providerRows
        Loader {
            sourceComponent: runixSettingsTableComponent
            onLoaded: {
                item.headers = ["Provider", "Enabled", "Use proxy"]
                item.rowCount = Qt.binding(() => (root.info.providers || []).length)
                item.cell = providerCell
                item.helpText = "Use the proxy configured in General, or connect directly if none is configured."
            }
        }
    }
    Component {
        id: providerCell
        Loader {
            readonly property var providerData: (root.info.providers || [])[parent.rowIndex] || ({})
            readonly property bool routeColumn: parent.columnIndex === 2
            sourceComponent: parent.columnIndex === 0 ? providerName : providerCheck
        }
    }
    Component {
        id: providerName
        Label {
            text: parent.providerData.name || ""
            color: runixControlStyle.text
            textFormat: Text.PlainText
            wrapMode: Text.Wrap
        }
    }
    Component {
        id: providerCheck
        ImmediateCheck {
            readonly property var dataRow: parent.providerData
            readonly property bool routeColumn: parent.routeColumn
            controlID: (routeColumn ? "translator-provider-route-" : "translator-provider-") + dataRow.id
            accessibleName: dataRow.name + (routeColumn ? ": Use proxy" : ": Enabled")
            value: !routeColumn ? !!dataRow.enabled : dataRow.saved_route === "direct" ? false
                : dataRow.saved_route === "global" ? true : null
            readonly property string routeHint: !routeColumn || value !== null ? "" : dataRow.saved_route === "proxy"
                ? "Saved choice: require a proxy. Change this setting to replace it."
                : "Unknown saved route. Change this setting to replace it."
            id: providerControl
            onLoaded: item.Accessible.description = Qt.binding(() => routeHint)
            Loader {
                active: providerControl.routeHint.length > 0 && !!providerControl.item && providerControl.item.hovered
                sourceComponent: runixToolTipComponent
                onLoaded: {
                    item.parent = providerControl.item
                    item.text = providerControl.routeHint
                    item.open()
                }
            }
            available: !!dataRow.enabled || (!routeColumn && !!dataRow.available)
            action: routeColumn ? "set_provider_route" : "set_provider_enabled"
            valueKey: routeColumn ? "route" : "enabled"
            provider: dataRow.id
        }
    }
}
