import QtQuick
import QtQuick.Controls
import QtQuick.Window

ComboBox {
    id: control
    implicitWidth: Math.max(120, contentItem.implicitWidth + 52)
    implicitHeight: Math.max(runixControlStyle.fieldHeight, contentItem.implicitHeight + 12)
    property bool available: true
    property bool inputPending: false
    enabled: available && !inputPending
    property bool searchable: false
    property string searchRole: ""
    property Item invokingFocusItem: null
    property string filterText: ""
    property int searchHighlight: -1
    property var indexedModel: []
    property var visibleModelIndices: []

    function modelText(index) {
        return index >= 0 && model && index < model.length ? (textRole ? model[index][textRole] : model[index]) : ""
    }
    function identityAt(source, index) {
        if (!source || index < 0 || index >= source.length) return undefined
        const role = valueRole || textRole
        return role ? source[index][role] : source[index]
    }
    function rebuildVisibleModel(preserveViewport) {
        const oldKey = identityAt(indexedModel, searchHighlight)
        const row = preserveViewport && popup.opened
            ? searchList.itemAt(searchList.contentX + 1, searchList.contentY + 1) : null
        const topKey = row ? identityAt(indexedModel, row.modelData) : undefined
        const offset = row ? searchList.contentY - row.y : 0
        const source = model || []
        const next = []
        const needle = filterText.trim().toLocaleLowerCase()
        let highlight = -1
        let top = -1
        for (let i = 0; i < source.length; ++i) {
            const role = searchRole || textRole
            if (needle && !String(role ? source[i][role] : source[i]).toLocaleLowerCase().includes(needle)) continue
            const key = identityAt(source, i)
            if (key === oldKey) highlight = i
            if (key === topKey) top = next.length
            next.push(i)
        }
        indexedModel = source
        visibleModelIndices = next
        searchHighlight = highlight >= 0 ? highlight : next.length ? next[0] : -1
        if (popup.opened) Qt.callLater(function() {
            if (!popup.opened || visibleModelIndices !== next) return
            if (top < 0) {
                if (searchHighlight >= 0) searchList.positionViewAtIndex(next.indexOf(searchHighlight), ListView.Contain)
                return
            }
            searchList.positionViewAtIndex(top, ListView.Beginning)
            const anchor = searchList.itemAtIndex(top)
            if (anchor) searchList.contentY = Math.max(searchList.originY, Math.min(anchor.y + offset,
                searchList.originY + searchList.contentHeight - searchList.height))
        })
    }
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
    onSearchableChanged: if (searchable) rebuildVisibleModel(false)
    onModelChanged: if (searchable) rebuildVisibleModel(true)
    onFilterTextChanged: if (searchable) rebuildVisibleModel(false)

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
            color: !runixControlStyle.inputAvailable(control) ? runixControlStyle.disabled : runixControlStyle.text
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
            item.color = Qt.binding(() => runixControlStyle.inputAvailable(control) ? runixControlStyle.icon : runixControlStyle.disabled)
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
            border.color: !runixControlStyle.inputAvailable(control) ? runixControlStyle.disabledBorder
                : control.hovered ? runixControlStyle.hoverBorder : runixControlStyle.fieldBorder
        }
    }
    component ChoiceRow: ItemDelegate {
        id: row
        required property bool currentChoice
        height: Math.max(36, implicitContentHeight + topPadding + bottomPadding)
        contentItem: Text {
            text: row.text
            textFormat: Text.PlainText
            font: row.font
            color: runixControlStyle.foreground(row)
            verticalAlignment: Text.AlignVCenter
            leftPadding: 24
            rightPadding: 8
            elide: Text.ElideRight
        }
        background: Rectangle {
            color: row.highlighted ? runixControlStyle.selectedRow : runixControlStyle.wash(row)
            Loader {
                anchors.left: parent.left
                anchors.leftMargin: 8
                anchors.verticalCenter: parent.verticalCenter
                width: 16; height: 16
                active: row.currentChoice
                sourceComponent: runixIconComponent
                onLoaded: { item.name = "check"; item.size = 16; item.color = Qt.binding(() => row.enabled ? runixControlStyle.focus : runixControlStyle.disabled) }
            }
        }
    }
    delegate: ChoiceRow {
        required property int index
        required property var model
        required property var modelData
        width: standardList.width
        text: control.textRole ? model[control.textRole] : modelData
        highlighted: control.highlightedIndex === index
        currentChoice: index === control.currentIndex
    }
    popup: Popup {
        id: comboPopup
        y: control.height
        width: control.width
        implicitHeight: contentItem.implicitHeight + topPadding + bottomPadding
        margins: runixControlStyle.spacing
        height: Math.min(implicitHeight, Math.max(0, (control.Window.window ? control.Window.window.height : 0) - margins * 2))
        padding: 4
        onAboutToShow: {
            control.invokingFocusItem = control.Window.activeFocusItem
            if (control.searchable) {
                control.filterText = ""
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
                ? filterField.height + runixControlStyle.spacing + Math.min(searchList.contentHeight, 8 * 36)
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
                active: control.searchable
                visible: active
                sourceComponent: runixTextFieldComponent
                onLoaded: {
                    item.objectName = "comboSearchField"
                    item.placeholderText = "Search"
                    item.Accessible.name = Qt.binding(() => control.Accessible.name)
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
                model: control.searchable && comboPopup.visible ? control.visibleModelIndices : null
                delegate: ChoiceRow {
                    required property int modelData
                    width: searchList.width
                    currentChoice: modelData === control.currentIndex
                    highlighted: control.searchHighlight === modelData
                    text: control.modelText(modelData)
                    onClicked: control.activateSearchIndex(modelData)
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
