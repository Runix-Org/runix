import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

FocusScope {
    id: root
    property var info: ({visible: false})
    property bool inputAllowed: true
    property bool selected: false
    property bool helpAllowed: true
    readonly property Item helpControl: help.item
    property var pressedRevision: null
    activeFocusOnTab: true
    Accessible.role: Accessible.Button
    Accessible.name: info.copyable ? "Copy answer" : "Calculator result"
    Accessible.description: (info.expression || "") + ": " + (info.answer || "")
    Accessible.onPressAction: {
        if (!inputAllowed) return
        selectionRequested()
        activated({input_revision: info.input_revision, result_revision: info.result_revision})
    }
    signal moved(int delta)
    signal selectionRequested()
    signal activated(var captured)
    signal helpRequested()
    visible: !!info.visible
    implicitHeight: visible ? 176 : 0
    Keys.onUpPressed: function(event) { moved(-1); event.accepted = true }
    Keys.onDownPressed: function(event) { moved(1); event.accepted = true }
    Keys.onReturnPressed: function(event) {
        if (inputAllowed && !event.isAutoRepeat)
            activated({input_revision: info.input_revision, result_revision: info.result_revision})
        event.accepted = true
    }
    Keys.onEnterPressed: function(event) {
        if (inputAllowed && !event.isAutoRepeat)
            activated({input_revision: info.input_revision, result_revision: info.result_revision})
        event.accepted = true
    }
    Rectangle {
        anchors.fill: parent
        anchors.topMargin: 24
        radius: runixControlStyle.radius
        color: root.selected ? activeAppearance.surfaces.selected
            : tap.pressed ? runixControlStyle.press : hover.hovered ? runixControlStyle.hover : "transparent"
        Rectangle {
            width: 2
            height: parent.height
            color: activeAppearance.foregrounds["selection-marker"]
            visible: root.selected
        }
    }
    Rectangle {
        anchors.fill: parent
        anchors.topMargin: 24
        anchors.leftMargin: -2
        anchors.rightMargin: -2
        anchors.bottomMargin: -2
        color: "transparent"
        border.width: 2
        border.color: runixControlStyle.focus
        radius: runixControlStyle.radius
        visible: root.activeFocus && !(help.item && help.item.activeFocus)
    }
    Item {
        anchors.fill: parent
        anchors.topMargin: 24
        anchors.rightMargin: help.width + runixControlStyle.spacing
        HoverHandler { id: hover }
        TapHandler {
            id: tap
            enabled: root.inputAllowed
            acceptedButtons: Qt.LeftButton
            onPressedChanged: if (pressed) {
                root.pressedRevision = {input_revision: root.info.input_revision,
                    result_revision: root.info.result_revision}
                root.selectionRequested()
            }
            onTapped: if (tapCount === 1) root.activated(root.pressedRevision)
        }
        RowLayout {
            id: panel
            anchors.fill: parent
            anchors.topMargin: runixControlStyle.contentInset
            anchors.leftMargin: runixControlStyle.contentInset
            anchors.rightMargin: runixControlStyle.contentInset
            anchors.bottomMargin: runixControlStyle.contentInset
            spacing: runixControlStyle.contentInset
            ColumnLayout {
                Layout.fillWidth: true
                Layout.preferredWidth: 1
                Layout.minimumWidth: 0
                Layout.fillHeight: true
                spacing: runixControlStyle.spacing
                Flickable {
                    id: expressionScroll
                    Layout.fillWidth: true
                    Layout.fillHeight: true
                    contentWidth: width
                    contentHeight: expressionContent.implicitHeight
                    clip: true
                    boundsBehavior: Flickable.StopAtBounds
                    ScrollBar.vertical: runixScrollBarComponent.createObject(null, {
                        visible: Qt.binding(function() {
                            return expressionScroll.contentHeight > expressionScroll.height
                        })
                    })
                    Column {
                        id: expressionContent
                        height: implicitHeight
                        width: expressionScroll.width - (expressionScroll.ScrollBar.vertical.visible ? 10 : 0)
                        y: Math.max(0, (expressionScroll.height - implicitHeight) / 2)
                        spacing: runixControlStyle.spacing
                        Label {
                            width: parent.width
                            text: root.info.expression || ""
                            textFormat: Text.PlainText
                            wrapMode: Text.WrapAnywhere
                            horizontalAlignment: Text.AlignHCenter
                            color: runixControlStyle.text
                            font.pixelSize: 24
                            font.weight: Font.DemiBold
                        }
                        Label {
                            visible: !!root.info.warning || !!root.info.refresh_error
                            width: parent.width
                            text: [root.info.warning || "", root.info.refresh_error || ""].filter(Boolean).join(" · ")
                            textFormat: Text.PlainText
                            wrapMode: Text.Wrap
                            horizontalAlignment: Text.AlignHCenter
                            color: runixControlStyle.hueText("yellow")
                            font.pixelSize: 12
                        }
                    }
                }
                Label {
                    Layout.alignment: Qt.AlignHCenter
                    text: "Expression"
                    color: runixControlStyle.secondary
                    font.pixelSize: 12
                }
            }
            ColumnLayout {
                Layout.fillHeight: true
                spacing: runixControlStyle.spacing
                Rectangle {
                    Layout.fillHeight: true
                    Layout.alignment: Qt.AlignHCenter
                    implicitWidth: 1
                    color: runixControlStyle.separator
                }
                Label {
                    text: "→"
                    color: runixControlStyle.secondary
                    font.pixelSize: 24
                }
                Rectangle {
                    Layout.fillHeight: true
                    Layout.alignment: Qt.AlignHCenter
                    implicitWidth: 1
                    color: runixControlStyle.separator
                }
            }
            ColumnLayout {
                Layout.fillWidth: true
                Layout.preferredWidth: 1
                Layout.minimumWidth: 0
                Layout.fillHeight: true
                spacing: runixControlStyle.spacing
                Flickable {
                    id: answerScroll
                    Layout.fillWidth: true
                    Layout.fillHeight: true
                    contentWidth: width
                    contentHeight: answerContent.implicitHeight
                    clip: true
                    boundsBehavior: Flickable.StopAtBounds
                    ScrollBar.vertical: runixScrollBarComponent.createObject(null, {
                        visible: Qt.binding(function() {
                            return answerScroll.contentHeight > answerScroll.height
                        })
                    })
                    Label {
                        id: answerContent
                        height: implicitHeight
                        width: answerScroll.width - (answerScroll.ScrollBar.vertical.visible ? 10 : 0)
                        y: Math.max(0, (answerScroll.height - implicitHeight) / 2)
                        text: root.info.answer || "Answer unavailable"
                        textFormat: Text.PlainText
                        wrapMode: root.info.copyable ? Text.WrapAnywhere : Text.Wrap
                        horizontalAlignment: Text.AlignHCenter
                        color: runixControlStyle.text
                        font.pixelSize: root.info.copyable ? 28 : 14
                        font.weight: root.info.copyable ? Font.DemiBold : Font.Normal
                    }
                }
                Label {
                    Layout.alignment: Qt.AlignHCenter
                    visible: !!root.info.copyable
                    text: (root.info.approximate ? "Approximate result" : "Exact result")
                        + (root.info.currency ? " · Currency" : "")
                    textFormat: Text.PlainText
                    color: runixControlStyle.secondary
                    font.pixelSize: 12
                }
            }
        }
    }
    Label {
        anchors.top: parent.top
        height: 24
        verticalAlignment: Text.AlignVCenter
        text: "Calculator"
        textFormat: Text.PlainText
        color: runixControlStyle.secondary
        font.pixelSize: 12
        leftPadding: runixControlStyle.spacing
    }
    Loader {
        id: help
        objectName: "calculator-help"
        anchors.top: parent.top
        anchors.topMargin: 24 + runixControlStyle.spacing
        anchors.right: parent.right
        anchors.rightMargin: runixControlStyle.spacing
        width: 24
        height: 24
        sourceComponent: runixButtonComponent
        onLoaded: {
            item.iconOnly = true
            item.icon.source = runixCalculatorHelpIcon
            item.icon.color = Qt.binding(function() { return activeAppearance.foregrounds["secondary-icon"] })
            item.icon.width = 16
            item.icon.height = 16
            item.padding = 4
            item.focusPolicy = Qt.StrongFocus
            item.text = "Calculator help"
            item.Accessible.name = "Calculator help"
            item.enabled = Qt.binding(function() { return root.helpAllowed })
            item.clicked.connect(root.helpRequested)
            item.Keys.pressed.connect(function(event) {
                if (![Qt.Key_Return, Qt.Key_Enter, Qt.Key_Space].includes(event.key)) return
                if (!event.isAutoRepeat) root.helpRequested()
                event.accepted = true
            })
            item.Keys.released.connect(function(event) {
                if ([Qt.Key_Return, Qt.Key_Enter, Qt.Key_Space].includes(event.key)) event.accepted = true
            })
        }
    }
    Loader {
        sourceComponent: runixToolTipComponent
        onLoaded: {
            item.parent = help.item
            item.text = "Calculator help"
            item.visible = Qt.binding(function() {
                return help.item && (help.item.hovered || help.item.visualFocus)
            })
        }
    }
}
