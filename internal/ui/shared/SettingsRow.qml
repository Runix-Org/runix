import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import QtQuick.Window

Control {
    id: row
    property string label: ""
    property string description: ""
    property string status: ""
    property string errorText: ""
    property string anchorId: ""
    property Component editorComponent: null
    property bool pending: false
    property bool pendingVisible: false
    onPendingChanged: {
        pendingVisible = false
        if (pending) pendingDelay.restart()
        else pendingDelay.stop()
    }
    Timer {
        id: pendingDelay
        interval: 200
        onTriggered: row.pendingVisible = row.pending
    }
    property bool separator: false
    default property alias contentData: editors.data
    signal revealRequested(var target)
    padding: runixControlStyle.settingsRowInset
    topPadding: runixControlStyle.settingsRowPadding
    bottomPadding: topPadding
    implicitHeight: Math.max(runixControlStyle.settingsRowMinHeight,
                             contentItem.implicitHeight + topPadding + bottomPadding)
    implicitWidth: runixControlStyle.formLabelWidth + runixControlStyle.formColumnGap
        + runixControlStyle.formControlMinWidth + leftPadding + rightPadding
    readonly property bool stacked: availableWidth < runixControlStyle.formLabelWidth
        + runixControlStyle.formColumnGap + runixControlStyle.formControlMinWidth
    function containsItem(item) {
        for (let current = item; current; current = current.parent) {
            if (current === row) return true
        }
        return false
    }
    function revealFeedback() {
        if (errorText.length > 0 && visible)
            Qt.callLater(function() { row.revealRequested(valueColumn) })
    }
    onErrorTextChanged: revealFeedback()
    Connections {
        target: row.Window.window
        function onActiveFocusItemChanged() {
            const item = row.Window.activeFocusItem
            if (item && (item.focusReason === Qt.TabFocusReason || item.focusReason === Qt.BacktabFocusReason)
                    && row.containsItem(item)) row.revealRequested(valueColumn)
        }
    }
    background: Item {
        Rectangle {
            visible: row.separator
            x: row.leftPadding
            width: Math.max(0, row.width - row.leftPadding - row.rightPadding)
            height: 1
            color: runixControlStyle.separator
        }
    }
    contentItem: GridLayout {
        columns: row.stacked ? 1 : 2
        columnSpacing: runixControlStyle.formColumnGap
        rowSpacing: runixControlStyle.spacing
        ColumnLayout {
            Layout.preferredWidth: row.stacked ? -1 : runixControlStyle.formLabelWidth
            Layout.fillWidth: row.stacked
            Layout.minimumWidth: 0
            Layout.alignment: Qt.AlignTop
            spacing: runixControlStyle.settingsDescriptionGap
            Label {
                Layout.fillWidth: true
                text: row.label
                textFormat: Text.PlainText
                color: runixControlStyle.text
                wrapMode: Text.Wrap
            }
            Label {
                Layout.fillWidth: true
                visible: row.description.length > 0
                text: row.description
                textFormat: Text.PlainText
                color: runixControlStyle.secondary
                wrapMode: Text.Wrap
            }
        }
        ColumnLayout {
            id: valueColumn
            Layout.fillWidth: true
            Layout.minimumWidth: 0
            spacing: runixControlStyle.spacing
            onHeightChanged: row.revealFeedback()
            ColumnLayout {
                id: editors
                Layout.fillWidth: true
                Layout.minimumWidth: 0
                spacing: runixControlStyle.spacing
                Loader {
                    Layout.fillWidth: true
                    Layout.minimumWidth: 0
                    active: row.editorComponent !== null
                    visible: active
                    sourceComponent: row.editorComponent
                }
            }
            Label {
                Layout.fillWidth: true
                visible: row.errorText.length === 0 && (row.pendingVisible || row.status.length > 0)
                text: row.pendingVisible ? "Saving…" : row.status
                textFormat: Text.PlainText
                color: row.pendingVisible ? runixControlStyle.loader : runixControlStyle.secondary
                wrapMode: Text.Wrap
            }
            Loader {
                Layout.fillWidth: true
                Layout.minimumWidth: 0
                active: row.errorText.length > 0
                visible: active
                sourceComponent: runixFieldErrorComponent
                onLoaded: item.text = Qt.binding(function() { return row.errorText })
            }
        }
    }
}
