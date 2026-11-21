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
    property bool applyingSnapshot: false
    property var touched: ({})
    property bool submitted: false
    property int observedSaved: 0
    property int observedInvalidSubmit: 0
    property bool savedFeedback: false
    readonly property bool dirty: !applyingSnapshot && appliedConfig.length > 0
        && !!modeBox.item && !!urlField.item && !!usernameField.item && !!passwordField.item
        && (draft(false).mode !== info.config.mode || draft(false).url !== info.config.url
            || draft(false).username !== info.config.username || passwordField.item.text.length > 0)
    function discardDraft() {
        appliedConfig = ""
        syncForm()
        editRevision++
    }
    readonly property string operationMessage: info.busy ? "Checking or saving network settings…"
        : info.error.length > 0 ? "Your changes were not saved. Open notification details, then try again."
        : savedFeedback ? info.connection_checked
            ? "Proxy settings saved. Server connection checked; forwarding and login were not tested."
            : "Proxy settings saved." : ""
    function fieldError(field) {
        return (submitted || touched[field]) && info.field_errors ? info.field_errors[field] || "" : ""
    }
    function draft(remove) {
        return {mode: ["system", "direct", "custom"][modeBox.item.currentIndex],
            url: custom ? urlField.item.text : "",
            username: custom && !remove ? usernameField.item.text : ""}
    }
    function updateSnapshot(snapshot) {
        info = snapshot
        const saved = Number(info.saved || 0)
        if (saved !== observedSaved) {
            savedFeedback = true
            Qt.callLater(function() { root.reveal(operationStatus) })
        } else if (!info.busy && info.error.length > 0) {
            Qt.callLater(function() { root.reveal(operationStatus) })
        }
        syncForm()
        if (Number(info.invalid_submit || 0) !== observedInvalidSubmit) {
            observedInvalidSubmit = Number(info.invalid_submit || 0)
            Qt.callLater(function() {
                const order = [["mode", modeBox.item], ["url", urlField.item],
                    ["username", usernameField.item], ["password", passwordField.item]]
                for (const entry of order) {
                    if (root.fieldError(entry[0]) && entry[1].enabled) {
                        entry[1].forceActiveFocus()
                        root.reveal(entry[1])
                        break
                    }
                }
            })
        }
    }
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
        const saved = Number(info.saved || 0)
        if (appliedConfig.length > 0 && saved === observedSaved) return
        applyingSnapshot = true
        appliedConfig = JSON.stringify(info.config)
        observedSaved = saved
        touched = ({})
        submitted = false
        if (modeBox.item) modeBox.item.currentIndex = Math.max(0, ["system", "direct", "custom"].indexOf(info.config.mode))
        if (urlField.item) urlField.item.text = info.config.url
        if (usernameField.item) usernameField.item.text = info.config.username
        if (passwordField.item) passwordField.item.clear()
        applyingSnapshot = false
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
        submitted = true
        const config = draft(remove)
        const password = custom && !remove ? passwordField.item.text : ""
        send({action: "save", revision: info.revision, config: config,
            password: password, clear_password: remove})
        return true
    }
    function reveal(control) {
        Qt.callLater(function() {
            const view = root.contentItem
            if (!view || !view.contentItem) return
            let target = control
            while (target.parent && target.parent !== grid && target.parent !== content) target = target.parent
            if (target.height > view.height) target = control
            const point = target.mapToItem(view.contentItem, 0, 0)
            const padding = runixControlStyle.spacing
            let y = view.contentY
            if (point.y - padding < y) y = point.y - padding
            else if (point.y + target.height + padding > y + view.height)
                y = point.y + target.height + padding - view.height
            view.contentY = Math.max(0, Math.min(y, Math.max(0, view.contentHeight - view.height)))
        })
    }
    function prepare(control, name) {
        control.Accessible.name = name
        control.activeFocusChanged.connect(function() { if (control.activeFocus) reveal(control) })
    }
    function fieldsChanged(field) {
        if (applyingSnapshot || info.busy) return
        savedFeedback = false
        editRevision++
        touched = Object.assign({}, touched, {[field]: true})
        send({action: "validate", revision: info.revision, config: draft(false),
            password: custom ? passwordField.item.text : ""})
    }
    function focusFirst() { if (modeBox.item) modeBox.item.forceActiveFocus() }

    Repeater {
        id: commands
        model: networkSettingsState
        delegate: Item {
            readonly property var snapshot: JSON.parse(model.snapshot)
            function send(payload) { model.command = JSON.stringify(payload) }
            onSnapshotChanged: root.updateSnapshot(snapshot)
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
        Label { text: "Proxy editor"; font.pixelSize: runixControlStyle.headingSize; font.bold: true }
        Label {
            Layout.fillWidth: true
            text: "Network settings apply to exchange rate updates."
            color: runixControlStyle.secondary
            wrapMode: Text.Wrap
        }
        Label {
            id: operationStatus
            objectName: "network-proxy-status"
            Layout.fillWidth: true
            visible: text.length > 0
            text: root.operationMessage
            textFormat: Text.PlainText
            wrapMode: Text.Wrap
        }
        Label {
            Layout.fillWidth: true
            text: "Save checks the custom proxy connection (up to 3 seconds), then saves. "
                + "HTTPS also checks the certificate. Forwarding and login are not tested."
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
                    item.activated.connect(function() { root.fieldsChanged("mode") })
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
                        item.errorText = Qt.binding(function() { return root.fieldError("url") })
                        item.textChanged.connect(function() { root.fieldsChanged("url") })
                    }
                }
                Loader {
                    Layout.fillWidth: true
                    visible: !!root.fieldError("url")
                    sourceComponent: runixFieldErrorComponent
                    onLoaded: item.text = Qt.binding(function() { return root.fieldError("url") })
                    onHeightChanged: { if (urlField.item && urlField.item.activeFocus) root.reveal(urlField.item) }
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
                    item.textChanged.connect(function() { root.fieldsChanged("username") })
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
                        item.errorText = Qt.binding(function() { return root.fieldError("password") })
                        item.textChanged.connect(function() { root.fieldsChanged("password") })
                        item.KeyNavigation.tab = Qt.binding(function() { return root.footerControl })
                    }
                }
                Loader {
                    Layout.fillWidth: true
                    visible: !!root.fieldError("password")
                    sourceComponent: runixFieldErrorComponent
                    onLoaded: item.text = Qt.binding(function() { return root.fieldError("password") })
                    onHeightChanged: { if (passwordField.item && passwordField.item.activeFocus) root.reveal(passwordField.item) }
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
    }
    Component.onCompleted: { root.updateActive(); Qt.callLater(root.focusFirst) }
    Component.onDestruction: send({action: "active", active: false})
}
