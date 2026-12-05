import QtQuick
import QtQuick.Controls

Item {
    id: row
    property var controlStyle: runixControlStyle
    property string title: ""
    property string subtitle: ""
    property string type: ""
    property string iconSource: ""
    property bool pinned: false
    property string userAlias: ""
    property string renderedTitle: title
    property bool titleHighlighted: false
    property string renderedAlias: ""
    property int iconSize: controlStyle.resultIconSize
    property bool selected: false
    property bool hovered: false
    property bool pressed: false
    property bool presentationEnabled: enabled
    readonly property string aliasText: userAlias.replace(/ /g, "␣")
    readonly property real titleWidth: titleLabel.width
    readonly property var badgeGeometry: ({x: aliasBadge.x, width: aliasBadge.width,
        height: aliasBadge.height, text: aliasBadge.item ? aliasBadge.item.text : "",
        styled_text: aliasBadge.item ? aliasBadge.item.styledText : "",
        title_width: titleLabel.width, region_width: textRegion.width})
    readonly property int iconStatus: rowImage.item ? rowImage.item.status : Image.Null
    readonly property int iconWidth: rowImage.item ? rowImage.item.sourceWidth : 0
    implicitHeight: Math.max(44, iconSize + 12)
    Rectangle {
        anchors.fill: parent
        color: row.selected ? controlStyle.selectedRow : !row.presentationEnabled ? "transparent"
            : row.pressed ? controlStyle.press : row.hovered ? controlStyle.hover : "transparent"
    }
    Row {
        x: controlStyle.resultHorizontalPadding
        y: controlStyle.resultRowPadding
        width: Math.max(0, parent.width - 2 * x)
        height: Math.max(0, parent.height - 2 * y)
        spacing: controlStyle.resultRowSpacing
        Item {
            anchors.verticalCenter: parent.verticalCenter
            width: row.iconSize
            height: row.iconSize
            Loader {
                id: rowImage
                anchors.centerIn: parent
                width: row.iconSource.startsWith("runix-icon:") ? row.iconSize * 0.75 : row.iconSize
                height: width
                sourceComponent: runixIconComponent
                onLoaded: {
                    item.source = Qt.binding(() => row.iconSource)
                    item.size = Qt.binding(() => rowImage.width)
                    item.color = Qt.binding(() => row.controlStyle.icon)
                }
            }
        }
        Item {
            id: textRegion
            readonly property real aliasGap: aliasBadge.visible ? row.controlStyle.resultTextSpacing : 0
            width: Math.max(0, parent.width - row.iconSize - typeLabel.width
                - (row.pinned ? pinImage.width + parent.spacing : 0) - 2 * parent.spacing)
            height: parent.height
            Label {
                id: titleLabel
                width: Math.min(implicitWidth, Math.max(0, parent.width - aliasBadge.width - parent.aliasGap))
                anchors.verticalCenter: parent.verticalCenter
                text: row.renderedTitle
                textFormat: row.titleHighlighted ? Text.StyledText : Text.PlainText
                font.pixelSize: row.controlStyle.resultTitleSize
                font.weight: Font.Medium
                color: row.presentationEnabled ? row.controlStyle.text : row.controlStyle.disabled
                elide: Text.ElideRight
                maximumLineCount: 1
            }
            Loader {
                id: aliasBadge
                active: row.userAlias.length > 0
                visible: active && width > 0
                x: titleLabel.width + (active ? row.controlStyle.resultTextSpacing : 0)
                anchors.verticalCenter: parent.verticalCenter
                width: active ? Math.min(implicitWidth,
                    Math.max(0, (parent.width - row.controlStyle.resultTextSpacing) / 3)) : 0
                sourceComponent: runixTextBadgeComponent
                onLoaded: {
                    item.controlStyle = Qt.binding(() => row.controlStyle)
                    item.text = Qt.binding(() => row.aliasText)
                    item.styledText = Qt.binding(() => row.renderedAlias)
                }
            }
            Label {
                x: aliasBadge.visible ? aliasBadge.x + aliasBadge.width + row.controlStyle.resultTextSpacing
                    : titleLabel.width + row.controlStyle.resultTextSpacing
                width: Math.max(0, parent.width - x)
                anchors.verticalCenter: parent.verticalCenter
                visible: row.subtitle.length > 0 && width > 0
                text: row.subtitle
                textFormat: Text.PlainText
                font.pixelSize: 12
                color: row.presentationEnabled ? row.controlStyle.secondary : row.controlStyle.disabled
                elide: Text.ElideRight
                maximumLineCount: 1
            }
        }
        Loader {
            id: pinImage
            visible: row.pinned
            width: 16
            height: 16
            anchors.verticalCenter: parent.verticalCenter
            sourceComponent: runixIconComponent
            onLoaded: {
                item.name = "pin"
                item.color = Qt.binding(() => row.controlStyle.appearance.foregrounds["secondary-icon"])
            }
            Accessible.ignored: true
        }
        Label {
            id: typeLabel
            text: row.type
            textFormat: Text.PlainText
            font.pixelSize: 12
            color: row.presentationEnabled ? row.controlStyle.secondary : row.controlStyle.disabled
            anchors.verticalCenter: parent.verticalCenter
        }
    }
}
