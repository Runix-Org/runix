import QtQuick

Item {
    id: root
    property string title: ""
    property string subtitle: ""
    property url artwork: ""
    property string fallbackIcon: "app-window"
    default property alias supporting: supporting.data
    readonly property alias supportingItem: supporting
    readonly property alias titleEditor: titleText
    readonly property alias subtitleEditor: subtitleText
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
        TextEdit {
            id: titleText
            height: Math.ceil(contentHeight)
            readOnly: true
            selectByMouse: true
            selectByKeyboard: true
            persistentSelection: true
            activeFocusOnTab: false
            selectionColor: runixControlStyle.selection
            selectedTextColor: runixControlStyle.selectedText
            width: parent.width
            visible: text.length > 0
            text: root.title
            textFormat: Text.PlainText
            wrapMode: Text.Wrap
            font.family: Qt.application.font.family
            font.pixelSize: Math.max(runixControlStyle.detailTitleSize, Qt.application.font.pixelSize)
            font.weight: Font.DemiBold
            color: runixControlStyle.text
        }
        TextEdit {
            id: subtitleText
            height: Math.ceil(contentHeight)
            readOnly: true
            selectByMouse: true
            selectByKeyboard: true
            persistentSelection: true
            activeFocusOnTab: false
            selectionColor: runixControlStyle.selection
            selectedTextColor: runixControlStyle.selectedText
            width: parent.width
            visible: text.length > 0
            text: root.subtitle
            textFormat: Text.PlainText
            wrapMode: Text.Wrap
            font: Qt.application.font
            color: runixControlStyle.secondary
        }
        Column { id: supporting; width: parent.width; spacing: runixControlStyle.spacing / 2 }
    }
}
