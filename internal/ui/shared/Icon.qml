import QtQuick
import QtQuick.Window

Item {
    id: root

    property string name: ""
    property string source: ""
    property real size: 16
    readonly property real sourceWidth: image.implicitWidth
    readonly property real sourceHeight: image.implicitHeight
    property color color: runixControlStyle.icon
    readonly property int status: image.status
    readonly property real devicePixelRatio: Screen.devicePixelRatio || 1
    readonly property string semanticName: {
        const token = source.match(/^runix-icon:([a-z0-9-]+)$/)
        return token ? token[1] : name
    }

    implicitWidth: size
    implicitHeight: size
    Accessible.ignored: true

    function rgbHex(channel) {
        return Math.max(0, Math.min(255, Math.round(channel * 255))).toString(16).padStart(2, "0")
    }
    function svgURL(semantic) {
        const svg = runixIconAssets[semantic]
        if (typeof svg !== "string" || !svg.length) return ""
        const stroke = "#" + rgbHex(root.color.r) + rgbHex(root.color.g) + rgbHex(root.color.b)
        const tinted = svg.replace(/currentColor/g, stroke)
        const alpha = root.color.a
        const xml = tinted.replace(/<svg\b([^>]*)>/, function(match, attrs) {
            return '<svg' + attrs + ' stroke-opacity="' + alpha + '">'
        })
        return "data:image/svg+xml," + encodeURIComponent(xml)
    }

    Image {
        id: image
        anchors.fill: parent
        cache: false
        asynchronous: false
        smooth: true
        mipmap: true
        Accessible.ignored: true
        fillMode: Image.PreserveAspectFit
        sourceSize: (!root.source.length || root.source.match(/^runix-icon:/))
            ? Qt.size(Math.max(1, Math.round(root.size * root.devicePixelRatio)),
                Math.max(1, Math.round(root.size * root.devicePixelRatio)))
            : Qt.size(-1, -1)
        source: {
            if (root.source.match(/^runix-icon:/)) return root.svgURL(root.semanticName)
            if (root.source.length) return root.source
            return root.svgURL(root.semanticName)
        }
    }
}
