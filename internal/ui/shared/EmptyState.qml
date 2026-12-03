import QtQuick
import QtQuick.Controls

Item {
    id: root
    property string kind: "empty"
    property string title: ""
    property string description: ""
    property string actionText: ""
    property bool actionEnabled: true
    readonly property Item actionControl: actionLoader.item
    implicitWidth: 360 + 2 * runixControlStyle.contentInset
    signal actionRequested()
    implicitHeight: content.implicitHeight + 2 * runixControlStyle.contentInset
    clip: true

    function inspect() {
        return {kind: kind, title: title, description: description,
            width: width, height: height, content_height: viewport.contentHeight,
            action: actionText, action_enabled: actionEnabled && enabled}
    }

    Flickable {
        id: viewport
        anchors.fill: parent
        contentWidth: width
        contentHeight: Math.max(height, root.implicitHeight)
        boundsBehavior: Flickable.StopAtBounds
        ScrollBar.vertical: runixScrollBarComponent.createObject(null)
        Column {
            id: content
            x: (viewport.width - width) / 2
            y: Math.max(runixControlStyle.contentInset, (viewport.height - height) / 2)
            width: Math.max(0, Math.min(360, viewport.width - 2 * runixControlStyle.contentInset))
            spacing: runixControlStyle.spacing
            Loader {
                width: 32
                height: 32
                anchors.horizontalCenter: parent.horizontalCenter
                sourceComponent: runixIconComponent
                onLoaded: {
                    item.name = Qt.binding(() => root.kind === "loading" ? "loader-circle" : root.kind === "error" ? "circle-x"
                        : root.kind === "permission" ? "triangle-alert" : root.kind === "configuration" ? "settings"
                        : root.kind === "no-results" ? "search" : "inbox")
                    item.size = 32
                    item.color = Qt.binding(() => root.kind === "loading" ? runixControlStyle.loader
                        : root.kind === "error" ? runixControlStyle.errorIcon
                        : root.kind === "permission" ? runixControlStyle.hueIcon("yellow")
                        : activeAppearance.foregrounds["secondary-icon"])
                }
                Accessible.ignored: true
            }
            Label {
                width: parent.width
                text: root.title
                textFormat: Text.PlainText
                font.pixelSize: runixControlStyle.headingSize
                font.bold: true
                color: runixControlStyle.text
                horizontalAlignment: Text.AlignHCenter
                wrapMode: Text.Wrap
            }
            Label {
                width: parent.width
                visible: text.length > 0
                text: root.description
                textFormat: Text.PlainText
                color: runixControlStyle.secondary
                horizontalAlignment: Text.AlignHCenter
                wrapMode: Text.Wrap
            }
            Loader {
                anchors.horizontalCenter: parent.horizontalCenter
                width: Math.min(implicitWidth, parent.width)
                active: root.actionText.length > 0
                id: actionLoader
                visible: active
                sourceComponent: runixButtonComponent
                onLoaded: {
                    item.text = Qt.binding(function() { return root.actionText })
                    item.enabled = Qt.binding(function() { return root.enabled && root.actionEnabled })
                    item.clicked.connect(function() {
                        if (root.enabled && root.actionEnabled) root.actionRequested()
                    })
                }
            }
        }
    }
}
