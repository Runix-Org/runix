import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

ScrollView {
    id: root
    property var info: ({revision: 0, busy: true, config: ({mode: "system", url: "", username: ""}),
        endpoint: ({protocol: "http", host: "", port: ""}), has_profile: false, summary: "No custom proxy is saved.",
        auth_available: false, has_password: false, warning: "", error: "", field_errors: ({})})
    property bool interactionActive: false
    property bool editorOpen: false
    property bool activateOnSave: false
    property bool openedFromConfigure: false
    property bool applyingSnapshot: false
    property bool submitted: false
    property bool clearPassword: false
    property var touched: ({})
    property int observedSaved: 0
    property int observedInvalidSubmit: 0
    property int editRevision: 0
    property bool savedFeedback: false
    property Item modeControl: null
    property Item configureControl: null
    property Item actionFocusControl: editorOpen ? protocolField.item : modeControl
    readonly property bool dirty: editorOpen && (protocolField.item && protocolField.item.text !== (info.endpoint.protocol || "http")
        || hostField.item && hostField.item.text !== (info.endpoint.host || "")
        || portField.item && portField.item.text !== (info.endpoint.port || "")
        || usernameField.item && usernameField.item.text !== (info.config.username || "")
        || passwordField.item && passwordField.item.text.length > 0 || clearPassword)
    readonly property bool canSubmit: editorOpen && dirty && !info.busy
        && (info.has_profile || ((endpointDraft().protocol || "").length > 0
            && (endpointDraft().host || "").length > 0))
        && Object.keys(info.field_errors || ({})).length === 0
    readonly property string actionRevision: JSON.stringify([info.revision, editRevision, editorOpen, info.busy])
    readonly property string operationMessage: info.busy ? "Checking or saving proxy settings…"
        : info.error.length > 0 ? "Your changes were not saved. Open notification details, then try again."
        : savedFeedback ? info.connection_checked
            ? "Proxy profile saved. Server connection checked; forwarding and login were not tested."
            : "Proxy profile saved." : ""
    signal cancelRequested()
    signal editorOpening()
    readonly property var inspection: ({editor_open: editorOpen, dirty: dirty,
        activate: activateOnSave, field_errors: info.field_errors || ({})})
    readonly property var contextActions: editorOpen ? [
        {id: "save", label: "Submit", role: "primary", enabled: canSubmit, busy: info.busy},
        {id: "cancel", label: "Cancel", enabled: !info.busy, busy: false}
    ] : [{id: "check", label: "Check secret storage", enabled: !info.busy, busy: false}]

    function send(payload) {
        const owner = commands.itemAt(0)
        if (owner) owner.send(payload)
    }
    function updateActive() { send({action: "active", active: interactionActive}) }
    onInteractionActiveChanged: updateActive()
    function fieldError(field) {
        return (submitted || touched[field]) && info.field_errors ? info.field_errors[field] || "" : ""
    }
    function clearFieldErrors() { touched = ({}); submitted = false }
    function updateSnapshot(snapshot) {
        info = snapshot
        if (modeControl) modeControl.currentIndex = Math.max(0, ["system", "direct", "custom"].indexOf(info.config.mode))
        if (Number(info.saved || 0) !== observedSaved) {
            observedSaved = Number(info.saved || 0)
            savedFeedback = true
            const restore = activateOnSave ? modeControl : configureControl
            editorOpen = false
            activateOnSave = false
            openedFromConfigure = false
            clearFieldErrors()
            if (passwordField.item) passwordField.item.clear()
            Qt.callLater(function() {
                if (restore && restore.visible) restore.forceActiveFocus(Qt.TabFocusReason)
                root.reveal(statusLabel)
            })
        } else if (!info.busy && info.error.length) Qt.callLater(function() { root.reveal(statusLabel) })
        syncEditor()
        const invalid = Number(info.invalid_submit || 0)
        if (invalid !== observedInvalidSubmit) {
            observedInvalidSubmit = invalid
            Qt.callLater(function() {
                for (const pair of [["protocol", protocolField.item], ["host", hostField.item],
                                    ["port", portField.item], ["username", usernameField.item],
                                    ["password", passwordField.item]]) {
                    if (pair[1] && pair[1].enabled && root.fieldError(pair[0])) {
                        pair[1].forceActiveFocus(); root.reveal(pair[1]); break
                    }
                }
            })
        }
    }
    function syncEditor() {
        if (!editorOpen || info.busy || applyingSnapshot) return
        applyingSnapshot = true
        if (protocolField.item && !dirty) protocolField.item.text = info.endpoint.protocol || "http"
        if (hostField.item && !dirty) hostField.item.text = info.endpoint.host || ""
        if (portField.item && !dirty) portField.item.text = info.endpoint.port || ""
        if (usernameField.item && !dirty) usernameField.item.text = info.config.username || ""
        applyingSnapshot = false
    }
    function openEditor(activate) {
        if (info.busy || !interactionActive || editorOpen) return false
        editorOpening()
        activateOnSave = !!activate
        openedFromConfigure = !activateOnSave
        editorOpen = true
        savedFeedback = false
        clearFieldErrors()
        applyingSnapshot = true
        if (protocolField.item) protocolField.item.text = info.endpoint.protocol || "http"
        if (hostField.item) hostField.item.text = info.endpoint.host || ""
        if (portField.item) portField.item.text = info.endpoint.port || ""
        if (usernameField.item) usernameField.item.text = info.config.username || ""
        if (passwordField.item) passwordField.item.clear()
        applyingSnapshot = false
        clearPassword = false
        editRevision++
        Qt.callLater(function() { root.focusFirst() })
        return true
    }
    function closeEditor() {
        if (info.busy) return false
        const restore = openedFromConfigure ? configureControl : modeControl
        editorOpen = false
        activateOnSave = false
        openedFromConfigure = false
        clearPassword = false
        if (passwordField.item) passwordField.item.clear()
        clearFieldErrors()
        editRevision++
        Qt.callLater(function() { if (restore && restore.visible) restore.forceActiveFocus(Qt.TabFocusReason) })
        return true
    }
    function discardDraft() { closeEditor() }
    function draftUsername() { return clearPassword ? "" : usernameField.item ? usernameField.item.text : "" }
    function endpointDraft() {
        return {protocol: protocolField.item ? protocolField.item.text : "",
            host: hostField.item ? hostField.item.text : "", port: portField.item ? portField.item.text : ""}
    }
    function fieldsChanged(field) {
        if (applyingSnapshot || info.busy) return
        if (field === "password" && passwordField.item && passwordField.item.text.length) clearPassword = false
        savedFeedback = false
        editRevision++
        touched = Object.assign({}, touched, {[field]: true})
        send({action: "validate", revision: info.revision, endpoint: endpointDraft(),
            username: draftUsername(),
            password: passwordField.item ? passwordField.item.text : "", clear_password: clearPassword})
    }
    function chooseMode(index) {
        if (info.busy) return
        const modes = ["system", "direct", "custom"]
        const mode = modes[index]
        if (!mode || mode === info.config.mode) return
        if (mode === "custom" && !info.has_profile) {
            if (modeControl) modeControl.currentIndex = Math.max(0, modes.indexOf(info.config.mode))
            openEditor(true)
            return
        }
        send({action: "mode", revision: info.revision, config: {mode: mode}})
    }
    function dispatchAction(id) {
        if (!interactionActive || info.busy) return false
        if (id === "check" && !editorOpen) { send({action: "check", revision: info.revision}); return true }
        if (id === "cancel" && editorOpen) {
            cancelRequested()
            return true
        }
        if (id !== "save" || !editorOpen) return false
        submitted = true
        send({action: "save", revision: info.revision, endpoint: endpointDraft(),
            username: draftUsername(),
            password: passwordField.item ? passwordField.item.text : "",
            clear_password: clearPassword, activate: activateOnSave})
        return true
    }
    function reveal(control) {
        Qt.callLater(function() {
            if (!control || !control.visible) return
            let target = control
            for (let parent = control.parent; parent && parent !== content; parent = parent.parent) {
                if (parent.proxyFieldGroup === true) { target = parent; break }
            }
            const view = root.contentItem, point = target.mapToItem(view.contentItem, 0, 0)
            let y = view.contentY, pad = runixControlStyle.spacing
            if (point.y - pad < y) y = point.y - pad
            else if (point.y + target.height + pad > y + view.height)
                y = point.y + target.height + pad - view.height
            view.contentY = Math.max(0, Math.min(y, Math.max(0, view.contentHeight - view.height)))
        })
    }
    function prepare(control, label) {
        control.Accessible.name = label
        control.activeFocusChanged.connect(function() { if (control.activeFocus) reveal(control) })
    }
    function focusFirst() {
        const control = protocolField.item
        if (editorOpen && control) control.forceActiveFocus()
        else if (modeControl) modeControl.forceActiveFocus()
    }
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
        Label { text: "Network"; font.pixelSize: runixControlStyle.titleSize; font.bold: true }
        Label {
            Layout.fillWidth: true
            text: "Network settings apply to exchange rate updates."
            color: runixControlStyle.secondary; wrapMode: Text.Wrap
        }
        Loader {
            Layout.fillWidth: true; Layout.maximumWidth: runixControlStyle.settingsGroupMaxWidth; Layout.minimumWidth: 0
            sourceComponent: runixSettingsSectionComponent
            onLoaded: { item.description = "Choose how runix connects to network services."; item.contentComponent = modeSection }
        }
        Loader {
            Layout.fillWidth: true; Layout.maximumWidth: runixControlStyle.settingsGroupMaxWidth; Layout.minimumWidth: 0
            visible: !root.editorOpen
            sourceComponent: runixSettingsSectionComponent
            onLoaded: { item.description = "Saved custom proxy profile"; item.contentComponent = profileSection }
        }
        Label {
            id: statusLabel; objectName: "network-proxy-status"
            Layout.fillWidth: true; text: root.operationMessage.length ? root.operationMessage : "No recent proxy operation."
            textFormat: Text.PlainText; wrapMode: Text.Wrap
            color: root.operationMessage.length ? runixControlStyle.text : runixControlStyle.secondary
        }
        Label {
            Layout.fillWidth: true; visible: !root.editorOpen && root.info.warning.length > 0
            text: root.info.warning; textFormat: Text.PlainText; color: runixControlStyle.secondary; wrapMode: Text.Wrap
        }
        ColumnLayout {
            id: editor
            visible: root.editorOpen
            Layout.fillWidth: true; Layout.maximumWidth: runixControlStyle.settingsGroupMaxWidth; Layout.minimumWidth: 0
            spacing: runixControlStyle.formRowSpacing
            Label { text: "Configure custom proxy"; font.pixelSize: runixControlStyle.headingSize; font.bold: true }
            Label {
                Layout.fillWidth: true
                text: "Save checks the proxy server connection for up to 3 seconds. HTTPS checks its certificate. Forwarding and login are not tested."
                color: runixControlStyle.secondary; wrapMode: Text.Wrap
            }
            component FieldRow: GridLayout {
                id: row
                required property string label
                required property string name
                required property string key
                required property string placeholder
                required property var fieldRef
                columns: width >= runixControlStyle.formLabelWidth + runixControlStyle.formColumnGap
                    + runixControlStyle.formControlMinWidth ? 2 : 1
                columnSpacing: runixControlStyle.formColumnGap
                rowSpacing: runixControlStyle.spacing
                Layout.fillWidth: true
                Layout.minimumWidth: 0
                Label {
                    text: row.label
                    color: runixControlStyle.secondary
                    wrapMode: Text.Wrap
                    Layout.preferredWidth: row.columns === 2 ? runixControlStyle.formLabelWidth : -1
                    Layout.fillWidth: row.columns === 1
                    Layout.alignment: Qt.AlignTop
                    Layout.topMargin: row.columns === 2 ? runixControlStyle.spacing : 0
                }
                ColumnLayout {
                    readonly property bool proxyFieldGroup: true
                    Layout.fillWidth: true
                    Layout.minimumWidth: 0
                    spacing: runixControlStyle.spacing
                    Loader {
                        id: fieldLoader
                        objectName: row.name
                        Layout.fillWidth: true
                        Layout.minimumWidth: 0
                        sourceComponent: runixTextFieldComponent
                        onLoaded: {
                            row.fieldRef.item = item
                            root.prepare(item, row.label)
                            if (row.key === "password") item.echoMode = TextInput.Password
                            if (row.key === "port") item.inputMethodHints = Qt.ImhDigitsOnly
                            item.placeholderText = row.placeholder
                            item.enabled = Qt.binding(function() { return !root.info.busy
                                && (row.key !== "username" && row.key !== "password"
                                    || root.info.auth_available && !root.clearPassword) })
                            item.errorText = Qt.binding(function() { return root.fieldError(row.key) })
                            item.Accessible.description = Qt.binding(function() { return root.fieldError(row.key) })
                            item.textChanged.connect(function() { root.fieldsChanged(row.key) })
                        }
                    }
                    Label {
                        objectName: "network-proxy-" + row.key + "-error"
                        Layout.fillWidth: true
                        visible: !!root.fieldError(row.key)
                        text: root.fieldError(row.key)
                        color: runixControlStyle.error
                        wrapMode: Text.Wrap
                        onHeightChanged: {
                            if (fieldLoader.item && fieldLoader.item.activeFocus && visible) root.reveal(fieldLoader.item)
                        }
                    }
                }
            }


            FieldRow { label: "Protocol"; name: "network-proxy-protocol"; key: "protocol"; placeholder: "http"; fieldRef: protocolField }
            FieldRow { label: "Host"; name: "network-proxy-host"; key: "host"; placeholder: "proxy.example.com"; fieldRef: hostField }
            FieldRow { label: "Port (optional)"; name: "network-proxy-port"; key: "port"; placeholder: "Default port"; fieldRef: portField }
            FieldRow { label: "Username"; name: "network-proxy-username"; key: "username"; placeholder: "Optional"; fieldRef: usernameField }
            FieldRow { label: "Password"; name: "network-proxy-password"; key: "password"; placeholder: root.info.has_password ? "Saved password will be kept" : "Optional"; fieldRef: passwordField }
            Label {
                Layout.fillWidth: true
                text: "Use http, https, socks5 or socks5h. Leave Port empty to use the protocol's default."
                color: runixControlStyle.secondary; wrapMode: Text.Wrap
            }
            Label {
                Layout.fillWidth: true
                text: root.info.has_password ? "Leave the password empty to keep it. Enter a new password to replace it."
                    : "Passwords are stored only in Secret Service."
                color: runixControlStyle.secondary; wrapMode: Text.Wrap
            }
            Label {
                Layout.fillWidth: true; visible: !root.info.auth_available
                text: "Secret Service is unavailable. You can still save a proxy without authentication."
                color: runixControlStyle.secondary; wrapMode: Text.Wrap
            }
            Loader {
                objectName: "network-proxy-clear-password"
                sourceComponent: runixCheckBoxComponent
                onLoaded: {
                    item.text = "Remove saved credentials"
                    item.enabled = Qt.binding(function() {
                        return !root.info.busy && root.info.auth_available
                            && (root.info.has_password || root.info.config.username.length > 0)
                    })
                    item.checked = Qt.binding(function() { return root.clearPassword })
                    item.toggled.connect(function() {
                        root.clearPassword = item.checked
                        if (item.checked && passwordField.item) passwordField.item.clear()
                        root.fieldsChanged("username")
                    })
                }
            }
            Label {
                objectName: "network-proxy-guidance"
                Layout.fillWidth: true; visible: root.info.warning.length > 0
                text: root.info.warning; textFormat: Text.PlainText; color: runixControlStyle.secondary; wrapMode: Text.Wrap
            }
        }
    }
    Component {
        id: modeSection
        Loader {
            sourceComponent: runixSettingsRowComponent
            onLoaded: {
                item.label = "Mode"; item.anchorId = "proxy-mode"
                item.description = "From environment, no proxy, or a saved custom proxy."
                item.editorComponent = modeEditor
            }
        }
    }
    Component {
        id: modeEditor
        Loader {
            objectName: "network-proxy-mode"
            sourceComponent: runixComboBoxComponent
            onLoaded: {
                root.modeControl = item
                item.model = ["From environment", "No proxy", "Custom proxy"]
                item.currentIndex = Math.max(0, ["system", "direct", "custom"].indexOf(root.info.config.mode))
                item.enabled = Qt.binding(function() { return !root.info.busy && !root.editorOpen })
                item.activated.connect(root.chooseMode)
            }
        }
    }
    Component {
        id: profileSection
        Loader {
            sourceComponent: runixSettingsRowComponent
            onLoaded: {
                item.label = "Custom proxy"
                item.anchorId = "proxy-configure"
                item.status = Qt.binding(function() { return root.info.has_profile ? root.info.summary : "No custom proxy is saved." })
                item.description = Qt.binding(function() { return root.info.has_password ? "Authentication is configured." : "Authentication is optional." })
                item.editorComponent = configureEditor
            }
        }
    }
    Component {
        id: configureEditor
        Loader {
            objectName: "network-proxy-configure"
            sourceComponent: runixButtonComponent
            onLoaded: {
                root.configureControl = item
                item.text = "Configure"
                item.clicked.connect(function() { root.openEditor(false) })
            }
        }
    }
    property var protocolField: ({item: null})
    property var hostField: ({item: null})
    property var portField: ({item: null})
    property var usernameField: ({item: null})
    property var passwordField: ({item: null})
    Component.onCompleted: updateActive()
    Component.onDestruction: send({action: "active", active: false})
}
