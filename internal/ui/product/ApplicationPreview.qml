import QtQuick

Item {
    id: root
    property var preview: null
    property var owner: null
    property double sequence: 0
    readonly property Item focusControl: document.item ? document.item.focusControl : null
    property var valueControls: ({})
    readonly property var fields: preview ? preview.fields || [] : []
    readonly property var rows: {
        const values = fields.slice()
        for (const action of preview ? preview.actions || [] : []) {
            for (const part of ["id", "exec"]) {
                if (!action[part]) continue
                const label = ({id: "ID", exec: "Launch Command"})[part]
                values.push({id: "action:" + action.id + ":" + part, label: label,
                    value: action[part], copy_label: "Copy " + label,
                    section: "Desktop Action · " + action.id + " · " + action.name})
            }
        }
        return values
    }
    readonly property bool operationBusy: !!owner && (!!owner.launchInfo.busy || !!owner.applicationPreviewInfo.busy)
    readonly property var actions: (preview ? [
        {id: "launch", label: "Launch Application", semantic: "open",
            enabled: !operationBusy, busy: operationBusy},
        {id: "reveal", label: "Show Desktop File in File Manager", semantic: "folder",
            enabled: !operationBusy, busy: operationBusy}
    ] : []).concat(rows.map(row => ({id: "copy:" + row.id,
        label: row.copy_label, semantic: "copy", group: row.section, enabled: true, busy: false}))).concat(
            preview ? [{id: "copy:all", label: "Copy All Details", semantic: "copy", group: "Copy",
                enabled: true, busy: false}] : [])
    function field(id) { return fields.find(value => value.id === id) || {value: ""} }
    function requestCopy(id) {
        if (!owner) return false
        const descriptor = owner.contextActions.find(action => action.id === "copy:" + id)
        return !!descriptor && owner.dispatchContextAction(descriptor, owner.actionContextKey)
    }
    function dispatch(actionID) {
        if (!owner || !actions.some(action => action.id === actionID)) return false
        if (actionID === "launch" || actionID === "reveal")
            return owner.operateApplicationPreview(actionID, sequence)
        return owner.copyApplicationPreview(actionID.slice(5), sequence)
    }
    function textProperties(field, label) {
        return {text: field.value, label: label, valueID: field.id, copyEnabled: true,
            copyLabel: field.copy_label || "Copy " + field.label}
    }
    function connectText(item, id) {
        item.editor.objectName = "application-preview-value-" + id
        valueControls[id] = item.editor
        if (item.copyControl) item.copyControl.objectName = "application-preview-copy-" + id
        item.copyRequested.connect((value, valueID) => root.requestCopy(valueID))
    }
    function inspect() {
        const view = document.item ? document.item.scrollView : null
        return {field_ids: rows.slice(0, 48).map(row => row.id), scroll: view ? view.contentY : 0,
            content_height: view ? view.contentHeight : 0, viewport_height: view ? view.height : 0,
            selection: rows.slice(0, 48).filter(row => !!valueControls[row.id]).map(row => {
                const editor = valueControls[row.id]
                return {id: row.id, cursor: editor.cursorPosition, start: editor.selectionStart,
                    end: editor.selectionEnd, focused: editor.activeFocus}
            })}
    }
    Loader {
        id: document
        anchors.fill: parent
        active: root.preview !== null
        sourceComponent: runixDetailViewComponent
        onLoaded: Qt.callLater(function() {
            if (!document.item || !root.preview) return
            const content = document.item.contentItem
            header.createObject(content)
            description.createObject(content)
            keywords.createObject(content)
            desktopEntry.createObject(content)
            desktopActions.createObject(content)
        })
    }
    Component {
        id: header
        Loader {
            width: parent.width
            height: item ? item.implicitHeight : 0
            sourceComponent: runixDetailHeaderComponent
            onLoaded: {
                item.title = Qt.binding(() => root.field("name").value)
                item.subtitle = Qt.binding(() => root.field("generic-name").value !== root.field("name").value
                    ? root.field("generic-name").value : "")
                item.artwork = Qt.binding(() => root.preview ? root.preview.icon : "")
                item.copyEnabled = true
                item.titleValueID = "name"
                item.subtitleValueID = "generic-name"
                item.titleCopyLabel = "Copy Application Name"
                item.subtitleCopyLabel = "Copy Generic Name"
                item.titleEditor.objectName = "application-preview-value-name"
                item.subtitleEditor.objectName = "application-preview-value-generic-name"
                root.valueControls.name = item.titleEditor
                root.valueControls["generic-name"] = item.subtitleEditor
                if (item.titleCopyControl) item.titleCopyControl.objectName = "application-preview-copy-name"
                if (item.subtitleCopyControl)
                    item.subtitleCopyControl.objectName = "application-preview-copy-generic-name"
                item.copyRequested.connect((value, id) => root.requestCopy(id))
            }
        }
    }
    Component {
        id: description
        Loader {
            width: parent.width
            height: visible && item ? item.implicitHeight : 0
            visible: !!root.field("comment").value && root.field("comment").value !== root.field("name").value
                && root.field("comment").value !== root.field("generic-name").value
            sourceComponent: runixDetailTextComponent
            onLoaded: {
                Object.assign(item, root.textProperties(root.field("comment"), ""))
                root.connectText(item, "comment")
            }
        }
    }
    Component {
        id: desktopEntry
        Loader {
            width: parent.width
            height: item ? item.implicitHeight : 0
            sourceComponent: runixDetailSectionComponent
            onLoaded: {
                item.heading = "Desktop Entry"
                for (const field of root.fields.filter(value => value.section === "Desktop Entry"))
                    technicalField.createObject(item.contentItem, {field: field})
            }
        }
    }
    Component {
        id: technicalField
        Loader {
            required property var field
            width: parent.width
            height: item ? item.implicitHeight : 0
            sourceComponent: runixDetailTextComponent
            onLoaded: {
                Object.assign(item, root.textProperties(field, field.label))
                item.technical = !["terminal", "dbus"].includes(field.id)
                root.connectText(item, field.id)
            }
        }
    }
    Component {
        id: desktopActions
        Loader {
            width: parent.width
            height: visible && item ? item.implicitHeight : 0
            visible: !!root.preview && (root.preview.actions || []).length > 0
            sourceComponent: runixDetailSectionComponent
            onLoaded: {
                item.heading = "Desktop Actions"
                for (const action of root.preview ? root.preview.actions || [] : [])
                    declaredAction.createObject(item.contentItem, {action: action})
            }
        }
    }
    Component {
        id: declaredAction
        Column {
            required property var action
            width: parent.width
            spacing: runixControlStyle.formRowSpacing
            Loader {
                width: parent.width
                height: item ? item.implicitHeight : 0
                sourceComponent: runixDetailDividerComponent
            }
            Row {
                width: parent.width
                spacing: runixControlStyle.spacing
                Loader {
                    id: artwork
                    visible: !!action.icon
                    width: visible ? runixControlStyle.resultIconSize : 0
                    height: width
                    sourceComponent: visible ? runixIconComponent : null
                    onLoaded: {
                        item.source = action.icon
                        item.size = runixControlStyle.resultIconSize
                    }
                }
                Text {
                    width: Math.max(0, parent.width - (artwork.visible ? artwork.width + parent.spacing : 0))
                    text: action.name || action.id
                    textFormat: Text.PlainText
                    wrapMode: Text.Wrap
                    color: runixControlStyle.text
                    font.family: Qt.application.font.family
                    font.pointSize: Qt.application.font.pointSize
                    font.weight: Font.DemiBold
                }
            }
            Repeater {
                model: ["id", "exec"].map(part => root.rows.find(row =>
                    row.id === "action:" + action.id + ":" + part)).filter(value => !!value)
                delegate: Loader {
                    required property var modelData
                    width: parent.width
                    height: item ? item.implicitHeight : 0
                    sourceComponent: runixDetailTextComponent
                    onLoaded: {
                        Object.assign(item, root.textProperties(modelData, modelData.label))
                        item.technical = true
                        root.connectText(item, modelData.id)
                    }
                }
            }
        }
    }
    Component {
        id: keywords
        Loader {
            width: parent.width
            height: visible && item ? item.implicitHeight : 0
            visible: !!root.field("keywords").value
            sourceComponent: runixDetailSectionComponent
            onLoaded: {
                item.heading = "Keywords"
                const field = root.field("keywords")
                const text = runixDetailTextComponent.createObject(item.contentItem,
                    Object.assign({width: Qt.binding(() => item.contentItem.width)}, root.textProperties(field, "")))
                root.connectText(text, "keywords")
            }
        }
    }
}
