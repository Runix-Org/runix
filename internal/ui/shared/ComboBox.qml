import QtQuick
import QtQuick.Controls
import QtQuick.Window

ComboBox {
    id: control
    implicitWidth: Math.max(120, contentItem.implicitWidth + 52)
    implicitHeight: Math.max(runixControlStyle.fieldHeight, contentItem.implicitHeight + 12)
    property bool searchable: false
    property string searchRole: ""
    property Item invokingFocusItem: null
    property string filterText: ""
    property int searchHighlight: -1
    property string searchHighlightIdentity: ""
    property var visibleModelIndices: []

    function modelText(index) {
        if (index < 0 || index >= count) return ""
        return textRole ? model[index][textRole] : model[index]
    }
    function rebuildVisibleModel() {
        const oldText = searchHighlightIdentity || modelText(searchHighlight)
        const viewportPosition = searchList.indexAt(1, 1)
        const viewportRow = viewportPosition >= 0 ? searchList.itemAtIndex(viewportPosition) : null
        const viewportIdentity = viewportRow ? modelText(viewportRow.modelData) : ""
        const viewportOffset = viewportRow ? viewportRow.y - searchList.contentY : 0
        const next = []
        const needle = filterText.trim().toLocaleLowerCase()
        for (let i = 0; i < count; ++i) {
            const text = searchRole ? model[i][searchRole] : modelText(i)
            if (String(text).toLocaleLowerCase().includes(needle)) next.push(i)
        }
        visibleModelIndices = next
        let keep = -1
        if (oldText) keep = next.find(index => modelText(index) === oldText)
        searchHighlight = keep >= 0 ? keep : next.length ? next[0] : -1
        if (viewportIdentity && popup.visible) {
            Qt.callLater(function() {
                const originalIndex = visibleModelIndices.find(index => modelText(index) === viewportIdentity)
                const rowIndex = visibleModelIndices.indexOf(originalIndex)
                const row = rowIndex >= 0 ? searchList.itemAtIndex(rowIndex) : null
                if (row) searchList.contentY = Math.max(0, row.y - viewportOffset)
            })
        }
    }
    onSearchHighlightChanged: searchHighlightIdentity = modelText(searchHighlight)
    function activateSearchIndex(index) {
        if (index < 0 || index >= count) return
        currentIndex = index
        popup.close()
        activated(index)
    }
    function moveSearchHighlight(delta) {
        if (!visibleModelIndices.length) return
        let position = visibleModelIndices.indexOf(searchHighlight)
        position = Math.max(0, Math.min(visibleModelIndices.length - 1, position + delta))
        searchHighlight = visibleModelIndices[position]
        searchList.positionViewAtIndex(position, ListView.Contain)
    }
    onCountChanged: if (searchable) rebuildVisibleModel()
    onModelChanged: if (searchable) rebuildVisibleModel()
    onFilterTextChanged: if (searchable) rebuildVisibleModel()

    contentItem: Item {
        implicitWidth: displayLabel.implicitWidth
        implicitHeight: displayLabel.implicitHeight
        Text {
            id: displayLabel
            anchors.fill: parent
            leftPadding: 12
            rightPadding: 28
            text: control.displayText
            textFormat: Text.PlainText
            font: control.font
            color: !control.enabled ? runixControlStyle.disabled : runixControlStyle.text
            verticalAlignment: Text.AlignVCenter
            elide: Text.ElideRight
            visible: !control.searchable || !control.popup.visible
        }
    }
    indicator: Loader {
        x: control.width - 24
        y: (control.height - height) / 2
        width: 16
        height: 16
        sourceComponent: runixIconComponent
        onLoaded: {
            item.name = "chevron-down"
            item.size = 16
            item.color = Qt.binding(() => control.enabled ? runixControlStyle.icon : runixControlStyle.disabled)
        }
    }
    background: Item {
        Rectangle {
            anchors.fill: parent
            anchors.margins: -2
            radius: runixControlStyle.radius + 2
            color: "transparent"
            border.width: runixControlStyle.focusVisible(control) ? 2 : 0
            border.color: runixControlStyle.focus
        }
        Rectangle {
            anchors.fill: parent
            radius: runixControlStyle.radius
            color: runixControlStyle.surface
            border.color: !control.enabled ? runixControlStyle.disabledBorder
                : control.hovered ? runixControlStyle.hoverBorder : runixControlStyle.fieldBorder
        }
    }
    delegate: ItemDelegate {
        id: row
        required property int index
        required property var model
        required property var modelData
        width: control.popup.width
        height: 36
        text: control.textRole ? model[control.textRole] : modelData
        highlighted: control.highlightedIndex === index
        contentItem: Text {
            text: row.text
            textFormat: Text.PlainText
            color: !row.enabled ? runixControlStyle.disabled : runixControlStyle.text
            verticalAlignment: Text.AlignVCenter
            leftPadding: 24
            rightPadding: 8
            elide: Text.ElideRight
        }
        background: Item {
            Rectangle {
                anchors.fill: parent
                color: row.highlighted ? runixControlStyle.selectedRow : "transparent"
            }
            Rectangle {
                anchors.fill: parent
                color: row.hovered && !row.highlighted && row.enabled ? runixControlStyle.hover : "transparent"
            }
            Loader {
                anchors.left: parent.left
                anchors.leftMargin: 8
                anchors.verticalCenter: parent.verticalCenter
                width: 16; height: 16
                active: row.index === control.currentIndex
                sourceComponent: runixIconComponent
                onLoaded: { item.name = "check"; item.size = 16; item.color = Qt.binding(() => row.enabled ? runixControlStyle.focus : runixControlStyle.disabled) }
            }
        }
    }
    popup: Popup {
        id: comboPopup
        y: control.height
        width: control.width
        implicitHeight: control.searchable
            ? filterField.height + runixControlStyle.spacing + Math.min(searchList.contentHeight, 8 * 36) + 8
            : contentItem.implicitHeight
        margins: runixControlStyle.spacing
        height: Math.min(implicitHeight, Math.max(0, control.Window.window.height - margins * 2))
        padding: 4
        onAboutToShow: {
            control.invokingFocusItem = control.Window.activeFocusItem
            if (control.searchable) {
                control.filterText = ""
                control.rebuildVisibleModel()
                control.searchHighlight = control.currentIndex
            }
        }
        onOpened: {
            if (!control.searchable) return
            filterField.item.forceActiveFocus()
            searchList.positionViewAtIndex(Math.max(0, control.visibleModelIndices.indexOf(control.searchHighlight)), ListView.Contain)
        }
        onClosed: {
            if (control.invokingFocusItem) control.invokingFocusItem.forceActiveFocus()
            control.invokingFocusItem = null
        }
        contentItem: Item {
            implicitHeight: control.searchable
                ? filterField.height + runixControlStyle.spacing + Math.min(searchList.contentHeight, 8 * 36) + 8
                : standardList.contentHeight
            ListView {
                id: standardList
                visible: !control.searchable
                anchors.fill: parent
                clip: true
                model: control.searchable || !comboPopup.visible ? null : control.delegateModel
                currentIndex: control.highlightedIndex
                ScrollBar.vertical: runixScrollBarComponent.createObject(null)
            }
            Loader {
                id: filterField
                objectName: "comboSearchFieldLoader"
                anchors.left: parent.left
                anchors.right: parent.right
                anchors.top: parent.top
                height: item ? item.implicitHeight : runixControlStyle.fieldHeight
                visible: control.searchable
                sourceComponent: runixTextFieldComponent
                onLoaded: {
                    item.objectName = "comboSearchField"
                    item.placeholderText = "Search"
                    item.Accessible.name = control.Accessible.name
                    item.Keys.pressed.connect(function(event) {
                        if (filterField.item.inputMethodComposing) return
                        if (event.key === Qt.Key_Down) { control.moveSearchHighlight(1); event.accepted = true }
                        else if (event.key === Qt.Key_Up) { control.moveSearchHighlight(-1); event.accepted = true }
                        else if (event.key === Qt.Key_Return || event.key === Qt.Key_Enter) {
                            control.activateSearchIndex(control.searchHighlight); event.accepted = true
                        } else if (event.key === Qt.Key_Escape) { control.popup.close(); event.accepted = true }
                    })
                }
                Connections {
                    target: filterField.item
                    function onTextEdited() { control.filterText = filterField.item.text }
                }
                Binding {
                    target: filterField.item
                    property: "text"
                    value: control.filterText
                    when: filterField.status === Loader.Ready
                }
            }
            ListView {
                id: searchList
                objectName: "comboSearchResults"
                visible: control.searchable
                anchors.left: parent.left
                anchors.right: parent.right
                anchors.top: parent.top
                anchors.topMargin: filterField.height + runixControlStyle.spacing
                anchors.bottom: parent.bottom
                clip: true
                model: control.searchable ? control.visibleModelIndices : null
                delegate: ItemDelegate {
                    id: searchRow
                    required property int modelData
                    width: searchList.width
                    height: 36
                    highlighted: control.searchHighlight === modelData
                    text: control.modelText(modelData)
                    onClicked: control.activateSearchIndex(modelData)
                    contentItem: Text {
                        text: searchRow.text
                        textFormat: Text.PlainText
                        color: runixControlStyle.text
                        verticalAlignment: Text.AlignVCenter
                        leftPadding: 24
                        rightPadding: 8
                        elide: Text.ElideRight
                    }
                    background: Item {
                        Rectangle {
                            anchors.fill: parent
                            color: searchRow.highlighted ? runixControlStyle.selectedRow : "transparent"
                        }
                        Rectangle {
                            anchors.fill: parent
                            color: searchRow.hovered && !searchRow.highlighted && searchRow.enabled
                                ? runixControlStyle.hover : "transparent"
                        }
                        Loader {
                            anchors.left: parent.left
                            anchors.leftMargin: 8
                            anchors.verticalCenter: parent.verticalCenter
                            width: 16; height: 16
                            active: searchRow.modelData === control.currentIndex
                            sourceComponent: runixIconComponent
                            onLoaded: { item.name = "check"; item.size = 16; item.color = Qt.binding(() => searchRow.enabled ? runixControlStyle.focus : runixControlStyle.disabled) }
                        }
                    }
                }
                ScrollBar.vertical: runixScrollBarComponent.createObject(null)
            }
        }
        background: Rectangle {
            color: runixControlStyle.popup
            border.color: runixControlStyle.popupBorder
            border.width: 1
            radius: runixControlStyle.radius
        }
    }
    Keys.onPressed: event => {
        if (!searchable || filterField.item && filterField.item.inputMethodComposing) return
        if (event.key === Qt.Key_Down || event.key === Qt.Key_Up) {
            if (!popup.visible) popup.open()
            else moveSearchHighlight(event.key === Qt.Key_Down ? 1 : -1)
            event.accepted = true
        } else if (event.key === Qt.Key_Escape && popup.visible) {
            popup.close(); event.accepted = true
        }
    }
}
