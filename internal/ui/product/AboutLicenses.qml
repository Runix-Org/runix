import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

Item {
    id: root
    property var route: ({})
    property var components: JSON.parse(runixThirdPartyLicenses)
    readonly property string resourceError: runixThirdPartyLicensesError
    readonly property var selected: components.find(value => value.id === (route.object || "").substring("licenses/".length)) || null
    property Item categoryFocusControl: null
    property Item licenseFocusControl: null
    readonly property var sortedComponents: components.slice().sort(function(left, right) {
        for (const key of ["name", "purpose", "license"]) {
            if (left[key] < right[key]) return -1
            if (left[key] > right[key]) return 1
        }
        return 0
    })
    property string selectedComponentID: ""
    readonly property var listComponent: sortedComponents.find(value => value.id === selectedComponentID)
        || sortedComponents[0] || null
    readonly property Item actionFocusControl: selected ? detailText
        : route.object === "licenses" ? licenseFocusControl : categoryFocusControl
    readonly property var contentItem: scroller.contentItem
    readonly property var contextActions: selected ? [{id: "copy-license-text", label: "Copy license text",
        role: "primary", enabled: true, busy: false}]
        : route.object === "licenses" && listComponent ? [{id: "open-license-details", label: "View details",
            role: "primary", enabled: true, busy: false}] : []
    readonly property string actionRevision: selected ? selected.id + ":" + selected.text.length
        : listComponent ? listComponent.id : ""
    function dispatchAction(actionID) {
        if (actionID === "open-license-details" && route.object === "licenses" && listComponent) {
            navigate({page: "about", object: "licenses/" + listComponent.id})
            return true
        }
        if (actionID !== "copy-license-text" || !selected) return false
        copyDetail()
        return true
    }
    function reveal(item) {
        const view = scroller.contentItem
        const y = item.mapToItem(content, 0, 0).y + content.y
        const inset = runixControlStyle.spacing
        const height = Math.min(item.height, Math.max(0, scroller.availableHeight - inset * 2))
        if (y - inset < view.contentY) view.contentY = Math.max(0, y - inset)
        else if (y + height + inset > view.contentY + scroller.availableHeight)
            view.contentY = Math.min(Math.max(0, view.contentHeight - scroller.availableHeight),
                                    y + height + inset - scroller.availableHeight)
    }
    Repeater {
        id: sourceCommands
        model: defaultBrowserState
        delegate: Item {
            function open(id, url) { model.command = JSON.stringify({action: "open-license-source", id: id, url: url}) }
        }
    }
    function openSource(id, url) {
        if (sourceCommands.count !== 1) return false
        sourceCommands.itemAt(0).open(id, url)
        return true
    }
    function inspect() {
        return {route: Object.assign({}, route), selected_id: selected ? selected.id : "",
            list_ids: sortedComponents.slice(0, 2).map(component => component.id),
            source_control_ids: selected ? selected.urls.slice(0, 3).map((_, index) => "third-party-license-source-" + index) : [],
            count: sortedComponents.length, list_scroll: scroller.contentItem.contentY,
            detail_length: selected ? detailText.text.length : 0,
            selection_start: selected ? detailText.selectionStart : -1,
            selection_end: selected ? detailText.selectionEnd : -1,
            detail_scroll: selected ? detailScroller.contentY : 0}
    }
    signal navigate(var route)
    component NavigationRow: RowLayout {
        id: row
        property string label: ""
        property string description: ""
        property string buttonID: ""
        property string componentID: ""
        property var destination: ({})
        Layout.fillWidth: true
        Layout.minimumHeight: runixControlStyle.settingsRowMinHeight
        Layout.leftMargin: runixControlStyle.settingsRowInset
        Layout.rightMargin: runixControlStyle.settingsRowInset
        Layout.topMargin: runixControlStyle.settingsRowPadding
        Layout.bottomMargin: runixControlStyle.settingsRowPadding
        spacing: runixControlStyle.formColumnGap
        ColumnLayout {
            Layout.fillWidth: true
            Layout.minimumWidth: 0
            spacing: runixControlStyle.settingsDescriptionGap
            Label {
                Layout.fillWidth: true
                text: row.label
                textFormat: Text.PlainText
                color: runixControlStyle.text
                wrapMode: Text.Wrap
            }
            Label {
                Layout.fillWidth: true
                text: row.description
                textFormat: Text.PlainText
                color: runixControlStyle.secondary
                wrapMode: Text.Wrap
            }
        }
        Loader {
            sourceComponent: runixButtonComponent
            onLoaded: {
                item.objectName = row.buttonID
                item.text = "View"
                item.iconName = "arrow-right"
                item.Accessible.name = "View " + row.label
                if (!row.componentID) root.categoryFocusControl = item
                else if (row.componentID === root.sortedComponents[0].id) root.licenseFocusControl = item
                item.activeFocusChanged.connect(function() {
                    if (!item || !item.activeFocus) return
                    if (row.componentID) root.selectedComponentID = row.componentID
                    root.reveal(item)
                })
                item.clicked.connect(function() { root.navigate(row.destination) })
            }
        }
    }
    function copyDetail() {
        if (!detailText) return
        if (detailText.selectedText.length) {
            detailText.copy()
            return
        }
        const cursor = detailText.cursorPosition
        const documentScroll = detailScroller.contentY
        const pageScroll = scroller.contentItem.contentY
        detailText.selectAll()
        detailText.copy()
        detailText.deselect()
        detailText.cursorPosition = cursor
        Qt.callLater(function() {
            detailScroller.contentY = documentScroll
            scroller.contentItem.contentY = pageScroll
        })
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
            RowLayout {
                visible: !root.route.object
                Layout.fillWidth: true
                spacing: runixControlStyle.spacing
                Loader {
                    sourceComponent: runixIconComponent
                    onLoaded: {
                        item.source = "runix-icon:runix"
                        item.size = runixControlStyle.headingSize * 2
                        item.color = runixControlStyle.icon
                    }
                }
                Label {
                    Layout.fillWidth: true
                    text: "Runix"
                    font.pixelSize: runixControlStyle.headingSize
                    color: runixControlStyle.text
                }
            }
            NavigationRow {
                visible: !root.route.object
                label: "Third-party licenses"
                description: "View software and license information for included components."
                buttonID: "third-party-licenses"
                destination: ({page: "about", object: "licenses"})
            }
            Loader {
                Layout.fillWidth: true
                active: root.route.object === "licenses" && root.sortedComponents.length === 0
                    || (root.route.object || "").indexOf("licenses/") === 0 && !root.selected
                visible: active
                sourceComponent: active ? runixEmptyStateComponent : null
                onLoaded: {
                    item.kind = "error"
                    item.title = "License information is unavailable"
                    item.description = root.resourceError || "No matching information was found in the local license inventory."
                }
            }
            Repeater {
                model: root.route.object === "licenses" ? root.sortedComponents : []
                delegate: NavigationRow {
                    required property var modelData
                    label: modelData.name
                    description: modelData.purpose + " · " + modelData.license
                    buttonID: "license-open-" + modelData.id
                    componentID: modelData.id
                    destination: ({page: "about", object: "licenses/" + modelData.id})
                }
            }
            ColumnLayout {
                id: detailMetadata
                visible: root.selected !== null
                Layout.fillWidth: true
                spacing: runixControlStyle.spacing
                RowLayout {
                    Layout.fillWidth: true
                    Label {
                        Layout.fillWidth: true
                        text: root.selected ? root.selected.name : ""
                        font.pixelSize: runixControlStyle.headingSize
                        color: runixControlStyle.text
                        wrapMode: Text.Wrap
                    }
                    Loader {
                        sourceComponent: runixButtonComponent
                        onLoaded: {
                            item.objectName = "third-party-license-copy"
                            item.text = "Copy"
                            item.Accessible.name = "Copy license text"
                            item.clicked.connect(root.copyDetail)
                        }
                    }
                }
                Label {
                    Layout.fillWidth: true
                    text: root.selected ? root.selected.purpose + " · " + root.selected.license : ""
                    color: runixControlStyle.secondary
                    wrapMode: Text.Wrap
                }
                Label {
                    Layout.fillWidth: true
                    text: root.selected ? "Version " + root.selected.version + " · " + root.selected.distribution : ""
                    color: runixControlStyle.secondary
                    wrapMode: Text.Wrap
                }
                Repeater {
                    model: root.selected ? root.selected.urls : []
                    delegate: RowLayout {
                        required property string modelData
                        required property int index
                        spacing: runixControlStyle.spacing
                        Label {
                            Layout.fillWidth: true
                            text: modelData
                            textFormat: Text.PlainText
                            wrapMode: Text.WrapAnywhere
                            color: runixControlStyle.text
                            Accessible.name: "Source URL " + modelData
                        }
                        Loader {
                            objectName: "third-party-license-source-" + index
                            sourceComponent: runixButtonComponent
                            onLoaded: {
                                item.text = "Open"
                                item.Accessible.name = "Open source " + modelData
                                item.clicked.connect(function() { root.openSource(root.selected.id, modelData) })
                            }
                        }
                    }
                }
            }
            Flickable {
                id: detailScroller
                objectName: "third-party-license-document"
                visible: root.selected !== null
                Layout.fillWidth: true
                Layout.preferredHeight: Math.max(80, Math.min(420,
                    scroller.availableHeight - detailMetadata.implicitHeight - runixControlStyle.formRowSpacing))
                clip: true
                boundsBehavior: Flickable.StopAtBounds
                Rectangle {
                    parent: detailScroller
                    anchors.fill: parent
                    z: -1
                    color: "transparent"
                    border.color: detailText.activeFocus ? runixControlStyle.focus : runixControlStyle.separator
                    border.width: detailText.activeFocus ? 2 : 1
                    radius: runixControlStyle.radius
                }
                ScrollBar.vertical: runixScrollBarComponent.createObject(null)
                TextArea.flickable: TextArea {
                    id: detailText
                    objectName: "third-party-license-text"
                    rightPadding: leftPadding + detailScroller.ScrollBar.vertical.width
                    readOnly: true
                    selectByMouse: true
                    selectByKeyboard: true
                    activeFocusOnTab: true
                    background: null
                    wrapMode: TextEdit.Wrap
                    textFormat: TextEdit.PlainText
                    text: root.selected ? root.selected.text : ""
                    color: runixControlStyle.text
                    selectionColor: runixControlStyle.selectedFill
                    selectedTextColor: runixControlStyle.selectedText
                    Accessible.name: "Complete license text"
                    font.family: Qt.application.font.family
                }
            }
        }
    }
}
