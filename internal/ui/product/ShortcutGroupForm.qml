import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

ScrollView {
    id: root
    property var info: ({active: false, instance: 0, revision: 0, dirty: false, busy: false,
        name: "", icon: "folder", show_in_root: false, include_in_search: true, icons: [], picker_generation: "",
        editing: false, system: false, can_submit: false, errors: ({}), first_invalid: "", completed: 0})
    property Item focusControl: nameField.item
    property bool interactionActive: false
    property Item overlayParent: null
    property bool pickerAllowed: true
    property real pickerBottomInset: 0
    readonly property bool popupOpened: !!iconPicker.item && iconPicker.item.opened
    property bool applyingSnapshot: false
    property int observedInstance: -1
    property Item focusedField: null
    property string iconQuery: ""
    readonly property string title: info.editing ? "Edit Shortcut Group" : "Create Shortcut Group"

    Repeater {
        id: commands
        model: shortcutGroupFormState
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
        const newlyActive = !!value.active && (!info.active || Number(value.instance) !== observedInstance)
        const submitted = Number(value.submit_sequence || 0) > Number(info.submit_sequence || 0)
        const storageFailed = !!value.errors.storage && (!info.errors.storage || !!info.busy)
        applyingSnapshot = true
        info = value
        if (nameField.item) {
            if (newlyActive) nameField.item.text = ""
            if (nameField.item.text !== value.name) nameField.item.text = value.name
            nameField.item.errorText = value.errors.name || ""
        }
        if (rootCheckbox.item) rootCheckbox.item.checked = value.show_in_root
        if (searchCheckbox.item) searchCheckbox.item.checked = value.include_in_search
        observedInstance = Number(value.instance)
        applyingSnapshot = false
        if (newlyActive) Qt.callLater(() => root.focusFirst())
        if (value.active && submitted) Qt.callLater(() => root.revealFirstInvalid())
        if (value.active && storageFailed) Qt.callLater(() => root.reveal(storageError))
    }
    function request(action, values) {
        if (!commands.itemAt(0)) return false
        commands.itemAt(0).send(action, values || ({}))
        return true
    }
    function draft() {
        return {name: nameField.item ? nameField.item.text : info.name,
            icon: info.icon, show_in_root: rootCheckbox.item ? rootCheckbox.item.checked : info.show_in_root,
            include_in_search: searchCheckbox.item ? searchCheckbox.item.checked : info.include_in_search}
    }
    function changed(icon) {
        if (applyingSnapshot || !info.active || info.busy) return
        const value = draft()
        if (icon !== undefined) value.icon = icon
        request("edit", {draft: value})
    }
    function submit() { return info.active && !info.busy && request("submit") }
    function closePicker() {
        if (!popupOpened) return false
        iconPicker.item.close(true)
        return true
    }
    function iconRows() {
        const query = iconQuery.trim().toLocaleLowerCase()
        return (info.icons || []).filter(row => !query.length || row.name.toLocaleLowerCase().includes(query)
            || row.id.includes(query))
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
        const control = info.first_invalid === "name" ? nameField.item
            : info.first_invalid === "icon" ? iconButton.item : null
        if (control && control.enabled) { control.forceActiveFocus(); reveal(control) }
    }
    function inspect() {
        return {active: info.active, editing: info.editing, instance: info.instance,
            revision: info.revision, dirty: info.dirty, busy: info.busy, can_submit: info.can_submit,
            system: info.system, name: info.name, icon: info.icon, show_in_root: info.show_in_root,
            include_in_search: info.include_in_search, errors: info.errors, first_invalid: info.first_invalid,
            fields: {name: nameField.item ? nameField.item.text : "", icon: info.icon,
                show_in_root: rootCheckbox.item ? rootCheckbox.item.checked : false,
                include_in_search: searchCheckbox.item ? searchCheckbox.item.checked : false},
            picker: iconPicker.item ? iconPicker.item.inspect() : null}
    }
    Component.onCompleted: Qt.callLater(function() {
        const order = [nameField.item, iconButton.item, rootCheckbox.item, searchCheckbox.item]
        for (let index = 0; index < order.length; ++index) {
            const control = order[index]
            if (!control) continue
            control.activeFocusChanged.connect(function() {
                if (control.activeFocus) { root.focusedField = control; root.reveal(control) }
                else if (root.focusedField === control) root.focusedField = null
            })
            control.KeyNavigation.priority = KeyNavigation.BeforeItem
            control.KeyNavigation.tab = order[(index + 1) % order.length]
            control.KeyNavigation.backtab = order[(index + order.length - 1) % order.length]
        }
    })
    ScrollBar.vertical: runixScrollBarComponent.createObject(null)
    background: Item {}
    clip: true
    contentWidth: availableWidth
    contentHeight: content.implicitHeight + 8

    Loader {
        id: iconPicker
        parent: root.overlayParent || root
        anchors.fill: parent
        z: 60
        sourceComponent: runixSearchableChoiceComponent
        onLoaded: {
            item.objectName = "group-icon-choice"
            item.allowed = Qt.binding(() => root.info.active && !root.info.busy
                && root.interactionActive && root.pickerAllowed)
            item.visible = Qt.binding(() => root.info.active)
            item.currentId = Qt.binding(() => root.info.icon)
            item.snapshot = Qt.binding(() => ({generation: String(root.info.picker_generation || ""), query: root.iconQuery,
                rows: root.iconRows()}))
            item.contextKey = Qt.binding(() => String(root.info.instance) + ":" + root.info.revision)
            item.title = "Choose group icon"
            item.filterPlaceholder = "Search icons"
            item.fallbackFocus = iconButton.item
            item.bottomInset = Qt.binding(() => root.pickerBottomInset)
        }
    }
    Connections {
        target: iconPicker.item
        function onFilterRequested(query) { root.iconQuery = query }
        function onChosen(id, generation) {
            if (generation === String(root.info.picker_generation || "") && root.info.active && !root.info.busy
                    && root.interactionActive && root.pickerAllowed) root.changed(id)
        }
    }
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
            onLoaded: item.text = Qt.binding(() => root.info.errors.storage || "")
        }
        Label {
            Layout.fillWidth: true
            visible: root.info.system
            text: "General is the system group. Its name cannot change, but its icon and visibility can."
            textFormat: Text.PlainText
            color: runixControlStyle.secondary
            wrapMode: Text.Wrap
        }
        FieldRow {
            label: "Name"
            Loader {
                id: nameField
                objectName: "group-form-name"
                Layout.fillWidth: true
                sourceComponent: runixTextFieldComponent
                onLoaded: {
                    item.Accessible.name = "Name"
                    item.available = Qt.binding(() => !!root.info.active)
                    item.inputPending = Qt.binding(() => !!root.info.busy)
                    item.readOnly = Qt.binding(() => root.info.system)
                    item.text = root.info.name
                    item.errorText = root.info.errors.name || ""
                    item.textChanged.connect(() => root.changed())
                }
            }
            Loader {
                Layout.fillWidth: true
                visible: !!root.info.errors.name
                sourceComponent: runixFieldErrorComponent
                onLoaded: item.text = Qt.binding(() => root.info.errors.name || "")
            }
        }
        FieldRow {
            label: "Icon"
            Loader {
                id: iconButton
                objectName: "group-form-icon"
                Layout.fillWidth: true
                sourceComponent: runixButtonComponent
                onLoaded: {
                    item.Accessible.name = "Choose group icon"
                    item.text = Qt.binding(() => {
                        const selected = (root.info.icons || []).find(row => row.id === root.info.icon)
                        return selected ? selected.name : root.info.icon
                    })
                    item.iconName = Qt.binding(() => root.info.icon)
                    item.available = Qt.binding(() => !!root.info.active)
                    item.inputPending = Qt.binding(() => !!root.info.busy)
                    item.clicked.connect(() => iconPicker.item && iconPicker.item.open())
                }
            }
            Loader {
                Layout.fillWidth: true
                visible: !!root.info.errors.icon
                sourceComponent: runixFieldErrorComponent
                onLoaded: item.text = Qt.binding(() => root.info.errors.icon || "")
            }
        }
        FieldRow {
            label: "Visibility"
            Loader {
                id: rootCheckbox
                objectName: "group-form-root"
                Layout.fillWidth: true
                sourceComponent: runixCheckBoxComponent
                onLoaded: {
                    item.text = "Show in Root Search"
                    item.checked = root.info.show_in_root
                    item.available = Qt.binding(() => !!root.info.active)
                    item.inputPending = Qt.binding(() => !!root.info.busy)
                    item.checkedChanged.connect(() => root.changed())
                }
            }
            Label {
                Layout.fillWidth: true
                text: "Show shortcuts from this group in Root Search."
                textFormat: Text.PlainText
                color: runixControlStyle.secondary
                wrapMode: Text.Wrap
            }
            Loader {
                id: searchCheckbox
                objectName: "group-form-search"
                Layout.fillWidth: true
                sourceComponent: runixCheckBoxComponent
                onLoaded: {
                    item.text = "Include in Search Shortcuts"
                    item.checked = root.info.include_in_search
                    item.available = Qt.binding(() => !!root.info.active)
                    item.inputPending = Qt.binding(() => !!root.info.busy)
                    item.checkedChanged.connect(() => root.changed())
                }
            }
            Label {
                Layout.fillWidth: true
                text: "Show shortcuts from this group in Search Shortcuts."
                textFormat: Text.PlainText
                color: runixControlStyle.secondary
                wrapMode: Text.Wrap
            }
        }
    }
}
