import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

Item {
    id: root
    property var calculatorInfo: ({sources: [], diagnostics: ""})
    property string mode: "sources"
    Loader {
        id: progressDelay
        active: !!root.calculatorInfo.refresh_busy
        sourceComponent: runixControlStyle.progressDelay
    }
    readonly property bool progressVisible: !!progressDelay.item && progressDelay.item.elapsed
    signal request(string action, var interval)
    readonly property var contextActions: mode === "diagnostics" ? [
        ({id: "probe", label: "Check Again", semantic: "check", enabled: !calculatorInfo.busy && !calculatorInfo.refresh_busy,
            busy: !!calculatorInfo.probing, destructive: false})
    ] : []
    readonly property string actionRevision: JSON.stringify([mode, calculatorInfo.revision,
        calculatorInfo.busy, calculatorInfo.refresh_busy])
    readonly property Item actionFocusControl: document.item ? document.item.focusControl : null
    readonly property var contentItem: document.item ? document.item.scrollView : null
    function dispatchAction(id) {
        const action = contextActions.find(value => value.id === id)
        if (!action || !action.enabled || action.busy) return false
        request("probe", calculatorInfo.interval)
        return true
    }
    Loader {
        id: document
        anchors.fill: parent
        sourceComponent: runixDetailViewComponent
        onLoaded: pageContent.createObject(item.contentItem)
    }
    Component {
        id: pageContent
        Loader {
            width: parent.width
            sourceComponent: root.mode === "sources" ? sourceDocument : diagnosticDocument
        }
    }
    component TableCell: Label {
        Layout.fillWidth: true
        Layout.minimumWidth: 0
        Layout.preferredWidth: 1
        Layout.alignment: Qt.AlignTop
        textFormat: Text.PlainText
        wrapMode: Text.Wrap
    }
    Component {
        id: sourceDocument
        Column {
            width: parent.width
            spacing: runixControlStyle.sectionSpacing
            Column {
                objectName: "settings-calculator-sources-table"
                width: parent.width
                spacing: runixControlStyle.formRowSpacing
                RowLayout {
                    objectName: "settings-calculator-sources-header"
                    width: parent.width
                    spacing: runixControlStyle.formColumnGap
                    TableCell { text: "Source"; color: runixControlStyle.secondary; font.weight: Font.Medium }
                    TableCell { text: "Rate date"; color: runixControlStyle.secondary; font.weight: Font.Medium }
                    TableCell { text: "Status"; color: runixControlStyle.secondary; font.weight: Font.Medium }
                }
                Repeater {
                    model: root.calculatorInfo.sources || []
                    delegate: RowLayout {
                        required property var modelData
                        objectName: "settings-calculator-source-row"
                        width: parent.width
                        spacing: runixControlStyle.formColumnGap
                        TableCell { text: modelData.label || ("Source " + modelData.index) }
                        TableCell { text: modelData.quote || "Unknown" }
                        TableCell { text: modelData.status || "No data" }
                    }
                }
            }
            Loader {
                width: parent.width
                visible: !(root.calculatorInfo.sources || []).length
                sourceComponent: visible ? runixDetailTextComponent : null
                onLoaded: item.text = "No exchange rate sources are available."
            }
            Repeater {
                model: root.calculatorInfo.sources || []
                delegate: Loader {
                    id: source
                    required property var modelData
                    width: parent.width
                    sourceComponent: runixDetailSectionComponent
                    onLoaded: {
                        item.heading = Qt.binding(() => source.modelData.label || ("Source " + source.modelData.index))
                        sourceDetails.createObject(item.contentItem, {source: Qt.binding(() => source.modelData)})
                    }
                }
            }
        }
    }
    Component {
        id: sourceDetails
        Loader {
            id: details
            property var source
            width: parent.width
            sourceComponent: runixDetailTextComponent
            onLoaded: {
                item.text = Qt.binding(() => "Rate date: " + (details.source.quote || "Unknown")
                    + "\nLast successful update: " + (details.source.checked || "Unknown")
                    + "\nAvailable data timestamp: " + (details.source.available || "Unknown")
                    + "\nLast update attempt (all sources): " + (details.source.attempted || "Unknown")
                    + "\nStatus: " + (details.source.status || "No data")
                    + (root.progressVisible && details.source.pending ? "\nUpdating exchange rates…" : "")
                    + (details.source.error ? "\nUpdate error: " + details.source.error : ""))
                item.technical = true
            }
        }
    }
    Component {
        id: diagnosticDocument
        Column {
            width: parent.width
            spacing: runixControlStyle.formRowSpacing
            Loader {
                width: parent.width
                sourceComponent: runixDetailTextComponent
                onLoaded: {
                    item.text = Qt.binding(() => root.calculatorInfo.diagnostics || "No diagnostics are available.")
                    item.technical = true
                }
            }
            Loader {
                objectName: "settings-calculator-information-probe"
                sourceComponent: runixButtonComponent
                onLoaded: {
                    item.text = "Check again"
                    item.available = Qt.binding(() => root.contextActions.length > 0)
                    item.inputPending = Qt.binding(() => !!root.calculatorInfo.busy || !!root.calculatorInfo.refresh_busy)
                    item.busy = Qt.binding(() => !!root.calculatorInfo.probing)
                    item.clicked.connect(() => root.dispatchAction("probe"))
                }
            }
        }
    }
}
