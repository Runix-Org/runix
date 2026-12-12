import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

ScrollView {
    id: root
    property var calculatorInfo: ({revision: 0, busy: false, probing: false, saving: false, available: false,
        policy_ready: false, interval: 0, refresh_busy: false, error: "", rates_status: "", engine_guidance: ""})
    Loader {
        id: probeDelay
        visible: false
        active: !!root.calculatorInfo.probing
        sourceComponent: runixControlStyle.progressDelay
    }
    readonly property bool showProbe: !!probeDelay.item && probeDelay.item.elapsed
    Loader {
        id: ratesDelay
        visible: false
        active: !!root.calculatorInfo.refresh_busy
        sourceComponent: runixControlStyle.progressDelay
    }
    property string ratesStatus: ""
    Binding on ratesStatus {
        when: !root.calculatorInfo.refresh_busy || (!!ratesDelay.item && ratesDelay.item.elapsed)
        value: root.calculatorInfo.rates_status || ""
        restoreMode: Binding.RestoreNone
    }
    signal request(string action, var interval)
    signal navigate(string object)
    readonly property var intervals: [0, 3600000000000, 7200000000000, 21600000000000,
        43200000000000, 86400000000000]
    readonly property var intervalLabels: ["Off", "Every hour", "Every 2 hours", "Every 6 hours",
        "Every 12 hours", "Every 24 hours"]
    readonly property var contextActions: [
        ({id: "refresh-rates", label: "Update Exchange Rates", semantic: "refresh", enabled: !!calculatorInfo.available
            && !!calculatorInfo.policy_ready && !calculatorInfo.busy && !calculatorInfo.refresh_busy,
            busy: !!calculatorInfo.refresh_busy, destructive: false}),
        ({id: "view-sources", label: "View Exchange Rate Sources", semantic: "details", enabled: true, busy: false, destructive: false}),
        ({id: "show-diagnostics", label: "Show Calculator Diagnostics", semantic: "details", enabled: true, busy: false, destructive: false})
    ]
    readonly property string actionRevision: JSON.stringify([calculatorInfo.revision, calculatorInfo.busy,
        calculatorInfo.refresh_busy])
    property Item intervalControl: null
    readonly property Item actionFocusControl: intervalControl
    function dispatchAction(id) {
        const action = contextActions.find(value => value.id === id)
        if (!action || !action.enabled || action.busy) return false
        if (id === "refresh-rates") request("refresh-rates", calculatorInfo.interval)
        else if (id === "view-sources") navigate("sources")
        else if (id === "show-diagnostics") navigate("diagnostics")
        else return false
        return true
    }
    function reveal(control) {
        const view = contentItem
        const y = control.mapToItem(content, 0, 0).y + content.y
        const inset = runixControlStyle.spacing
        const height = Math.min(control.height, Math.max(0, availableHeight - inset * 2))
        if (y - inset < view.contentY) view.contentY = Math.max(0, y - inset)
        else if (y + height + inset > view.contentY + availableHeight)
            view.contentY = Math.min(Math.max(0, contentHeight - availableHeight),
                                    y + height + inset - availableHeight)
    }
    component SettingRow: Loader {
        id: row
        property string label: ""
        property string status: ""
        property string errorText: ""
        property string anchorId: ""
        property bool pending: false
        property bool separator: false
        property Component editor: null
        Layout.fillWidth: true
        Layout.minimumWidth: 0
        sourceComponent: runixSettingsRowComponent
        onLoaded: {
            item.label = Qt.binding(() => row.label)
            item.status = Qt.binding(() => row.status)
            item.errorText = Qt.binding(() => row.errorText)
            item.anchorId = Qt.binding(() => row.anchorId)
            item.pending = Qt.binding(() => row.pending)
            item.separator = Qt.binding(() => row.separator)
            item.editorComponent = Qt.binding(() => row.editor)
            item.revealRequested.connect(root.reveal)
        }
    }
    ScrollBar.vertical: runixScrollBarComponent.createObject(null)
    background: Item {}
    clip: true
    contentWidth: availableWidth
    contentHeight: content.implicitHeight + runixControlStyle.spacing
    ColumnLayout {
        id: content
        x: runixControlStyle.spacing / 2
        y: runixControlStyle.spacing / 2
        width: Math.max(0, root.availableWidth - runixControlStyle.spacing)
        spacing: runixControlStyle.sectionSpacing
        Loader {
            Layout.fillWidth: true
            Layout.maximumWidth: runixControlStyle.settingsGroupMaxWidth
            Layout.minimumWidth: 0
            sourceComponent: runixSettingsSectionComponent
            onLoaded: { item.title = "Exchange rates"; item.contentComponent = ratesRows }
        }
        Loader {
            Layout.fillWidth: true
            Layout.maximumWidth: runixControlStyle.settingsGroupMaxWidth
            Layout.minimumWidth: 0
            sourceComponent: runixSettingsSectionComponent
            onLoaded: { item.title = "Calculator engine"; item.contentComponent = runtimeRow }
        }
    }
    Component {
        id: ratesRows
        ColumnLayout {
            spacing: 0
            SettingRow {
                label: "Automatic updates"
                anchorId: "rate-updates"
                pending: !!root.calculatorInfo.saving
                errorText: root.calculatorInfo.error || ""
                editor: intervalEditor
            }
            SettingRow {
                label: "Exchange rates"
                anchorId: "refresh-rates"
                separator: true
                status: root.ratesStatus || (root.calculatorInfo.refresh_busy ? "" : "Exchange rates have not been updated yet.")
                editor: refreshEditor
            }
        }
    }
    Component {
        id: intervalEditor
        ColumnLayout {
            spacing: runixControlStyle.settingsDescriptionGap
            Loader {
                objectName: "settings-calculator-interval"
                Layout.fillWidth: true
                sourceComponent: runixComboBoxComponent
                onLoaded: {
                    root.intervalControl = item
                    item.Accessible.name = "Automatic updates"
                    item.model = root.intervalLabels
                    item.currentIndex = Qt.binding(() => root.intervals.indexOf(root.calculatorInfo.interval))
                    item.displayText = Qt.binding(() => {
                        const index = root.intervals.indexOf(root.calculatorInfo.interval)
                        return index < 0 ? "Unavailable" : root.intervalLabels[index]
                    })
                    item.available = Qt.binding(() => !!root.calculatorInfo.policy_ready)
                    item.inputPending = Qt.binding(() => !!root.calculatorInfo.busy)
                    item.activated.connect(index => {
                        if (index >= 0 && index < root.intervals.length && root.calculatorInfo.policy_ready
                                && !root.calculatorInfo.busy) root.request("interval", root.intervals[index])
                        item.currentIndex = Qt.binding(() => root.intervals.indexOf(root.calculatorInfo.interval))
                    })
                }
            }
            Label {
                Layout.fillWidth: true
                text: "Choose how often to update exchange rates."
                textFormat: Text.PlainText
                color: runixControlStyle.secondary
                wrapMode: Text.Wrap
            }
        }
    }
    Component {
        id: refreshEditor
        Loader {
            objectName: "settings-calculator-refresh"
            sourceComponent: runixButtonComponent
            onLoaded: {
                item.text = "Update now"
                item.available = Qt.binding(() => !!root.calculatorInfo.available && !!root.calculatorInfo.policy_ready)
                item.inputPending = Qt.binding(() => !!root.calculatorInfo.busy || !!root.calculatorInfo.refresh_busy)
                item.busy = Qt.binding(() => !!root.calculatorInfo.refresh_busy)
                item.clicked.connect(() => root.dispatchAction("refresh-rates"))
            }
        }
    }
    Component {
        id: runtimeRow
        SettingRow {
            label: "Status"
            anchorId: "calculator-runtime"
            editor: runtimeContent
        }
    }
    Component {
        id: runtimeContent
        ColumnLayout {
            spacing: runixControlStyle.settingsDescriptionGap
            RowLayout {
                Layout.fillWidth: true
                spacing: runixControlStyle.spacing
                Loader {
                    Layout.preferredWidth: runixControlStyle.spacing * 2
                    Layout.preferredHeight: runixControlStyle.spacing * 2
                    sourceComponent: runixIconComponent
                    onLoaded: {
                        item.source = Qt.binding(() => root.showProbe ? "runix-icon:loader-circle"
                            : root.calculatorInfo.available ? "runix-icon:circle-check" : "runix-icon:triangle-alert")
                        item.color = Qt.binding(() => root.showProbe ? runixControlStyle.loader
                            : runixControlStyle.hueIcon(root.calculatorInfo.available ? "green" : "yellow"))
                    }
                }
                Label {
                    Layout.fillWidth: true
                    text: root.showProbe ? "Checking…" : root.calculatorInfo.available ? "Ready" : "Unavailable"
                    textFormat: Text.PlainText
                    wrapMode: Text.Wrap
                }
            }
            Label {
                Layout.fillWidth: true
                text: root.showProbe ? "Checking the calculator engine."
                    : root.calculatorInfo.available ? "Powered by libqalculate."
                    : "Could not load the calculator engine."
                        + (root.calculatorInfo.engine_guidance ? "\n" + root.calculatorInfo.engine_guidance : "")
                textFormat: Text.PlainText
                color: runixControlStyle.secondary
                wrapMode: Text.Wrap
            }
            Flow {
                Layout.fillWidth: true
                visible: !root.calculatorInfo.available && !root.showProbe
                spacing: runixControlStyle.spacing
                Loader {
                    objectName: "settings-calculator-probe"
                    sourceComponent: runixButtonComponent
                    onLoaded: {
                        item.text = "Try again"
                        item.inputPending = Qt.binding(() => !!root.calculatorInfo.busy || !!root.calculatorInfo.refresh_busy)
                        item.clicked.connect(() => root.request("probe", root.calculatorInfo.interval))
                    }
                }
                Loader {
                    sourceComponent: runixButtonComponent
                    onLoaded: {
                        item.text = "Show details"
                        item.clicked.connect(() => root.dispatchAction("show-diagnostics"))
                    }
                }
            }
        }
    }
}
