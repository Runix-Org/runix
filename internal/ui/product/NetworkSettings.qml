import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

ScrollView {
    id: root
    property var info: ({revision: 0, busy: true, config: ({mode: "system", url: "", username: ""}),
        auth_available: false, has_password: false, warning: "", error: ""})
    property Item footerControl: null
    property bool interactionActive: false
    property int editRevision: 0
    property string appliedConfig: ""
    readonly property bool custom: !!modeBox.item && modeBox.item.currentIndex === 2
    readonly property Item actionFocusControl: modeBox.item
    readonly property string actionRevision: JSON.stringify([info.revision, editRevision, interactionActive])
    readonly property var contextActions: [
        {id: "save", label: "Save proxy settings", enabled: !info.busy, busy: info.busy},
        {id: "check", label: "Check secret storage", enabled: !info.busy, busy: false},
        {id: "remove-credentials", label: "Remove saved credentials", enabled: !info.busy
            && info.auth_available && custom && (info.has_password || info.config.username.length > 0),
            busy: false, destructive: true}
    ]

    function send(payload) {
        const owner = commands.itemAt(0)
        if (owner) owner.send(payload)
    }
    function updateActive() { send({action: "active", active: interactionActive}) }
    onInteractionActiveChanged: updateActive()
    function syncForm() {
        if (info.busy) return
        const key = JSON.stringify(info.config)
        if (key === appliedConfig) return
        appliedConfig = key
        if (modeBox.item) modeBox.item.currentIndex = Math.max(0, ["system", "direct", "custom"].indexOf(info.config.mode))
        if (urlField.item) urlField.item.text = info.config.url
        if (usernameField.item) usernameField.item.text = info.config.username
    }
    function dispatchAction(id) {
        if (info.busy || !interactionActive) return false
        if (id === "check") {
            send({action: "check", revision: info.revision})
            return true
        }
        if (id !== "save" && id !== "remove-credentials") return false
        const remove = id === "remove-credentials"
        if (remove && (!info.auth_available || !custom)) return false
        const config = {mode: ["system", "direct", "custom"][modeBox.item.currentIndex],
            url: custom ? urlField.item.text : "",
            username: custom && !remove ? usernameField.item.text : ""}
        const password = custom && !remove ? passwordField.item.text : ""
        passwordField.item.clear()
        send({action: "save", revision: info.revision, config: config,
            password: password, clear_password: remove})
        return true
    }
    function reveal(control) {
        Qt.callLater(function() {
            const view = root.contentItem
            if (!view || !view.contentItem) return
            const point = control.mapToItem(view.contentItem, 0, 0)
            const padding = runixControlStyle.spacing
            let y = view.contentY
            if (point.y - padding < y) y = point.y - padding
            else if (point.y + control.height + padding > y + view.height)
                y = point.y + control.height + padding - view.height
            view.contentY = Math.max(0, Math.min(y, Math.max(0, view.contentHeight - view.height)))
        })
    }
    function prepare(control, name) {
        control.Accessible.name = name
        control.activeFocusChanged.connect(function() { if (control.activeFocus) reveal(control) })
    }
    function fieldsChanged() { editRevision++ }
    function focusFirst() { if (modeBox.item) modeBox.item.forceActiveFocus() }

    Repeater {
        id: commands
        model: networkSettingsState
        delegate: Item {
            readonly property var snapshot: JSON.parse(model.snapshot)
            function send(payload) { model.command = JSON.stringify(payload) }
            onSnapshotChanged: { root.info = snapshot; root.syncForm() }
            Component.onCompleted: root.updateActive()
        }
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
        Label { text: "General"; font.pixelSize: runixControlStyle.headingSize; font.bold: true }
        Label {
            Layout.fillWidth: true
            text: "Network settings apply to exchange rate updates."
            color: runixControlStyle.secondary
            wrapMode: Text.Wrap
        }
        GridLayout {
            id: grid
            Layout.fillWidth: true
            Layout.minimumWidth: 0
            columns: width >= runixControlStyle.formLabelWidth + runixControlStyle.formColumnGap
                + runixControlStyle.formControlMinWidth ? 2 : 1
            columnSpacing: runixControlStyle.formColumnGap
            rowSpacing: runixControlStyle.formRowSpacing
            Label {
                text: "Proxy"
                color: runixControlStyle.secondary
                wrapMode: Text.Wrap
                Layout.preferredWidth: grid.columns === 2 ? runixControlStyle.formLabelWidth : -1
                Layout.fillWidth: grid.columns === 1
                Layout.alignment: Qt.AlignTop
                Layout.topMargin: grid.columns === 2 ? runixControlStyle.spacing : 0
            }
            Loader {
                id: modeBox
                objectName: "network-proxy-mode"
                Layout.fillWidth: true
                Layout.minimumWidth: 0
                sourceComponent: runixComboBoxComponent
                onLoaded: {
                    root.prepare(item, "Proxy")
                    item.model = ["From environment", "No proxy", "Custom proxy"]
                    item.currentIndex = Math.max(0, ["system", "direct", "custom"].indexOf(root.info.config.mode))
                    item.enabled = Qt.binding(function() { return !root.info.busy })
                    item.activated.connect(root.fieldsChanged)
                }
            }
            Label {
                text: "Proxy URL"
                color: runixControlStyle.secondary
                wrapMode: Text.Wrap
                Layout.preferredWidth: grid.columns === 2 ? runixControlStyle.formLabelWidth : -1
                Layout.fillWidth: grid.columns === 1
                Layout.alignment: Qt.AlignTop
                Layout.topMargin: grid.columns === 2 ? runixControlStyle.spacing : 0
            }
            ColumnLayout {
                Layout.fillWidth: true
                Layout.minimumWidth: 0
                spacing: runixControlStyle.spacing
                Loader {
                    id: urlField
                    objectName: "network-proxy-url"
                    Layout.fillWidth: true
                    Layout.minimumWidth: 0
                    sourceComponent: runixTextFieldComponent
                    onLoaded: {
                        root.prepare(item, "Proxy URL")
                        item.text = root.info.config.url
                        item.placeholderText = "socks5h://127.0.0.1:1080"
                        item.enabled = Qt.binding(function() { return !root.info.busy && root.custom })
                        item.textEdited.connect(root.fieldsChanged)
                    }
                }
                Label {
                    Layout.fillWidth: true
                    text: "Use http, https, socks5 or socks5h. Enter login details in the fields below, not in the URL."
                    color: runixControlStyle.secondary
                    wrapMode: Text.Wrap
                }
            }
            Label {
                text: "Username"
                color: runixControlStyle.secondary
                wrapMode: Text.Wrap
                Layout.preferredWidth: grid.columns === 2 ? runixControlStyle.formLabelWidth : -1
                Layout.fillWidth: grid.columns === 1
                Layout.alignment: Qt.AlignTop
                Layout.topMargin: grid.columns === 2 ? runixControlStyle.spacing : 0
            }
            Loader {
                id: usernameField
                objectName: "network-proxy-username"
                Layout.fillWidth: true
                Layout.minimumWidth: 0
                sourceComponent: runixTextFieldComponent
                onLoaded: {
                    root.prepare(item, "Proxy username")
                    item.text = root.info.config.username
                    item.enabled = Qt.binding(function() {
                        return !root.info.busy && root.custom && root.info.auth_available
                    })
                    item.textEdited.connect(root.fieldsChanged)
                }
            }
            Label {
                text: "Password"
                color: runixControlStyle.secondary
                wrapMode: Text.Wrap
                Layout.preferredWidth: grid.columns === 2 ? runixControlStyle.formLabelWidth : -1
                Layout.fillWidth: grid.columns === 1
                Layout.alignment: Qt.AlignTop
                Layout.topMargin: grid.columns === 2 ? runixControlStyle.spacing : 0
            }
            ColumnLayout {
                Layout.fillWidth: true
                Layout.minimumWidth: 0
                spacing: runixControlStyle.spacing
                Loader {
                    id: passwordField
                    objectName: "network-proxy-password"
                    Layout.fillWidth: true
                    Layout.minimumWidth: 0
                    sourceComponent: runixTextFieldComponent
                    onLoaded: {
                        root.prepare(item, "Proxy password")
                        item.echoMode = TextInput.Password
                        item.enabled = Qt.binding(function() {
                            return !root.info.busy && root.custom && root.info.auth_available
                        })
                        item.textEdited.connect(root.fieldsChanged)
                        item.KeyNavigation.tab = Qt.binding(function() { return root.footerControl })
                    }
                }
                Label {
                    Layout.fillWidth: true
                    text: root.info.has_password ? "A password is saved. Leave this field blank to keep it."
                        : "Optional. Passwords are saved only in Secret Service."
                    color: runixControlStyle.secondary
                    wrapMode: Text.Wrap
                }
            }
        }
        Label {
            objectName: "network-proxy-guidance"
            Layout.fillWidth: true
            visible: root.info.warning.length > 0
            text: root.info.warning
            textFormat: Text.PlainText
            color: runixControlStyle.secondary
            wrapMode: Text.Wrap
            Component.onCompleted: root.prepare(this, "Secret storage guidance")
        }
        Label {
            Layout.fillWidth: true
            text: "Local IP addresses, localhost and this machine's hostname bypass the proxy. "
                + "SOCKS5H resolves other names at the proxy."
            color: runixControlStyle.secondary
            wrapMode: Text.Wrap
        }
        Label {
            Layout.fillWidth: true
            visible: root.info.busy
            text: "Checking or saving network settings…"
            color: runixControlStyle.secondary
            wrapMode: Text.Wrap
        }
        Label {
            Layout.fillWidth: true
            visible: root.info.error.length > 0
            text: root.info.error
            textFormat: Text.PlainText
            wrapMode: Text.Wrap
        }
    }
    Component.onCompleted: { root.updateActive(); Qt.callLater(root.focusFirst) }
    Component.onDestruction: send({action: "active", active: false})
}
