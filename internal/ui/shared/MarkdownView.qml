import QtQuick
import QtQuick.Controls

Flickable {
    id: root

    function updateRenderedHTML() {
        const index = runixMarkdownBridge.index(0, 0)
        runixMarkdownBridge.setData(index,
            JSON.stringify({text: text, owner: ownerID,
                width: Math.floor(Math.max(0,
                    width - contentText.leftPadding - contentText.rightPadding))}), Qt.UserRole + 2)
        renderedHTML = runixMarkdownBridge.data(index, Qt.UserRole + 3)
        rendered = true
    }
    Component.onCompleted: if (visible) updateRenderedHTML()
    onTextChanged: if (visible) updateRenderedHTML()
    onVisibleChanged: if (visible) updateRenderedHTML()
    onOwnerIDChanged: if (visible) updateRenderedHTML()
    onWidthChanged: if (visible) updateRenderedHTML()
    property string renderedHTML: ""
    property bool rendered: false
    readonly property alias document: contentText
    property string text: ""
    property string ownerID: ""
    signal linkActivated(string url)
    signal modeToggleRequested()

    clip: true
    boundsBehavior: Flickable.StopAtBounds
    contentWidth: width
    contentHeight: contentText.implicitHeight
    focus: true
    ScrollBar.vertical: runixScrollBarComponent.createObject(null,
        {policy: ScrollBar.AsNeeded})

    TextArea {
        id: contentText
        width: root.width
        text: root.rendered ? root.renderedHTML.replace(/<a href=/g,
            '<a style="color:' + activeAppearance.foregrounds["blue-text"]
                + '; text-decoration:underline" href=') : root.text
        textFormat: root.rendered ? TextEdit.RichText : TextEdit.PlainText
        wrapMode: TextEdit.Wrap
        readOnly: true
        selectByMouse: true
        persistentSelection: true
        onLinkActivated: link => {
            const index = runixMarkdownBridge.index(0, 0)
            runixMarkdownBridge.setData(index, link, Qt.UserRole + 4)
            if (runixMarkdownBridge.data(index, Qt.UserRole + 5)) root.linkActivated(link)
        }
        Keys.onPressed: event => {
            if (event.key === Qt.Key_E && event.modifiers === Qt.ControlModifier) {
                root.modeToggleRequested()
                event.accepted = true
            }
        }
        focus: root.visible
        background: Item {}
        color: runixControlStyle.foreground(contentText)
        selectionColor: activeAppearance.surfaces.selection
        selectedTextColor: runixControlStyle.selectedText
    }
}
