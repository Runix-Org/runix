import QtQuick
import QtQuick.Controls

Item {
    id: row
    property var controlStyle: runixControlStyle
    property string title: ""
    property var titleRanges: []
    property string secondaryText: ""
    property string iconSource: ""
    property string iconTone: ""
    property string markerText: ""
    property var badges: []
    property var accessories: []
    property bool reserveAccessorySpace: false
    property int iconSize: controlStyle.resultIconSize
    property bool selected: false
    property bool hovered: false
    property bool pressed: false
    property bool presentationEnabled: enabled
    readonly property real titleWidth: titleLabel.width
    readonly property var badgeGeometry: ({x: badgeRegion.x, width: badgeRegion.width,
        height: badgeRegion.height, text: badges.length ? badges[0].text : "",
        title_width: titleLabel.width, region_width: textRegion.width})
    readonly property string renderedTitle: titleRanges.length ? emphasized(title, titleRanges) : title
    readonly property string accessibleDescription: {
        const parts = []
        if (secondaryText) parts.push(secondaryText)
        for (const badge of badges) if (badge.accessibleText) parts.push(badge.accessibleText)
        for (const accessory of accessories) if (accessory.accessibleText) parts.push(accessory.accessibleText)
        if (markerText) parts.push(markerText)
        return parts.join(", ")
    }
    function toneColor() {
        if (iconTone === "progress") return controlStyle.loader
        const tones = {success: "green", warning: "yellow", error: "red", info: "blue"}
        return tones[iconTone] ? controlStyle.hueIcon(tones[iconTone]) : controlStyle.icon
    }
    readonly property int iconStatus: rowImage.item ? rowImage.item.status : Image.Null
    readonly property int iconWidth: rowImage.item ? rowImage.item.sourceWidth : 0
    implicitHeight: Math.max(44, iconSize + 12)
    Accessible.role: Accessible.ListItem
    Accessible.name: title
    Accessible.description: accessibleDescription

    function escapeText(value) {
        return String(value).replace(/&/g, "&amp;").replace(/</g, "&lt;")
            .replace(/>/g, "&gt;").replace(/\"/g, "&quot;").replace(/'/g, "&#39;")
            .replace(/ /g, "&#160;").replace(/\t/g, "&#9;")
    }
    function emphasized(value, ranges) {
        let result = "", offset = 0
        for (const range of ranges || []) {
            const start = Math.max(offset, Math.min(value.length, Number(range.start)))
            const end = Math.max(start, Math.min(value.length, Number(range.end)))
            if (start > offset) result += escapeText(value.slice(offset, start))
            if (end > start) result += "<b>" + escapeText(value.slice(start, end)) + "</b>"
            offset = end
        }
        return result + escapeText(value.slice(offset))
    }
    function inspect() {
        const values = []
        const badgeValues = []
        for (let i = 0; i < badgeRepeater.count; i++) {
            const slot = badgeRepeater.itemAt(i)
            badgeValues.push({text: slot.modelData.text || "", ranges: slot.modelData.ranges || [],
                rendered_text: slot.item ? slot.item.styledText : "", width: slot.width})
        }
        for (let i = 0; i < accessoryRepeater.count; i++) {
            const slot = accessoryRepeater.itemAt(i)
            values.push({kind: slot.modelData.kind, text: slot.modelData.text || "", x: slot.x, width: slot.width,
                natural_width: slot.naturalWidth, visible: slot.fits})
        }
        return {title_width: titleLabel.width, secondary_width: secondary.width, badge: badgeGeometry, badges: badgeValues,
            accessory_width: trailing.width, accessory_budget: trailing.budget, accessories: values,
            marker: markerText, icon_tone: iconTone, accessible_description: accessibleDescription}
    }
    Rectangle {
        anchors.fill: parent
        color: row.selected ? controlStyle.selectedRow : !row.presentationEnabled ? "transparent"
            : row.pressed ? controlStyle.press : row.hovered ? controlStyle.hover : "transparent"
    }
    Item {
        id: content
        x: controlStyle.resultHorizontalPadding
        y: controlStyle.resultRowPadding
        width: Math.max(0, parent.width - 2 * x)
        height: Math.max(0, parent.height - 2 * y)
        readonly property real postIconWidth: Math.max(0, width - row.iconSize - controlStyle.resultRowSpacing)
        Item {
            width: row.iconSize
            height: row.iconSize
            anchors.verticalCenter: parent.verticalCenter
            Loader {
                id: rowImage
                anchors.centerIn: parent
                width: row.iconSource.startsWith("runix-icon:") ? row.iconSize * 0.75 : row.iconSize
                height: width
                sourceComponent: runixIconComponent
                onLoaded: {
                    item.source = Qt.binding(() => row.iconSource)
                    item.size = Qt.binding(() => rowImage.width)
                    item.color = Qt.binding(() => row.toneColor())
                }
            }
            Rectangle {
                visible: row.markerText.length > 0
                width: 7
                height: 7
                radius: 4
                color: row.controlStyle.selectionMarker
                anchors.left: parent.left
                anchors.top: parent.top
                Accessible.ignored: true
            }
        }
        Item {
            id: textRegion
            x: row.iconSize + row.controlStyle.resultRowSpacing
            width: Math.max(0, content.postIconWidth - (row.reserveAccessorySpace ? trailing.budget : trailing.width)
                - (row.reserveAccessorySpace || trailing.width > 0 ? row.controlStyle.resultRowSpacing : 0))
            height: parent.height
            Row {
                id: inline
                anchors.left: parent.left
                anchors.verticalCenter: parent.verticalCenter
                width: parent.width
                height: parent.height
                spacing: row.controlStyle.resultTextSpacing
                Label {
                    id: titleLabel
                    width: Math.min(implicitWidth, Math.max(0, inline.width - badgeRegion.width
                        - (badgeRegion.width > 0 ? inline.spacing : 0)))
                    visible: width > 0
                    anchors.verticalCenter: parent.verticalCenter
                    text: row.renderedTitle
                    textFormat: row.titleRanges.length ? Text.StyledText : Text.PlainText
                    font.pixelSize: row.controlStyle.resultTitleSize
                    font.weight: Font.Medium
                    color: row.presentationEnabled ? row.controlStyle.text : row.controlStyle.disabled
                    elide: Text.ElideRight
                    maximumLineCount: 1
                }
                Row {
                    id: badgeRegion
                    readonly property real budget: Math.max(0, (inline.width - inline.spacing) / 3)
                    width: implicitWidth
                    height: implicitHeight
                    visible: width > 0
                    anchors.verticalCenter: parent.verticalCenter
                    anchors.verticalCenterOffset: -5
                    spacing: 4
                    Repeater {
                        id: badgeRepeater
                        model: row.badges
                        delegate: Loader {
                            id: badgeSlot
                            required property var modelData
                            width: Math.min(item ? item.implicitWidth : 0, Math.max(0,
                                (badgeRegion.budget - Math.max(0, row.badges.length - 1) * badgeRegion.spacing)
                                / Math.max(1, row.badges.length)))
                            height: item ? item.implicitHeight : 0
                            visible: width > 0
                            sourceComponent: runixTextBadgeComponent
                            onLoaded: {
                                item.controlStyle = Qt.binding(() => row.controlStyle)
                                item.verticalPadding = 1
                                item.enabled = Qt.binding(() => row.presentationEnabled)
                                item.text = Qt.binding(() => badgeSlot.modelData.text || "")
                                item.styledText = Qt.binding(() => row.emphasized(
                                    badgeSlot.modelData.text || "", badgeSlot.modelData.ranges || []))
                            }
                        }
                    }
                }
                Label {
                    id: secondary
                    width: Math.max(0, Math.min(implicitWidth, inline.width - titleLabel.width
                        - badgeRegion.width - (titleLabel.width > 0 ? inline.spacing : 0)
                        - (badgeRegion.width > 0 ? inline.spacing : 0)))
                    visible: row.secondaryText.length > 0 && width > 0
                    text: row.secondaryText
                    textFormat: Text.PlainText
                    font.pixelSize: 12
                    color: row.presentationEnabled ? row.controlStyle.secondary : row.controlStyle.disabled
                    elide: Text.ElideRight
                    maximumLineCount: 1
                    anchors.verticalCenter: parent.verticalCenter
                }
            }
        }
        Row {
            id: trailing
            readonly property real budget: content.postIconWidth / 3
            readonly property real allocation: Math.max(0,
                (budget - Math.max(0, row.accessories.length - 1) * spacing) / Math.max(1, row.accessories.length))
            readonly property int iconCount: row.accessories.filter(value => value.kind === "icon").length
            readonly property real reservedAllocation: Math.max(0,
                (budget - iconCount * 16 - Math.max(0, row.accessories.length - 1) * spacing)
                    / Math.max(1, row.accessories.length - iconCount))
            anchors.right: parent.right
            anchors.verticalCenter: parent.verticalCenter
            width: implicitWidth
            height: implicitHeight
            visible: width > 0
            spacing: row.controlStyle.resultTextSpacing
            Repeater {
                id: accessoryRepeater
                model: row.accessories
                delegate: Loader {
                    id: accessorySlot
                    required property var modelData
                    readonly property real naturalWidth: item ? item.implicitWidth : 0
                    readonly property real allocation: !row.reserveAccessorySpace ? trailing.allocation
                        : modelData.kind === "icon" ? Math.min(16, trailing.allocation) : trailing.reservedAllocation
                    readonly property bool fits: naturalWidth > 0 && allocation > 0
                        && (modelData.kind === "text" || naturalWidth <= allocation)
                    visible: fits || (row.reserveAccessorySpace && modelData.kind === "keycaps")
                    width: fits ? Math.min(naturalWidth, allocation)
                        : row.reserveAccessorySpace && modelData.kind === "keycaps" ? allocation : 0
                    height: row.reserveAccessorySpace && !fits ? content.height : item ? item.implicitHeight : 0
                    anchors.verticalCenter: parent.verticalCenter
                    sourceComponent: modelData.kind === "keycaps" ? runixKeycapsComponent
                        : modelData.kind === "icon" ? runixIconComponent : accessoryText
                    onItemChanged: if (item) item.visible = Qt.binding(() => accessorySlot.fits)
                    MouseArea {
                        id: overflowPointer
                        enabled: row.reserveAccessorySpace && !accessorySlot.fits
                        anchors.fill: parent
                        hoverEnabled: true
                        acceptedButtons: Qt.NoButton
                    }
                    Loader {
                        active: overflowPointer.containsMouse && overflowPointer.enabled
                        sourceComponent: runixToolTipComponent
                        onLoaded: {
                            item.text = Qt.binding(() => accessorySlot.modelData.accessibleText || "")
                            item.delay = 500
                            item.timeout = 5000
                            item.y = accessorySlot.height + 4
                            item.open()
                        }
                    }
                    Component {
                        id: accessoryText
                        Label {
                            textFormat: Text.PlainText
                            color: row.presentationEnabled ? row.controlStyle.secondary : row.controlStyle.disabled
                            font.pixelSize: 12
                            elide: Text.ElideRight
                            maximumLineCount: 1
                        }
                    }
                    onLoaded: {
                        if (modelData.kind === "icon") {
                            item.name = Qt.binding(() => accessorySlot.modelData.name || "info")
                            item.color = Qt.binding(() => row.presentationEnabled
                                ? row.controlStyle.secondaryIcon : row.controlStyle.disabled)
                        } else {
                            item.text = Qt.binding(() => accessorySlot.modelData.text || "")
                            if (modelData.kind === "keycaps") {
                                item.accessibleText = Qt.binding(() => accessorySlot.modelData.accessibleText
                                    || accessorySlot.modelData.text || "")
                                item.controlStyle = Qt.binding(() => row.controlStyle)
                                item.presentationEnabled = Qt.binding(() => row.presentationEnabled)
                            }
                        }
                    }
                }
            }
        }
    }
}
