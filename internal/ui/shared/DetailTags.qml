import QtQuick

Flow {
    id: root
    property var values: []
    spacing: runixControlStyle.spacing / 2
    visible: repeater.count > 0
    Repeater {
        id: repeater
        model: root.values.filter(value => String(value).length > 0)
        delegate: Loader {
            required property var modelData
            width: Math.min(root.width, item ? item.implicitWidth : 0)
            height: item ? item.implicitHeight : 0
            sourceComponent: runixTextBadgeComponent
            onLoaded: {
                item.text = Qt.binding(() => String(modelData))
                item.wrapText = true
            }
        }
    }
}
