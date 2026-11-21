import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

ScrollView {
    id: root
    property var calculatorInfo: ({revision: 0, busy: false, probing: false, saving: false, available: false,
        policy_ready: false,
        status: "unknown", guidance: "", path: "", version: "", interval: 0, refresh_busy: false, error: "", sources: []})
    property string availabilityStatus: "not-loaded"
    property Item footerControl: null
    signal request(string action, var interval)
    readonly property var intervals: [0, 3600000000000, 7200000000000, 21600000000000,
        43200000000000, 86400000000000]
    readonly property var intervalLabels: ["Off", "1 hour", "2 hours", "6 hours", "12 hours", "24 hours"]
    property var selectedInterval: calculatorInfo.interval
    readonly property var contextActions: [
        ({id: "check-calculator", label: "Check again", enabled: !calculatorInfo.busy && !calculatorInfo.refresh_busy,
            busy: calculatorInfo.probing, destructive: false}),
        ({id: "refresh-rates", label: "Update exchange rates", enabled: !!calculatorInfo.available
            && calculatorInfo.policy_ready && !calculatorInfo.busy && !calculatorInfo.refresh_busy,
            busy: calculatorInfo.refresh_busy, destructive: false})
    ]
    readonly property string actionRevision: JSON.stringify([calculatorInfo.revision, calculatorInfo.busy,
        calculatorInfo.refresh_busy, selectedInterval])
    readonly property Item actionFocusControl: intervalBox.item

    onCalculatorInfoChanged: {
        selectedInterval = calculatorInfo.interval
        intervalBox.refresh()
    }
    onSelectedIntervalChanged: intervalBox.refresh()

    function dispatchAction(id) {
        if (id === "check-calculator") {
            if (calculatorInfo.busy || calculatorInfo.refresh_busy) return false
            request("probe", calculatorInfo.interval)
            return true
        }
        if (id === "refresh-rates") {
            if (!calculatorInfo.available || !calculatorInfo.policy_ready
                    || calculatorInfo.busy || calculatorInfo.refresh_busy) return false
            request("refresh-rates", calculatorInfo.interval)
            return true
        }
        return false
    }
    function prepare(control) {
        control.activeFocusChanged.connect(function() {
            if (!control.activeFocus) return
            Qt.callLater(function() {
                const view = root.contentItem
                const point = control.mapToItem(view.contentItem, 0, 0)
                const padding = runixControlStyle.spacing
                let y = view.contentY
                if (point.y - padding < y) y = point.y - padding
                else if (point.y + control.height + padding > y + view.height)
                    y = point.y + control.height + padding - view.height
                view.contentY = Math.max(0, Math.min(y, Math.max(0, view.contentHeight - view.height)))
            })
        })
        control.KeyNavigation.priority = KeyNavigation.BeforeItem
        control.KeyNavigation.tab = Qt.binding(function() { return root.footerControl })
    }

    ScrollBar.vertical: runixScrollBarComponent.createObject(null)
    background: Item {}
    clip: true
    contentWidth: availableWidth
    contentHeight: content.implicitHeight + 8

    ColumnLayout {
        id: content
        x: 4; y: 4
        width: Math.max(0, root.availableWidth - 8)
        spacing: runixControlStyle.formRowSpacing

        Label { text: "Calculator"; font.pixelSize: runixControlStyle.headingSize; font.bold: true }
        Label {
            Layout.fillWidth: true
            text: root.calculatorInfo.status + (root.calculatorInfo.version ? " · " + root.calculatorInfo.version : "")
            textFormat: Text.PlainText
            wrapMode: Text.Wrap
        }
        Loader {
            id: availabilityState
            Layout.fillWidth: true
            Layout.minimumWidth: 0
            visible: root.calculatorInfo.probing || !root.calculatorInfo.available
            sourceComponent: visible ? runixEmptyStateComponent : null
            onLoaded: {
                item.kind = Qt.binding(function() {
                    return root.calculatorInfo.probing ? "loading"
                        : root.availabilityStatus === "load-failure" ? "error" : "configuration"
                })
                item.title = Qt.binding(function() {
                    return root.calculatorInfo.probing ? "Checking calculator availability…"
                        : root.availabilityStatus === "load-failure" ? "Calculator is not available"
                        : "Calculator setup needs attention"
                })
                item.description = Qt.binding(function() { return root.calculatorInfo.guidance })
                item.actionText = Qt.binding(function() { return root.calculatorInfo.probing ? "" : "Check again" })
                item.actionEnabled = Qt.binding(function() {
                    return !root.calculatorInfo.busy && !root.calculatorInfo.refresh_busy
                })
                item.actionRequested.connect(function() { root.dispatchAction("check-calculator") })
                item.actionControlChanged.connect(function() {
                    if (item.actionControl) root.prepare(item.actionControl)
                })
                if (item.actionControl) root.prepare(item.actionControl)
            }
        }
        Label {
            Layout.fillWidth: true
            visible: root.calculatorInfo.available
            text: root.calculatorInfo.path
            textFormat: Text.PlainText
            wrapMode: Text.Wrap
        }
        Label {
            Layout.fillWidth: true
            visible: text.length > 0 && !root.calculatorInfo.probing
            text: root.calculatorInfo.busy ? "Working…"
                : root.calculatorInfo.refresh_busy ? "Updating exchange rates…" : ""
            color: runixControlStyle.secondary
            wrapMode: Text.Wrap
        }
        Label {
            Layout.fillWidth: true
            visible: root.calculatorInfo.error.length > 0
            text: root.calculatorInfo.error
            textFormat: Text.PlainText
            wrapMode: Text.Wrap
        }

        GridLayout {
            Layout.fillWidth: true
            Layout.minimumWidth: 0
            columns: width >= runixControlStyle.formLabelWidth + runixControlStyle.formColumnGap
                + runixControlStyle.formControlMinWidth ? 2 : 1
            columnSpacing: runixControlStyle.formColumnGap
            rowSpacing: runixControlStyle.spacing
            Label {
                text: "Automatic rate updates"
                color: runixControlStyle.secondary
                wrapMode: Text.Wrap
                Layout.preferredWidth: parent.columns === 2 ? runixControlStyle.formLabelWidth : -1
                Layout.fillWidth: parent.columns === 1
                Layout.alignment: Qt.AlignTop
                Layout.topMargin: parent.columns === 2 ? runixControlStyle.spacing : 0
            }
            ColumnLayout {
                Layout.fillWidth: true
                Layout.minimumWidth: 0
                spacing: runixControlStyle.spacing
                Loader {
                    id: intervalBox
                    objectName: "settings-calculator-interval"
                    Layout.fillWidth: true
                    Layout.minimumWidth: 0
                    sourceComponent: runixComboBoxComponent
                    onLoaded: {
                        item.Accessible.name = "Automatic rate updates"
                        item.model = root.intervalLabels
                        item.activated.connect(function(index) {
                            if (index < 0 || index >= root.intervals.length) return
                            const interval = root.intervals[index]
                            root.request("interval", interval)
                            refresh()
                        })
                        root.prepare(item)
                        refresh()
                    }
                    function refresh() {
                        if (!item) return
                        item.currentIndex = root.intervalLabels.indexOf(root.intervalLabels[
                            root.intervals.indexOf(root.selectedInterval)])
                        if (item.currentIndex < 0) item.currentIndex = 0
                        item.enabled = root.calculatorInfo.policy_ready
                            && !root.calculatorInfo.saving && !root.calculatorInfo.busy
                        item.displayText = root.intervalLabels[item.currentIndex]
                    }
                }
                Label {
                    Layout.fillWidth: true
                    text: root.calculatorInfo.saving ? "Saving update policy…"
                        : "Automatic updates are off by default. Manual updates work when Off is selected."
                    color: runixControlStyle.secondary
                    wrapMode: Text.Wrap
                }
                Label {
                    Layout.fillWidth: true
                    text: "Rates older than 48 hours are stale. Check and available dates are shown for each source."
                    color: runixControlStyle.secondary
                    wrapMode: Text.Wrap
                }
            }
        }
        Label {
            text: "Exchange rate sources"
            font.pixelSize: runixControlStyle.headingSize
            font.bold: true
            Layout.topMargin: runixControlStyle.spacing
        }
        Repeater {
            model: root.calculatorInfo.sources || []
            delegate: ColumnLayout {
                Layout.fillWidth: true
                Layout.minimumWidth: 0
                spacing: runixControlStyle.spacing
                Label {
                    Layout.fillWidth: true
                    text: modelData.label || ("Source " + modelData.index)
                    font.bold: true
                    textFormat: Text.PlainText
                    wrapMode: Text.Wrap
                }
                Label {
                    Layout.fillWidth: true
                    text: "Quote date: " + (modelData.quote || "unknown")
                        + " · Check date: " + (modelData.checked || "unknown")
                        + " · Available date: " + (modelData.available || "unknown")
                    color: runixControlStyle.secondary
                    textFormat: Text.PlainText
                    wrapMode: Text.Wrap
                }
                Label {
                    Layout.fillWidth: true
                    visible: !!modelData.error || !!modelData.pending
                    text: modelData.pending ? "Update pending." : (modelData.error || "")
                    color: runixControlStyle.text
                    textFormat: Text.PlainText
                    wrapMode: Text.Wrap
                }
            }
        }
    }

}
