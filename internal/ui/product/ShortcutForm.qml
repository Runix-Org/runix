import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

ScrollView {
    id: root
    property var info: ({active: false, instance: 0, revision: 0, dirty: false, busy: false,
        name: "", url: "", description: "", browser_id: "", private: false, choices: [],
        private_supported: false, private_hint: "", errors: ({}), first_invalid: "", completed: 0})
    property Item focusControl: nameField.item
    property Item footerControl: null
    property bool interactionActive: false
    property int navigationSequence: 0
    signal navigationRequested(string route)
    property int observedRevision: -1
    property int observedInstance: -1
    property bool applyingSnapshot: false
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
    function updateSnapshot(value) {
        const newInstance = Number(value.instance)
        const newRevision = Number(value.revision)
        const newlyActive = !!value.active && (!info.active || newInstance !== observedInstance)
        const previousInvalid = info.first_invalid
        const previousErrors = JSON.stringify(info.errors || ({}))
        applyingSnapshot = true
        info = value
        if (newlyActive) Qt.callLater(function() { root.focusFirst() })
        const invalidChanged = value.first_invalid !== previousInvalid
            || JSON.stringify(value.errors || ({})) !== previousErrors
        if (value.active && (invalidChanged || newRevision !== observedRevision))
            Qt.callLater(function() { root.revealFirstInvalid() })
        observedInstance = newInstance
        observedRevision = newRevision
        applyingSnapshot = false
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
            browser_id: browserBox.item ? (browserBox.item.currentIndex >= 0
                ? info.choices[browserBox.item.currentIndex].id : info.browser_id) : info.browser_id,
            private: privateBox.item ? privateBox.item.checked : info.private}
    }
    function editDraft() {
        if (applyingSnapshot || !info.active || info.busy || !commands.itemAt(0)) return
        commands.itemAt(0).send("edit", values())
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
            : field === "description" ? descriptionField.item : field === "private" ? privateBox.item : null
        if (control) { control.forceActiveFocus(); reveal(control) }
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
        const order = [nameField.item, urlField.item, descriptionField.item, browserBox.item, privateBox.item]
        for (let i = 0; i < order.length; ++i) {
            const control = order[i]
            if (!control) continue
            prepare(control, control === browserBox.item)
            control.KeyNavigation.priority = KeyNavigation.BeforeItem
            control.KeyNavigation.tab = i + 1 < order.length ? order[i + 1]
                : Qt.binding(function() { return root.footerControl })
            if (i > 0) control.KeyNavigation.backtab = order[i - 1]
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
        FieldRow {
            label: "Name"
            Loader {
                id: nameField; objectName: "shortcut-form-name"
                Layout.fillWidth: true; sourceComponent: runixTextFieldComponent
                onLoaded: {
                    item.Accessible.name = "Name"
                    item.errorText = root.info.errors.name || ""
                    item.enabled = Qt.binding(function() { return root.info.active && !root.info.busy })
                    item.text = root.info.name
                    item.textChanged.connect(function() { root.editDraft() })
                }
                Connections {
                    target: root
                    function onInfoChanged() {
                        if (!nameField.item) return
                        nameField.item.text = root.info.name
                        nameField.item.errorText = root.info.errors.name || ""
                    }
                }
            }
            Label {
                Layout.fillWidth: true
                visible: !!root.info.errors.name
                text: root.info.errors.name || ""
                textFormat: Text.PlainText
                color: runixControlStyle.error
                wrapMode: Text.Wrap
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
                    item.enabled = Qt.binding(function() { return root.info.active && !root.info.busy })
                    item.text = root.info.url
                    item.textChanged.connect(function() { root.editDraft() })
                }
                Connections {
                    target: root
                    function onInfoChanged() {
                        if (!urlField.item) return
                        urlField.item.text = root.info.url
                        urlField.item.errorText = root.info.errors.url || ""
                    }
                }
            }
            Label {
                Layout.fillWidth: true
                visible: !!root.info.errors.url
                text: root.info.errors.url || ""
                textFormat: Text.PlainText
                color: runixControlStyle.error
                wrapMode: Text.Wrap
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
                    item.enabled = Qt.binding(function() { return root.info.active && !root.info.busy })
                    item.text = root.info.description
                    item.textChanged.connect(function() { root.editDraft() })
                }
                Connections {
                    target: root
                    function onInfoChanged() {
                        if (!descriptionField.item) return
                        descriptionField.item.text = root.info.description
                        descriptionField.item.errorText = root.info.errors.description || ""
                    }
                }
            }
            Label {
                Layout.fillWidth: true
                visible: !!root.info.errors.description
                text: root.info.errors.description || ""
                textFormat: Text.PlainText
                color: runixControlStyle.error
                wrapMode: Text.Wrap
            }
        }
        FieldRow {
            label: "Open with"
            Loader {
                id: browserBox; objectName: "shortcut-form-browser"
                Layout.fillWidth: true; sourceComponent: runixComboBoxComponent
                onLoaded: {
                    item.Accessible.name = "Open with"
                    item.enabled = Qt.binding(function() { return root.info.active && !root.info.busy })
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
                    item.enabled = Qt.binding(function() {
                        return root.info.active && !root.info.busy
                            && (root.info.private_supported || item.checked)
                    })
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
            Label {
                Layout.fillWidth: true
                visible: !!root.info.errors.private
                text: root.info.errors.private || ""
                textFormat: Text.PlainText
                color: runixControlStyle.error
                wrapMode: Text.Wrap
            }
        }
        Label {
            Layout.fillWidth: true
            visible: !!root.info.errors.storage
            text: root.info.errors.storage || ""
            textFormat: Text.PlainText
            color: runixControlStyle.error
            wrapMode: Text.Wrap
        }
        Label {
            Layout.fillWidth: true
            visible: root.info.busy
            text: "Saving…"
            textFormat: Text.PlainText
            color: runixControlStyle.secondary
        }
    }
}