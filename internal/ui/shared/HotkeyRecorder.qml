import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

Popup {
    id: root
    property string label: ""
    property string phase: "waiting"
    property string error: ""
    property string title: "Record shortcut"
    property string itemTitle: ""
    property bool systemManaged: false
    property bool waitingForSystem: false
    signal cancelled()
    signal confirmed()
    property bool explicitClose: false
    property var invokingFocus: null
    modal: true
    focus: true
    closePolicy: waitingForSystem ? Popup.NoAutoClose : Popup.CloseOnEscape | Popup.CloseOnPressOutside
    padding: 16
    width: Math.min(360, Math.max(0, (parent ? parent.width : 360) - 32))
    height: Math.min(content.implicitHeight + topPadding + bottomPadding,
        Math.max(0, parent ? parent.height - 32 : 480))
    x: parent ? Math.round((parent.width - width) / 2) : 0
    y: parent ? Math.round((parent.height - height) / 2) : 0
    background: Rectangle {
        color: runixControlStyle.popup
        border.color: runixControlStyle.popupBorder
        border.width: 1
        radius: runixControlStyle.radius
    }
    function dismiss() {
        explicitClose = true
        close()
    }
    onAboutToShow: invokingFocus = parent && parent.Window ? parent.Window.activeFocusItem : null
    onOpened: Qt.callLater(() => { if (cancelButton.item) cancelButton.item.forceActiveFocus() })
    onClosed: {
        if (!explicitClose) cancelled()
        explicitClose = false
        if (invokingFocus) invokingFocus.forceActiveFocus()
        invokingFocus = null
    }
    onActiveFocusChanged: if (visible && !activeFocus && !waitingForSystem) Qt.callLater(() => {
        if (visible && !activeFocus && !waitingForSystem) close()
    })
    onErrorChanged: if (error.length) Qt.callLater(function() {
        if (documentScroll.contentItem)
            documentScroll.contentItem.contentY = Math.max(0,
                documentScroll.contentHeight - documentScroll.availableHeight)
    })
    contentItem: ColumnLayout {
        id: content
        spacing: 10
        Label {
            Layout.fillWidth: true
            text: root.title
            textFormat: Text.PlainText
            wrapMode: Text.Wrap
            font.bold: true
            color: runixControlStyle.text
        }
        ScrollView {
            id: documentScroll
            Layout.fillWidth: true
            Layout.fillHeight: true
            Layout.minimumHeight: 0
            Layout.preferredHeight: document.implicitHeight
            contentWidth: availableWidth
            contentHeight: document.implicitHeight
            clip: true
            ScrollBar.vertical: runixScrollBarComponent.createObject(null)
            ColumnLayout {
                id: document
                width: documentScroll.availableWidth
                spacing: 10
                Label {
                    Layout.fillWidth: true
                    visible: root.itemTitle.length > 0
                    text: root.itemTitle
                    textFormat: Text.PlainText
                    wrapMode: Text.Wrap
                    color: runixControlStyle.secondary
                }
                Loader {
                    Layout.fillWidth: true
                    sourceComponent: runixKeycapsComponent
                    visible: root.label.length > 0
                    onLoaded: item.text = Qt.binding(() => root.label)
                }
                Label {
                    Layout.fillWidth: true
                    visible: root.label.length === 0
                    text: "No shortcut selected"
                    color: runixControlStyle.secondary
                }
                Label {
                    Layout.fillWidth: true
                    Loader {
                        id: phaseDelay
                        active: root.visible && (root.phase === "saving" || root.phase === "checking")
                        sourceComponent: runixControlStyle.progressDelay
                        onLoaded: item.operationKey = Qt.binding(() => root.phase)
                    }
                    opacity: phaseDelay.item && !phaseDelay.item.elapsed ? 0 : 1
                    text: root.phase === "saving" ? "Saving shortcut…"
                        : root.phase === "checking" ? "Checking shortcut…"
                        : root.phase === "held" ? "Release all keys to continue."
                        : root.phase === "ready" ? "Shortcut ready. Confirm to save."
                        : "Press the shortcut you want to use."
                    textFormat: Text.PlainText
                    wrapMode: Text.Wrap
                    color: root.phase === "saving" || root.phase === "checking"
                        ? runixControlStyle.loader : runixControlStyle.secondary
                }
                Label {
                    Layout.fillWidth: true
                    visible: root.systemManaged
                    text: "Confirm may replace the whole system shortcut session. All shortcuts may stop until you finish the desktop dialog. Other applications may still receive these keys."
                    textFormat: Text.PlainText
                    wrapMode: Text.Wrap
                    color: runixControlStyle.secondary
                }
                Label {
                    Layout.fillWidth: true
                    visible: root.error.length > 0
                    text: root.error
                    textFormat: Text.PlainText
                    wrapMode: Text.Wrap
                    color: runixControlStyle.error
                }
            }
        }
        RowLayout {
            Layout.fillWidth: true
            Item { Layout.fillWidth: true }
            Loader {
                id: cancelButton
                sourceComponent: runixButtonComponent
                onLoaded: {
                    item.text = "Cancel"
                    item.objectName = "recorder-cancel"
                    item.clicked.connect(() => root.close())
                }
            }
            Loader {
                id: confirmButton
                sourceComponent: runixButtonComponent
                onLoaded: {
                    item.text = "Confirm"
                    item.enabled = Qt.binding(() => root.phase === "ready")
                    item.busy = Qt.binding(() => root.phase === "saving")
                    item.clicked.connect(() => root.confirmed())
                    item.objectName = "recorder-confirm"
                }
            }
        }
    }
}
