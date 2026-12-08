import QtQuick

Item {
    id: root
    property string title: ""
    property string subtitle: ""
    property url artwork: ""
    property string fallbackIcon: "app-window"
    property bool copyEnabled: false
    property string titleValueID: ""
    property string subtitleValueID: ""
    property string titleCopyLabel: "Copy title"
    property string subtitleCopyLabel: "Copy subtitle"
    signal copyRequested(string value, string valueID)
    default property alias supporting: supporting.data
    readonly property alias supportingItem: supporting
    readonly property var titleEditor: titleBlock.item ? titleBlock.item.editor : null
    readonly property var subtitleEditor: subtitleBlock.item ? subtitleBlock.item.editor : null
    readonly property var titleCopyControl: titleBlock.item ? titleBlock.item.copyControl : null
    readonly property var subtitleCopyControl: subtitleBlock.item ? subtitleBlock.item.copyControl : null
    readonly property bool hasArtwork: artwork.toString().length > 0 || fallbackIcon.length > 0
    implicitHeight: Math.max(hasArtwork ? runixControlStyle.detailArtworkSize : 0, words.height)
    visible: title.length > 0 || subtitle.length > 0 || hasArtwork || supporting.height > 0
    Image {
        id: image
        visible: root.artwork.toString().length > 0 && status !== Image.Error
        source: root.artwork
        width: root.hasArtwork ? runixControlStyle.detailArtworkSize : 0
        height: width
        fillMode: Image.PreserveAspectFit
        sourceSize.width: width * Screen.devicePixelRatio
        sourceSize.height: height * Screen.devicePixelRatio
    }
    Loader {
        visible: root.hasArtwork && !image.visible
        width: runixControlStyle.detailArtworkSize
        height: width
        sourceComponent: runixIconComponent
        onLoaded: {
            item.name = Qt.binding(() => root.fallbackIcon)
            item.size = Qt.binding(() => width)
            item.color = Qt.binding(() => runixControlStyle.secondaryIcon)
        }
    }
    Column {
        id: words
        x: root.hasArtwork ? runixControlStyle.detailArtworkSize + runixControlStyle.contentInset : 0
        width: Math.max(0, root.width - x)
        spacing: runixControlStyle.spacing / 2
        Loader {
            id: titleBlock
            width: parent.width
            height: visible && item ? item.implicitHeight : 0
            visible: root.title.length > 0
            sourceComponent: runixDetailTextComponent
            onLoaded: {
                item.text = Qt.binding(() => root.title)
                item.copyEnabled = Qt.binding(() => root.copyEnabled)
                item.valueID = Qt.binding(() => root.titleValueID)
                item.copyLabel = Qt.binding(() => root.titleCopyLabel)
                item.editor.font.pixelSize = Qt.binding(() =>
                    Math.max(runixControlStyle.detailTitleSize, Qt.application.font.pixelSize))
                item.editor.font.weight = Font.DemiBold
                item.copyRequested.connect((value, id) => root.copyRequested(value, id))
            }
        }
        Loader {
            id: subtitleBlock
            width: parent.width
            height: visible && item ? item.implicitHeight : 0
            visible: root.subtitle.length > 0
            sourceComponent: runixDetailTextComponent
            onLoaded: {
                item.text = Qt.binding(() => root.subtitle)
                item.copyEnabled = Qt.binding(() => root.copyEnabled)
                item.valueID = Qt.binding(() => root.subtitleValueID)
                item.copyLabel = Qt.binding(() => root.subtitleCopyLabel)
                item.editor.color = Qt.binding(() => runixControlStyle.secondary)
                item.copyRequested.connect((value, id) => root.copyRequested(value, id))
            }
        }
        Column { id: supporting; width: parent.width; spacing: runixControlStyle.spacing / 2 }
    }
}
