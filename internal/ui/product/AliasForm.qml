import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

ScrollView {
    id: root
    property var info: ({active: false, instance: 0, revision: 0, busy: false,
        editing: false, title: "", icon: "", text: "", error: "", submit_sequence: 0})
    property Item focusControl: aliasField.item
    property Item footerControl: null
    property bool interactionActive: false
    property int observedInstance: -1
    property int observedSubmit: 0
    property bool applyingSnapshot: false
    property bool submitIssued: false
    property int focusedInstance: -1
    Repeater {
        id: commands
        model: aliasState
        delegate: Item {
            readonly property var snapshot: JSON.parse(model.snapshot)
            onSnapshotChanged: root.updateSnapshot(snapshot)
            Component.onCompleted: root.updateSnapshot(snapshot)
            function send(action, values) {
                const command = Object.assign({action: action}, values || ({}))
                if (action !== "open") {
                    command.instance = root.info.instance
                    command.revision = root.info.revision
                }
                model.command = JSON.stringify(command)
            }
        }
    }
    function request(action, values) {
        const bridge = commands.itemAt(0)
        if (!bridge) return false
        bridge.send(action, values || ({}))
        return true
    }
    function updateSnapshot(value) {
        const instance = Number(value.instance || 0)
        const newlyActive = !!value.active && (!info.active || instance !== observedInstance)
        const previousSubmit = observedSubmit
        const previousBusy = !!info.busy
        const previousError = info.error || ""
        const editing = !!value.editing
        applyingSnapshot = true
        info = value
        observedInstance = instance
        observedSubmit = Number(value.submit_sequence || 0)
        if (!value.active || newlyActive || previousBusy && !value.busy
                || !value.busy && observedSubmit > previousSubmit) submitIssued = false
        if (newlyActive) Qt.callLater(root.ensureFocus)
        if (observedSubmit > previousSubmit) Qt.callLater(function() { root.revealError(true) })
        else if (previousError !== (value.error || "") && aliasField.item && aliasField.item.activeFocus)
            Qt.callLater(function() { root.revealError(false) })
        applyingSnapshot = false
    }
    function focusAlias(selectText) {
        if (!interactionActive || !aliasField.item) return
        aliasField.item.forceActiveFocus()
        if (selectText) aliasField.item.selectAll()
    }
    function ensureFocus() {
        if (!interactionActive || !info.active || !aliasField.item) return
        if (focusedInstance !== Number(info.instance)) {
            focusedInstance = Number(info.instance)
            focusAlias(!!info.editing)
        } else if (!aliasField.item.activeFocus) aliasField.item.forceActiveFocus()
    }
    function activateSave() {
        if (!info.active || info.busy || submitIssued || !footerControl) return false
        footerControl.clicked()
        return true
    }
    function submit() {
        if (!info.active || info.busy || submitIssued) return false
        submitIssued = true
        if (aliasField.item) request("submit", {text: aliasField.item.text})
        return true
    }
    function cancel() {
        if (!info.active || info.busy) return false
        return request("cancel", {text: aliasField.item ? aliasField.item.text : info.text})
    }
    function editDraft() {
        if (applyingSnapshot || !info.active || info.busy || !aliasField.item) return
        submitIssued = false
        request("edit", {text: aliasField.item.text})
    }
    function revealError(focusField) {
        if (!interactionActive || !aliasField.item) return
        if (focusField) aliasField.item.forceActiveFocus()
        const view = root.contentItem
        const fieldPoint = aliasField.item.mapToItem(view.contentItem, 0, 0)
        const helper = errorHelper.item
        const helperPoint = helper ? helper.mapToItem(view.contentItem, 0, 0) : fieldPoint
        const top = fieldPoint.y
        const bottom = helper ? helperPoint.y + helper.height : fieldPoint.y + aliasField.item.height
        if (top < view.contentY) view.contentY = top
        else if (bottom > view.contentY + view.height) view.contentY = bottom - view.height
    }
    ScrollBar.vertical: runixScrollBarComponent.createObject(null)
    background: Item {}
    clip: true
    contentWidth: availableWidth
    contentHeight: content.implicitHeight + 8
    ColumnLayout {
        id: content
        x: 4; y: 4
        width: Math.max(0, root.availableWidth - root.effectiveScrollBarWidth - 8)
        spacing: runixControlStyle.formRowSpacing
        RowLayout {
            Layout.fillWidth: true
            spacing: runixControlStyle.spacing
            Image {
                source: root.info.icon || ""
                sourceSize.width: 32
                sourceSize.height: 32
                Layout.preferredWidth: 32
                Layout.preferredHeight: 32
                visible: !!root.info.icon
            }
            Label {
                Layout.fillWidth: true
                text: root.info.title || ""
                textFormat: Text.PlainText
                wrapMode: Text.Wrap
                font.pixelSize: runixControlStyle.headingSize
            }
        }
        GridLayout {
            id: aliasRow
            Layout.fillWidth: true
            Layout.minimumWidth: 0
            columns: width >= runixControlStyle.formLabelWidth
                + runixControlStyle.formColumnGap + runixControlStyle.formControlMinWidth ? 2 : 1
            columnSpacing: runixControlStyle.formColumnGap
            rowSpacing: runixControlStyle.spacing
            Label {
                text: "Alias"
                textFormat: Text.PlainText
                color: runixControlStyle.secondary
                wrapMode: Text.Wrap
                Layout.preferredWidth: aliasRow.columns === 2 ? runixControlStyle.formLabelWidth : -1
                Layout.fillWidth: aliasRow.columns === 1
                Layout.alignment: Qt.AlignTop
                Layout.topMargin: aliasRow.columns === 2 ? runixControlStyle.spacing : 0
            }
            ColumnLayout {
                Layout.fillWidth: true
                Layout.minimumWidth: 0
                spacing: runixControlStyle.spacing
                Loader {
                    id: aliasField
                    objectName: "alias-form-input"
                    Layout.fillWidth: true
                    sourceComponent: runixTextFieldComponent
                    onLoaded: {
                        item.Accessible.name = "Alias"
                        item.enabled = Qt.binding(function() { return root.info.active && !root.info.busy })
                        item.text = root.info.text || ""
                        item.errorText = root.info.error || ""
                        item.textChanged.connect(function() { root.editDraft() })
                        item.accepted.connect(function() { root.activateSave() })
                        item.Keys.pressed.connect(function(event) {
                            if (event.key !== Qt.Key_Return && event.key !== Qt.Key_Enter) return
                            if (!event.isAutoRepeat) root.activateSave()
                            event.accepted = true
                        })
                        item.KeyNavigation.priority = KeyNavigation.BeforeItem
                        item.KeyNavigation.tab = Qt.binding(function() { return root.footerControl })
                        Qt.callLater(root.ensureFocus)
                    }
                    Connections {
                        target: root
                        function onInfoChanged() {
                            if (!aliasField.item) return
                            if (!aliasField.item.activeFocus && aliasField.item.text !== (root.info.text || ""))
                                aliasField.item.text = root.info.text || ""
                            aliasField.item.errorText = root.info.error || ""
                        }
                    }
                }
                Loader {
                    id: errorHelper
                    Layout.fillWidth: true
                    visible: !!root.info.error
                    sourceComponent: runixFieldErrorComponent
                    onLoaded: item.text = Qt.binding(function() { return root.info.error || "" })
                    onHeightChanged: {
                        if (root.interactionActive && aliasField.item && aliasField.item.activeFocus)
                            Qt.callLater(function() { root.revealError(false) })
                    }
                    onVisibleChanged: {
                        if (root.interactionActive && aliasField.item && aliasField.item.activeFocus)
                            Qt.callLater(function() { root.revealError(false) })
                    }
                }
                Label {
                    Layout.fillWidth: true
                    text: "Type this alias in search to find this item."
                    textFormat: Text.PlainText
                    wrapMode: Text.Wrap
                    color: runixControlStyle.secondary
                }
            }
        }
    }
}
