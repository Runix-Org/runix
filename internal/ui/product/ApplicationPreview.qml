import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

Item {
    id: root
    property var preview: null
    property var owner: null
    readonly property Item focusControl: fieldsRepeater.count && fieldsRepeater.itemAt(0)
        ? fieldsRepeater.itemAt(0).valueControl : null
    property string focusedFieldID: ""
    readonly property var rows: {
        if (!preview) return []
        const values = (preview.fields || []).map(field => Object.assign({}, field,
            {icon: field.id === "name" ? preview.icon : "", group: field.section}))
        for (const action of preview.actions || []) {
            for (const part of ["name", "id", "exec"])
                values.push({id: "action:" + action.id + ":" + part,
                    label: ({name: "Name", id: "ID", exec: "Exec"})[part], value: action[part],
                    section: "Actions", group: "Actions · " + action.name,
                    icon: part === "name" ? action.icon : "", startsAction: part === "name"})
        }
        return values
    }
    readonly property var actions: rows.map(row => ({id: "copy:" + row.id,
        label: "Copy " + row.label, group: row.group, enabled: true, busy: false}))
    function requestCopy(id) {
        if (!owner) return false
        const descriptor = owner.contextActions.find(action => action.id === "copy:" + id)
        return !!descriptor && owner.dispatchContextAction(descriptor, owner.actionContextKey)
    }
    function dispatch(actionID) {
        const index = rows.findIndex(row => "copy:" + row.id === actionID)
        if (index < 0) return false
        const row = fieldsRepeater.itemAt(index)
        if (!row || !row.valueControl) return false
        const editor = row.valueControl
        const cursor = editor.cursorPosition
        const start = editor.selectionStart
        const end = editor.selectionEnd
        const scroll = scroller.contentItem.contentY
        editor.selectAll()
        editor.copy()
        if (start !== end) editor.select(cursor === start ? end : start, cursor === start ? start : end)
        else { editor.deselect(); editor.cursorPosition = cursor }
        scroller.contentItem.contentY = scroll
        Qt.callLater(function() { scroller.contentItem.contentY = scroll })
        return true
    }
    function reveal(item) {
        if (!item) return
        const view = scroller.contentItem
        const top = item.mapToItem(content, 0, 0).y + content.y
        const inset = runixControlStyle.spacing
        const height = Math.min(item.height, Math.max(0, scroller.availableHeight - 2 * inset))
        if (top - inset < view.contentY) view.contentY = Math.max(0, top - inset)
        else if (top + height + inset > view.contentY + scroller.availableHeight)
            view.contentY = Math.min(Math.max(0, view.contentHeight - scroller.availableHeight),
                top + height + inset - scroller.availableHeight)
    }
    function inspect() {
        return {field_ids: rows.slice(0, 48).map(row => row.id),
            scroll: scroller.contentItem.contentY, focused_field: focusedFieldID}
    }
    ScrollView {
        id: scroller
        anchors.fill: parent
        contentWidth: availableWidth
        rightPadding: effectiveScrollBarWidth
        clip: true
        ScrollBar.vertical: runixScrollBarComponent.createObject(null)
        ColumnLayout {
            id: content
            width: scroller.availableWidth
            spacing: runixControlStyle.formRowSpacing
            Repeater {
                id: fieldsRepeater
                model: root.rows
                delegate: ColumnLayout {
                    id: fieldRow
                    required property var modelData
                    required property int index
                    readonly property Item valueControl: valueText
                    readonly property bool startsSection: index === 0
                        || root.rows[index - 1].section !== modelData.section
                    Layout.fillWidth: true
                    Layout.minimumWidth: 0
                    Layout.topMargin: startsSection && index > 0 ? runixControlStyle.sectionSpacing
                        : modelData.startsAction ? runixControlStyle.spacing : 0
                    spacing: runixControlStyle.spacing
                    Label {
                        visible: fieldRow.startsSection
                        Layout.fillWidth: true
                        text: fieldRow.modelData.section
                        textFormat: Text.PlainText
                        font.pixelSize: runixControlStyle.settingsSectionSize
                        font.bold: true
                        color: runixControlStyle.secondary
                    }
                    GridLayout {
                        id: fieldGrid
                        Layout.fillWidth: true
                        Layout.minimumWidth: 0
                        columns: width >= runixControlStyle.formLabelWidth + runixControlStyle.formColumnGap
                            + runixControlStyle.formControlMinWidth + runixControlStyle.spacing + copyButton.width
                            + (artwork.visible ? artwork.width + runixControlStyle.spacing : 0) ? 2 : 1
                        columnSpacing: runixControlStyle.formColumnGap
                        rowSpacing: runixControlStyle.spacing
                        Label {
                            text: fieldRow.modelData.label
                            textFormat: Text.PlainText
                            color: runixControlStyle.secondary
                            wrapMode: Text.Wrap
                            Layout.preferredWidth: fieldGrid.columns === 2 ? runixControlStyle.formLabelWidth : -1
                            Layout.fillWidth: fieldGrid.columns === 1
                            Layout.alignment: Qt.AlignTop
                            Layout.topMargin: fieldGrid.columns === 2 ? valueText.topPadding : 0
                        }
                        RowLayout {
                            Layout.fillWidth: true
                            Layout.minimumWidth: 0
                            spacing: runixControlStyle.spacing
                            Loader {
                                id: artwork
                                visible: !!fieldRow.modelData.icon
                                Layout.preferredWidth: runixControlStyle.resultIconSize
                                Layout.preferredHeight: runixControlStyle.resultIconSize
                                Layout.alignment: Qt.AlignTop
                                sourceComponent: visible ? runixIconComponent : null
                                onLoaded: {
                                    item.source = fieldRow.modelData.icon
                                    item.size = runixControlStyle.resultIconSize
                                }
                            }
                            TextArea {
                                id: valueText
                                objectName: "application-preview-value-" + fieldRow.modelData.id
                                Layout.fillWidth: true
                                Layout.minimumWidth: 0
                                readOnly: true
                                selectByMouse: true
                                selectByKeyboard: true
                                activeFocusOnTab: true
                                wrapMode: TextEdit.Wrap
                                textFormat: TextEdit.PlainText
                                text: fieldRow.modelData.value
                                font.family: Qt.application.font.family
                                color: runixControlStyle.text
                                selectionColor: runixControlStyle.selectedFill
                                selectedTextColor: runixControlStyle.selectedText
                                background: Rectangle {
                                    color: "transparent"
                                    border.width: valueText.activeFocus ? 2 : 0
                                    border.color: runixControlStyle.focus
                                    radius: runixControlStyle.radius
                                }
                                Accessible.name: fieldRow.modelData.label
                                onActiveFocusChanged: if (activeFocus) {
                                    root.focusedFieldID = fieldRow.modelData.id
                                    root.reveal(valueText)
                                }
                            }
                            Loader {
                                id: copyButton
                                objectName: "application-preview-copy-" + fieldRow.modelData.id
                                Layout.alignment: Qt.AlignTop
                                sourceComponent: runixButtonComponent
                                onLoaded: {
                                    item.text = "Copy"
                                    item.Accessible.name = "Copy " + fieldRow.modelData.label
                                    item.clicked.connect(function() { root.requestCopy(fieldRow.modelData.id) })
                                    item.activeFocusChanged.connect(function() {
                                        if (!item.activeFocus) return
                                        root.focusedFieldID = fieldRow.modelData.id
                                        root.reveal(item)
                                    })
                                }
                            }
                        }
                    }
                }
            }
        }
    }
}
