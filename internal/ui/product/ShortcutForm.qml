import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

ScrollView {
    id: root
    property var info: ({active: false, instance: 0, revision: 0, dirty: false, busy: false,
        name: "", url: "", description: "", browser_id: "", private: false, choices: [],
        group_id: "", groups: [], groups_ready: false, group_hint: "",
        private_supported: false, private_hint: "", errors: ({}), first_invalid: "", completed: 0})
    property Item focusControl: nameField.item
    property bool interactionActive: false
    property int navigationSequence: 0
    signal navigationRequested(string route)
    property int observedInstance: -1
    property bool applyingSnapshot: false
    property bool resetTextForInstance: false
    property Item focusedField: null

    Repeater {
        id: commands
        model: shortcutFormState
        delegate: Item {
            readonly property var snapshot: JSON.parse(model.snapshot)
            onSnapshotChanged: root.updateSnapshot(snapshot)
            function send(action, values) {
                model.command = JSON.stringify(Object.assign({action: action,
                    instance: root.info.instance, revision: root.info.revision}, values || ({})))
            }
        }
    }
    function syncText(field, value) {
        if (!field) return
        if (resetTextForInstance) {
            field.text = ""
            field.text = value
        } else if (field.text !== value) field.text = value
    }
    function updateSnapshot(value) {
        const newInstance = Number(value.instance)
        const newlyActive = !!value.active && (!info.active || newInstance !== observedInstance)
        const previousSubmitSequence = Number(info.submit_sequence || 0)
        const submitSequence = Number(value.submit_sequence || 0)
        const storageFailed = !!value.errors.storage && (!info.errors.storage || !!info.busy)
        resetTextForInstance = newlyActive
        applyingSnapshot = true
        info = value
        if (newlyActive) Qt.callLater(function() { root.focusFirst() })
        if (value.active && submitSequence > previousSubmitSequence)
            Qt.callLater(function() { root.revealFirstInvalid() })
        if (value.active && storageFailed) Qt.callLater(function() { root.reveal(storageError) })
        observedInstance = newInstance
        applyingSnapshot = false
        resetTextForInstance = false
        const sequence = Number(value.navigation_sequence || 0)
        if (sequence > navigationSequence) {
            navigationSequence = sequence
            navigationRequested(value.navigation || "back")
        }
    }
    function request(action, values) {
        if (!commands.itemAt(0)) return false
        commands.itemAt(0).send(action, values || ({}))
        return true
    }
    function submit() {
        if (!info.active || info.busy || !commands.itemAt(0)) return false
        commands.itemAt(0).send("submit", values())
        return true
    }
    function values() {
        return {name: nameField.item ? nameField.item.text : info.name,
            url: urlField.item ? urlField.item.text : info.url,
            description: descriptionField.item ? descriptionField.item.text : info.description,
            group_id: info.group_id,
            browser_id: browserBox.item ? (browserBox.item.currentIndex >= 0
                ? info.choices[browserBox.item.currentIndex].id : info.browser_id) : info.browser_id,
            private: privateBox.item ? privateBox.item.checked : info.private}
    }
    function editDraft(groupID) {
        if (applyingSnapshot || !info.active || info.busy || !commands.itemAt(0)) return
        const draft = values()
        if (groupID !== undefined) draft.group_id = groupID
        commands.itemAt(0).send("edit", draft)
    }
    function focusFirst() {
        if (interactionActive && nameField.item) nameField.item.forceActiveFocus()
    }
    function reveal(control) {
        if (!control) return
        Qt.callLater(function() {
            const view = root.contentItem
            let target = control
            while (target.parent && target.parent !== content) target = target.parent
            if (target.parent !== content || target.height > view.height) target = control
            const point = target.mapToItem(view.contentItem, 0, 0)
            let y = view.contentY
            if (point.y < y) y = point.y
            else if (point.y + target.height > y + view.height)
                y = point.y + target.height - view.height
            view.contentY = Math.max(0, Math.min(y, Math.max(0, view.contentHeight - view.height)))
        })
    }
    function revealFirstInvalid() {
        if (!interactionActive) return
        const field = info.first_invalid
        const control = field === "name" ? nameField.item : field === "url" ? urlField.item
            : field === "description" ? descriptionField.item : field === "group" ? groupBox.item
            : field === "private" ? privateBox.item : null
        if (control && control.enabled) { control.forceActiveFocus(); reveal(control) }
    }
    function prepare(control, dropdown) {
        control.activeFocusChanged.connect(function() {
            if (control.activeFocus) {
                root.focusedField = control
                reveal(control)
            } else if (root.focusedField === control) root.focusedField = null
        })
        if (dropdown) control.popup.height = Qt.binding(function() {
            return Math.min(240, Math.max(100, root.height - 24), control.popup.contentItem.implicitHeight + 8)
        })
    }
    Component.onCompleted: Qt.callLater(function() {
        const order = [nameField.item, urlField.item, descriptionField.item, groupBox.item,
            browserBox.item, privateBox.item]
        for (let i = 0; i < order.length; ++i) {
            const control = order[i]
            if (!control) continue
            prepare(control, control === browserBox.item || control === groupBox.item)
            control.KeyNavigation.priority = KeyNavigation.BeforeItem
            control.KeyNavigation.tab = order[(i + 1) % order.length]
            control.KeyNavigation.backtab = order[(i + order.length - 1) % order.length]
        }
    })
    ScrollBar.vertical: runixScrollBarComponent.createObject(null)
    background: Item {}
    clip: true
    contentWidth: availableWidth
    contentHeight: content.implicitHeight + 8

    ColumnLayout {
        id: content
        x: 4; y: 4
        width: Math.max(0, root.availableWidth - root.effectiveScrollBarWidth - 8)
        spacing: runixControlStyle.formRowSpacing
        component FieldRow: GridLayout {
            id: row
            property string label: ""
            default property alias fields: fieldColumn.data
            Layout.fillWidth: true
            Layout.minimumWidth: 0
            onHeightChanged: {
                if (root.focusedField && root.focusedField.activeFocus) root.reveal(root.focusedField)
            }
            columns: width >= runixControlStyle.formLabelWidth
                + runixControlStyle.formColumnGap + runixControlStyle.formControlMinWidth ? 2 : 1
            columnSpacing: runixControlStyle.formColumnGap
            rowSpacing: runixControlStyle.spacing
            Label {
                text: row.label
                textFormat: Text.PlainText
                color: runixControlStyle.secondary
                wrapMode: Text.Wrap
                Layout.preferredWidth: row.columns === 2 ? runixControlStyle.formLabelWidth : -1
                Layout.fillWidth: row.columns === 1
                Layout.alignment: Qt.AlignTop
                Layout.topMargin: row.columns === 2 ? runixControlStyle.spacing : 0
            }
            ColumnLayout {
                id: fieldColumn
                Layout.fillWidth: true
                Layout.minimumWidth: 0
                spacing: runixControlStyle.spacing
            }
        }
        Loader {
            id: storageError
            Layout.fillWidth: true
            visible: !!root.info.errors.storage
            sourceComponent: runixFieldErrorComponent
            onLoaded: item.text = Qt.binding(function() { return root.info.errors.storage || "" })
        }
        FieldRow {
            label: "Name"
            Loader {
                id: nameField; objectName: "shortcut-form-name"
                Layout.fillWidth: true; sourceComponent: runixTextFieldComponent
                onLoaded: {
                    item.errorText = root.info.errors.name || ""
                    item.Accessible.name = "Name"
                    item.available = Qt.binding(() => !!root.info.active)
                    item.inputPending = Qt.binding(() => !!root.info.busy)
                    item.text = root.info.name
                    item.textChanged.connect(function() { root.editDraft() })
                }
                Connections {
                    target: root
                    function onInfoChanged() {
                        if (!nameField.item) return
                        root.syncText(nameField.item, root.info.name)
                        nameField.item.errorText = root.info.errors.name || ""
                    }
                }
            }
            Loader {
                Layout.fillWidth: true
                visible: !!root.info.errors.name
                sourceComponent: runixFieldErrorComponent
                onLoaded: item.text = Qt.binding(function() { return root.info.errors.name || "" })
            }
        }
        FieldRow {
            label: "URL"
            Loader {
                id: urlField; objectName: "shortcut-form-url"
                Layout.fillWidth: true; sourceComponent: runixTextFieldComponent
                onLoaded: {
                    item.Accessible.name = "URL"
                    item.errorText = root.info.errors.url || ""
                    item.available = Qt.binding(() => !!root.info.active)
                    item.inputPending = Qt.binding(() => !!root.info.busy)
                    root.syncText(item, root.info.url)
                    item.textChanged.connect(function() { root.editDraft() })
                }
                Connections {
                    target: root
                    function onInfoChanged() {
                        if (!urlField.item) return
                        root.syncText(urlField.item, root.info.url)
                        urlField.item.errorText = root.info.errors.url || ""
                    }
                }
            }
            Loader {
                Layout.fillWidth: true
                visible: !!root.info.errors.url
                sourceComponent: runixFieldErrorComponent
                onLoaded: item.text = Qt.binding(function() { return root.info.errors.url || "" })
            }
        }
        FieldRow {
            label: "Description"
            Loader {
                id: descriptionField; objectName: "shortcut-form-description"
                Layout.fillWidth: true; sourceComponent: runixTextFieldComponent
                onLoaded: {
                    item.Accessible.name = "Description"
                    item.errorText = root.info.errors.description || ""
                    item.available = Qt.binding(() => !!root.info.active)
                    item.inputPending = Qt.binding(() => !!root.info.busy)
                    root.syncText(item, root.info.description)
                    item.textChanged.connect(function() { root.editDraft() })
                }
                Connections {
                    target: root
                    function onInfoChanged() {
                        if (!descriptionField.item) return
                        root.syncText(descriptionField.item, root.info.description)
                        descriptionField.item.errorText = root.info.errors.description || ""
                    }
                }
            }
            Loader {
                Layout.fillWidth: true
                visible: !!root.info.errors.description
                sourceComponent: runixFieldErrorComponent
                onLoaded: item.text = Qt.binding(function() { return root.info.errors.description || "" })
            }
        }
        FieldRow {
            label: "Group"
            Loader {
                id: groupBox; objectName: "shortcut-form-group"
                property string catalogKey: ""
                Layout.fillWidth: true; sourceComponent: runixComboBoxComponent
                onLoaded: {
                    item.Accessible.name = "Group"
                    item.textRole = "label"
                    item.valueRole = "id"
                    item.available = Qt.binding(() => !!root.info.active && !!root.info.groups_ready)
                    item.inputPending = Qt.binding(() => !!root.info.busy)
                    item.activated.connect(function(index) {
                        if (index >= 0 && index < item.model.length) root.editDraft(item.model[index].id)
                    })
                    refresh()
                }
                function refresh() {
                    if (!item) return
                    const choices = root.info.groups || []
                    const key = JSON.stringify(choices)
                    if (catalogKey !== key) { catalogKey = key; item.model = choices }
                    item.currentIndex = choices.findIndex(function(choice) { return choice.id === root.info.group_id })
                    item.displayText = item.currentIndex >= 0 ? choices[item.currentIndex].label : "Unavailable"
                    item.Accessible.description = root.info.group_hint || ""
                }
                Connections { target: root; function onInfoChanged() { groupBox.refresh() } }
            }
            Loader {
                Layout.fillWidth: true
                visible: !!root.info.group_hint
                sourceComponent: runixFieldErrorComponent
                onLoaded: item.text = Qt.binding(function() { return root.info.group_hint || "" })
            }
        }
        FieldRow {
            label: "Open with"
            Loader {
                id: browserBox; objectName: "shortcut-form-browser"
                Layout.fillWidth: true; sourceComponent: runixComboBoxComponent
                onLoaded: {
                    item.Accessible.name = "Open with"
                    item.available = Qt.binding(() => !!root.info.active)
                    item.inputPending = Qt.binding(() => !!root.info.busy)
                    item.activated.connect(function(index) { root.editDraft() })
                    refresh()
                }
                function refresh() {
                    if (!item) return
                    item.model = root.info.choices.map(function(choice) { return choice.label })
                    item.currentIndex = root.info.choices.findIndex(function(choice) {
                        return choice.id === root.info.browser_id
                    })
                    item.displayText = item.currentIndex >= 0 ? item.model[item.currentIndex] : "Unavailable"
                }
                Connections { target: root; function onInfoChanged() { browserBox.refresh() } }
            }
            Label {
                objectName: "shortcut-browser-guidance"
                Layout.fillWidth: true
                visible: !!root.info.browser_hint
                text: root.info.browser_hint || ""
                textFormat: Text.PlainText
                wrapMode: Text.Wrap
                color: runixControlStyle.secondary
            }
        }
        FieldRow {
            label: "Private"
            Loader {
                id: privateBox; objectName: "shortcut-form-private"
                Layout.fillWidth: true; sourceComponent: runixCheckBoxComponent
                onLoaded: {
                    item.text = "Open in a private window"
                    item.Accessible.name = "Private"
                    item.Accessible.description = root.info.private_hint || ""
                    item.available = Qt.binding(() => !!root.info.active && (root.info.private_supported || item.checked))
                    item.inputPending = Qt.binding(() => !!root.info.busy)
                    item.checked = root.info.private
                    item.checkedChanged.connect(function() { root.editDraft() })
                }
                Connections {
                    target: root
                    function onInfoChanged() {
                        if (!privateBox.item) return
                        privateBox.item.checked = root.info.private
                        privateBox.item.Accessible.description = root.info.private_hint || ""
                    }
                }
            }
            Label {
                objectName: "shortcut-private-guidance"
                Layout.fillWidth: true
                text: root.info.private_hint || ""
                visible: text.length > 0
                textFormat: Text.PlainText
                color: runixControlStyle.secondary
                wrapMode: Text.Wrap
            }
            Loader {
                Layout.fillWidth: true
                visible: !!root.info.errors.private
                sourceComponent: runixFieldErrorComponent
                onLoaded: item.text = Qt.binding(function() { return root.info.errors.private || "" })
            }
        }
        Loader {
            id: saveProgressDelay
            visible: false
            active: !!root.info.busy
            sourceComponent: runixControlStyle.progressDelay
        }
        Label {
            Layout.fillWidth: true
            visible: !!saveProgressDelay.item && saveProgressDelay.item.elapsed
            text: "Saving…"
            textFormat: Text.PlainText
            color: runixControlStyle.secondary
        }
    }
}