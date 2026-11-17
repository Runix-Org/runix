import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

FocusScope {
    id: root
    property var state: null
    property var info: state ? JSON.parse(state.snapshot) : ({visible: false})
    property bool selected: false
    property var pressedRevision: null
    activeFocusOnTab: true
    Accessible.role: Accessible.Button
    Accessible.name: info.copyable ? "Copy answer" : "Calculator result"
    Accessible.description: (info.expression || "") + ": " + (info.answer || "")
    Accessible.onPressAction: {
        selectionRequested()
        activated({input_revision: info.input_revision, result_revision: info.result_revision})
    }
    signal moved(int delta)
    signal selectionRequested()
    signal activated(var captured)
    visible: !!info.visible
    implicitHeight: visible ? content.implicitHeight + 16 : 0
    Keys.onUpPressed: function(event) { moved(-1); event.accepted = true }
    Keys.onDownPressed: function(event) { moved(1); event.accepted = true }
    Keys.onReturnPressed: function(event) {
        if (!event.isAutoRepeat) activated({input_revision: info.input_revision, result_revision: info.result_revision})
        event.accepted = true
    }
    Keys.onEnterPressed: function(event) {
        if (!event.isAutoRepeat) activated({input_revision: info.input_revision, result_revision: info.result_revision})
        event.accepted = true
    }
    Rectangle {
        anchors.fill: parent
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
        anchors.margins: -2
        color: "transparent"
        border.width: 2
        border.color: runixControlStyle.focus
        radius: runixControlStyle.radius
        visible: root.activeFocus
    }
    HoverHandler { id: hover }
    TapHandler {
        id: tap
        acceptedButtons: Qt.LeftButton
        onPressedChanged: if (pressed) {
            root.pressedRevision = {input_revision: root.info.input_revision,
                result_revision: root.info.result_revision}
            root.selectionRequested()
        }
        onTapped: if (tapCount === 1) root.activated(root.pressedRevision)
    }
    RowLayout {
        id: content
        anchors.fill: parent
        anchors.margins: runixControlStyle.spacing
        spacing: runixControlStyle.spacing
        ScrollView {
            id: expressionScroll
            Layout.fillWidth: true
            Layout.minimumWidth: 0
            Layout.preferredHeight: Math.min(88, Math.max(36, expressionContent.implicitHeight))
            implicitHeight: Layout.preferredHeight
            contentWidth: availableWidth
            contentHeight: expressionContent.implicitHeight
            clip: true
            ScrollBar.vertical: runixScrollBarComponent.createObject(null)
            ColumnLayout {
                id: expressionContent
                width: Math.max(0, expressionScroll.availableWidth - expressionScroll.effectiveScrollBarWidth)
                Label {
                    Layout.fillWidth: true
                    text: root.info.expression || ""
                    textFormat: Text.PlainText
                    wrapMode: Text.WrapAnywhere
                    color: runixControlStyle.secondary
                }
                Label {
                    visible: !!root.info.warning || !!root.info.refresh_error
                    Layout.fillWidth: true
                    text: [root.info.warning || "", root.info.refresh_error || ""].filter(Boolean).join(" · ")
                    textFormat: Text.PlainText
                    wrapMode: Text.Wrap
                    color: runixControlStyle.hueText("yellow")
                    font.pixelSize: 12
                }
            }
        }
        Rectangle { Layout.fillHeight: true; width: 1; color: runixControlStyle.separator }
        ScrollView {
            id: answerScroll
            Layout.fillWidth: true
            Layout.minimumWidth: 0
            Layout.preferredHeight: Math.min(88, Math.max(36, answerContent.implicitHeight))
            implicitHeight: Layout.preferredHeight
            contentWidth: availableWidth
            contentHeight: answerContent.implicitHeight
            clip: true
            ScrollBar.vertical: runixScrollBarComponent.createObject(null)
            ColumnLayout {
                id: answerContent
                width: Math.max(0, answerScroll.availableWidth - answerScroll.effectiveScrollBarWidth)
                Label {
                    Layout.fillWidth: true
                    text: root.info.answer || "Answer unavailable"
                    textFormat: Text.PlainText
                    wrapMode: root.info.copyable ? Text.WrapAnywhere : Text.Wrap
                    color: runixControlStyle.text
                    font.pixelSize: root.info.copyable ? 20 : 14
                    font.bold: !!root.info.copyable
                    horizontalAlignment: Text.AlignRight
                }
                Label {
                    visible: !!root.info.copyable
                    Layout.fillWidth: true
                    text: (root.info.approximate ? "Approximate" : "Exact")
                        + (root.info.currency ? " · Currency" : "")
                    textFormat: Text.PlainText
                    color: runixControlStyle.secondary
                    font.pixelSize: 12
                    horizontalAlignment: Text.AlignRight
                }
            }
        }
    }
}
