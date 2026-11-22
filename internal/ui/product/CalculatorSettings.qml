import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

ScrollView {
    id: root
    property var calculatorInfo: ({revision: 0, busy: false, probing: false, saving: false, available: false,
        policy_ready: false,
        status: "unknown", guidance: "", path: "", version: "", interval: 0, refresh_busy: false, error: "", sources: []})
    property string availabilityStatus: "not-loaded"
    property Item intervalControl: null
    signal request(string action, var interval)
    readonly property var intervals: [0, 3600000000000, 7200000000000, 21600000000000,
        43200000000000, 86400000000000]
    readonly property var intervalLabels: ["Off", "1 hour", "2 hours", "6 hours", "12 hours", "24 hours"]
    readonly property var contextActions: [
        ({id: "check-calculator", label: "Check again", enabled: !calculatorInfo.busy && !calculatorInfo.refresh_busy,
            busy: calculatorInfo.probing, destructive: false}),
        ({id: "refresh-rates", label: "Update exchange rates", enabled: !!calculatorInfo.available
            && calculatorInfo.policy_ready && !calculatorInfo.busy && !calculatorInfo.refresh_busy,
            busy: calculatorInfo.refresh_busy, destructive: false})
    ]
    readonly property string actionRevision: JSON.stringify([calculatorInfo.revision, calculatorInfo.busy,
        calculatorInfo.refresh_busy])
    readonly property Item actionFocusControl: intervalControl

    function dispatchAction(id) {
        const action = contextActions.find(value => value.id === id)
        if (!action || !action.enabled || action.busy) return false
        request(id === "check-calculator" ? "probe" : "refresh-rates", calculatorInfo.interval)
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
    component Row: Loader {
        id: row
        property string label: ""
        property string description: ""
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
            item.label = Qt.binding(function() { return row.label })
            item.description = Qt.binding(function() { return row.description })
            item.status = Qt.binding(function() { return row.status })
            item.errorText = Qt.binding(function() { return row.errorText })
            item.anchorId = Qt.binding(function() { return row.anchorId })
            item.pending = Qt.binding(function() { return row.pending })
            item.separator = Qt.binding(function() { return row.separator })
            item.editorComponent = Qt.binding(function() { return row.editor })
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
            onLoaded: {
                item.title = "Exchange rates"
                item.description = "Rates older than 48 hours are stale. Source dates are shown below."
                item.contentComponent = ratesRows
            }
        }
        Loader {
            Layout.fillWidth: true
            Layout.maximumWidth: runixControlStyle.settingsGroupMaxWidth
            Layout.minimumWidth: 0
            sourceComponent: runixSettingsSectionComponent
            onLoaded: {
                item.title = "Calculator runtime"
                item.contentComponent = runtimeRow
            }
        }
        Loader {
            visible: (root.calculatorInfo.sources || []).length > 0
            Layout.fillWidth: true
            Layout.maximumWidth: runixControlStyle.settingsGroupMaxWidth
            Layout.minimumWidth: 0
            sourceComponent: runixSettingsSectionComponent
            onLoaded: {
                item.title = "Exchange rate sources"
                item.contentComponent = sourceRows
            }
        }
    }
    Component {
        id: ratesRows
        ColumnLayout {
            spacing: 0
            Row {
                label: "Automatic rate updates"
                anchorId: "rate-updates"
                description: "Off by default. Manual updates do not change this setting."
                pending: root.calculatorInfo.saving
                errorText: root.calculatorInfo.error
                editor: Component {
                    Loader {
                        id: intervalBox
                        objectName: "settings-calculator-interval"
                        sourceComponent: runixComboBoxComponent
                        onLoaded: {
                            root.intervalControl = item
                            item.Accessible.name = "Automatic rate updates"
                            item.Accessible.description = Qt.binding(function() { return root.calculatorInfo.error })
                            item.model = root.intervalLabels
                            item.currentIndex = Qt.binding(function() {
                                return root.intervals.indexOf(root.calculatorInfo.interval)
                            })
                            item.displayText = Qt.binding(function() {
                                const index = root.intervals.indexOf(root.calculatorInfo.interval)
                                return index < 0 ? "Unavailable" : root.intervalLabels[index]
                            })
                            item.enabled = Qt.binding(function() {
                                return root.calculatorInfo.policy_ready && !root.calculatorInfo.busy
                            })
                            item.activated.connect(function(index) {
                                if (index >= 0 && index < root.intervals.length
                                        && root.calculatorInfo.policy_ready && !root.calculatorInfo.busy)
                                    root.request("interval", root.intervals[index])
                                item.currentIndex = Qt.binding(function() {
                                    return root.intervals.indexOf(root.calculatorInfo.interval)
                                })
                            })
                        }
                    }
                }
            }
            Row {
                label: "Update exchange rates"
                anchorId: "refresh-rates"
                description: "Download rates now, even when automatic updates are Off."
                separator: true
                status: root.calculatorInfo.refresh_busy ? "Updating exchange rates…"
                    : !root.calculatorInfo.available ? "A working calculator runtime is required." : ""
                editor: Component {
                    Loader {
                        objectName: "settings-calculator-refresh"
                        sourceComponent: runixButtonComponent
                        onLoaded: {
                            item.text = "Update exchange rates"
                            item.enabled = Qt.binding(function() { return root.contextActions[1].enabled })
                            item.busy = Qt.binding(function() { return root.contextActions[1].busy })
                            item.clicked.connect(function() { root.dispatchAction("refresh-rates") })
                        }
                    }
                }
            }
        }
    }
    Component {
        id: runtimeRow
        Row {
            label: "Availability"
            anchorId: "calculator-runtime"
            description: root.calculatorInfo.available ? root.calculatorInfo.guidance : ""
            status: root.calculatorInfo.status + (root.calculatorInfo.version ? " · " + root.calculatorInfo.version : "")
            editor: Component {
                ColumnLayout {
                    spacing: runixControlStyle.spacing
                    Loader {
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
                        }
                    }
                    Label {
                        Layout.fillWidth: true
                        visible: root.calculatorInfo.available && text.length > 0
                        text: root.calculatorInfo.path
                        textFormat: Text.PlainText
                        wrapMode: Text.Wrap
                    }
                    Loader {
                        objectName: "settings-calculator-probe"
                        sourceComponent: runixButtonComponent
                        onLoaded: {
                            item.text = "Check again"
                            item.enabled = Qt.binding(function() { return root.contextActions[0].enabled })
                            item.busy = Qt.binding(function() { return root.contextActions[0].busy })
                            item.clicked.connect(function() { root.dispatchAction("check-calculator") })
                        }
                    }
                }
            }
        }
    }
    Component {
        id: sourceRows
        ColumnLayout {
            spacing: 0
            Repeater {
                model: root.calculatorInfo.sources || []
                delegate: Row {
                    id: sourceRow
                    required property var modelData
                    required property int index
                    label: modelData.label || ("Source " + modelData.index)
                    separator: index > 0
                    description: "Quote date: " + (modelData.quote || "unknown")
                    status: modelData.pending ? "Update pending." : ""
                    editor: Component {
                        Label {
                            text: "Check date: " + (sourceRow.modelData.checked || "unknown")
                                + "\nAvailable date: " + (sourceRow.modelData.available || "unknown")
                            textFormat: Text.PlainText
                            color: runixControlStyle.secondary
                            wrapMode: Text.Wrap
                        }
                    }
                    errorText: modelData.error || ""
                }
            }
        }
    }
}
