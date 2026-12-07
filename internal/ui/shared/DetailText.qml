import QtQuick
import QtQuick.Controls

Item {
    id: root
    property string text: ""
    property string label: ""
    property bool compact: false
    property bool technical: false
    property bool code: false
    property bool copyEnabled: false
    property string copyLabel: label ? "Copy " + label.toLowerCase() : "Copy value"
    property string valueID: ""
    signal copyRequested(string value, string valueID)
    readonly property alias editor: value
    readonly property alias copyControl: copyButton.item
    readonly property real reservedCopyWidth: copyEnabled ? runixControlStyle.fieldHeight + runixControlStyle.spacing : 0
    readonly property bool stacked: !compact || width < runixControlStyle.formLabelWidth
        + runixControlStyle.formColumnGap + runixControlStyle.formControlMinWidth
    readonly property bool copyRevealed: hover.hovered || activeFocus || value.activeFocus
        || !!copyButton.item && copyButton.item.activeFocus
    visible: text.length > 0
    implicitHeight: text.length > 0 ? Math.max(value.y + Math.max(value.height,
        copyEnabled ? runixControlStyle.fieldHeight : 0), caption.visible ? caption.height : 0) : 0
    implicitWidth: 280
    HoverHandler { id: hover }
    Text {
        id: caption
        visible: root.label.length > 0
        text: root.label
        textFormat: Text.PlainText
        color: runixControlStyle.secondary
        font: Qt.application.font
        width: root.stacked ? Math.max(0, root.width - root.reservedCopyWidth)
            : runixControlStyle.formLabelWidth
        wrapMode: Text.Wrap
    }
    Rectangle {
        visible: root.code
        x: value.x
        y: value.y
        width: value.width
        height: value.height
        radius: runixControlStyle.radius
        color: runixControlStyle.surface
    }
    TextEdit {
        id: value
        x: !root.stacked && caption.visible ? caption.width + runixControlStyle.formColumnGap : 0
        y: root.stacked && caption.visible ? caption.height + runixControlStyle.spacing / 2 : 0
        width: Math.max(0, root.width - x - root.reservedCopyWidth)
        height: Math.ceil(contentHeight)
        text: root.text
        textFormat: TextEdit.PlainText
        readOnly: true
        selectByMouse: true
        selectByKeyboard: true
        persistentSelection: true
        activeFocusOnTab: false
        wrapMode: TextEdit.Wrap
        horizontalAlignment: root.compact && !root.stacked ? TextEdit.AlignRight : TextEdit.AlignLeft
        color: runixControlStyle.text
        selectionColor: runixControlStyle.selection
        selectedTextColor: runixControlStyle.selectedText
        font.family: root.technical || root.code ? "monospace" : Qt.application.font.family
        font.pointSize: Qt.application.font.pointSize
        Accessible.name: root.label
        Accessible.readOnly: true
    }
    Loader {
        id: copyButton
        anchors.right: parent.right
        y: value.y
        width: runixControlStyle.fieldHeight
        height: runixControlStyle.fieldHeight
        active: root.copyEnabled
        opacity: root.copyRevealed ? 1 : 0
        sourceComponent: runixButtonComponent
        onLoaded: {
            item.iconOnly = true
            item.iconName = "copy"
            item.text = Qt.binding(() => root.copyLabel)
            item.Accessible.name = Qt.binding(() => root.copyLabel)
            item.focusPolicy = Qt.TabFocus
            item.showActiveFocus = true
            item.clicked.connect(() => root.copyRequested(root.text, root.valueID))
        }
    }
    Loader {
        active: root.copyEnabled
        sourceComponent: runixToolTipComponent
        onLoaded: {
            item.parent = copyButton.item
            item.text = Qt.binding(() => root.copyLabel)
            item.visible = Qt.binding(() => !!copyButton.item
                && (copyButton.item.hovered || copyButton.item.activeFocus))
        }
    }
}
