import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

ScrollView {
    id: root
    property var info: ({revision: 0, busy: true, config: ({mode: "system", url: "", username: ""}),
        endpoint: ({protocol: "http", host: "", port: ""}), has_profile: false, summary: "No custom proxy is saved.",
        auth_available: false, has_password: false, warning: "", error: "", field_errors: ({})})
    Loader {
        id: progressDelay
        visible: false
        active: !!root.info.busy || !!root.info.secret_busy
        sourceComponent: runixControlStyle.progressDelay
        onLoaded: item.operationKey = Qt.binding(() => root.info.busy ? "proxy" : "secret")
    }
    readonly property bool progressVisible: !!progressDelay.item && progressDelay.item.elapsed
    property bool interactionActive: false
    property bool embedded: false
    signal revealRequested(var control)
    readonly property Component settingsComponent: networkSection
    property bool editorOpen: false
    property bool activateOnSave: false
    property bool applyingSnapshot: false
    property bool submitted: false
    property bool authentication: false
    readonly property bool clearPassword: !authentication && (info.has_password || !!info.config.username)
    readonly property var protocols: ["http", "https", "socks5", "socks5h"]
    property var touched: ({})
    property var openingBaseline: null
    property int observedSaved: 0
    property int observedInvalidSubmit: 0
    property int editRevision: 0
    property bool savedFeedback: false
    property string editorError: ""
    property Item modeControl: null
    property Item configureControl: null
    property Item actionFocusControl: editorOpen ? protocolField.item : configureControl || modeControl
    readonly property bool dirty: editorOpen && openingBaseline !== null && (endpointDraft().protocol !== openingBaseline.protocol
        || hostField.item && hostField.item.text !== openingBaseline.host
        || portField.item && portField.item.text !== openingBaseline.port
        || usernameField.item && usernameField.item.text !== openingBaseline.username
        || passwordField.item && passwordField.item.text.length > 0 || authentication !== openingBaseline.authentication)
    readonly property bool canSubmit: editorOpen && dirty && !info.busy && !info.secret_busy
        && (info.has_profile || ((endpointDraft().protocol || "").length > 0
            && (endpointDraft().host || "").length > 0))
        && Object.keys(info.field_errors || ({})).length === 0
    readonly property string actionRevision: JSON.stringify([info.revision, editRevision, editorOpen,
	    info.busy, info.secret_busy])
    readonly property string operationMessage: progressVisible && info.busy ? "Checking or saving proxy settings…"
        : progressVisible && info.secret_busy ? "Checking secret storage…"
	    : (editorOpen ? editorError : info.error || info.secret_error || "").length > 0
	        ? (editorOpen ? editorError : info.error || info.secret_error)
	        : savedFeedback ? info.connection_checked
	            ? "Proxy profile saved. Server connection checked; forwarding and login were not tested."
	            : "Proxy profile saved." : editorOpen ? info.test_result || "" : ""
    signal editorOpening()
    readonly property var inspection: ({editor_open: editorOpen, dirty: dirty,
        activate: activateOnSave, field_errors: info.field_errors || ({})})
    readonly property var contextActions: editorOpen ? [
	    {id: "save", label: "Submit", semantic: "save", role: "primary", enabled: canSubmit, busy: info.busy},
	    {id: "test-connection", label: "Test Connection", semantic: "check", group: "Configuration",
            enabled: !info.busy && !info.secret_busy && !!endpointDraft().host, busy: info.busy}
	] : [{id: "check", label: "Check Secret Storage", semantic: "check", group: "Configuration",
        enabled: !info.secret_busy && !info.busy, busy: !!info.secret_busy || !!info.busy}]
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
        const wasBusy = info.busy
        info = snapshot
        if (editorOpen && wasBusy && !info.busy) editorError = info.error || ""
        if (modeControl) modeControl.currentIndex = Math.max(0, ["system", "direct", "custom"].indexOf(info.config.mode))
        if (Number(info.saved || 0) !== observedSaved) {
            observedSaved = Number(info.saved || 0)
            savedFeedback = true
            editorOpen = false
            activateOnSave = false
            openingBaseline = null
            clearFieldErrors()
            if (passwordField.item) passwordField.item.clear()
        } else if (!info.busy && info.error.length) Qt.callLater(function() {
            root.reveal(root.embedded && !root.editorOpen ? root.modeControl : statusLabel)
        })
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
    function openEditor(activate) {
        if (info.busy || info.secret_busy || !interactionActive || editorOpen) return false
        editorOpening()
        activateOnSave = !!activate
        editorOpen = true
        savedFeedback = false
        editorError = ""
        clearFieldErrors()
        applyingSnapshot = true
        if (protocolField.item) protocolField.item.currentIndex = Math.max(0, protocols.indexOf(info.endpoint.protocol || "http"))
        if (hostField.item) hostField.item.text = info.endpoint.host || ""
        if (portField.item) portField.item.text = info.endpoint.port || ""
        authentication = !!info.config.username
        if (usernameField.item) usernameField.item.text = info.config.username || ""
        if (passwordField.item) passwordField.item.clear()
        applyingSnapshot = false
        openingBaseline = {protocol: endpointDraft().protocol,
            host: hostField.item ? hostField.item.text : "", port: portField.item ? portField.item.text : "",
            username: usernameField.item ? usernameField.item.text : "", authentication: authentication}
        editRevision++
        fieldsChanged("authentication")
        Qt.callLater(function() { if (root.editorOpen) root.focusFirst() })
        return true
    }
    function closeEditor() {
        if (info.busy || info.secret_busy) return false
        editorOpen = false
        activateOnSave = false
        openingBaseline = null
        editorError = ""
        if (passwordField.item) passwordField.item.clear()
        clearFieldErrors()
        editRevision++
        return true
    }
    function discardDraft() { closeEditor() }
    function draftUsername() { return authentication && usernameField.item ? usernameField.item.text : "" }
    function draftPassword() { return authentication && passwordField.item ? passwordField.item.text : "" }
    function endpointDraft() {
        return {protocol: protocolField.item ? protocols[protocolField.item.currentIndex] || "http" : "http",
            host: hostField.item ? hostField.item.text : "", port: portField.item ? portField.item.text : ""}
    }
    function fieldsChanged(field) {
        if (applyingSnapshot || info.busy || info.secret_busy) return
        editorError = ""
        savedFeedback = false
        editRevision++
        touched = Object.assign({}, touched, {[field]: true})
        send({action: "validate", revision: info.revision, endpoint: endpointDraft(),
            username: draftUsername(), password: draftPassword(), authentication: authentication, clear_password: clearPassword})
    }
    function chooseMode(index) {
        if (info.busy || info.secret_busy) return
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
        if (!interactionActive || info.busy || info.secret_busy) return false
        if (id === "check" && !editorOpen) { send({action: "unlock"}); return true }
        if ((id !== "save" && id !== "test-connection") || !editorOpen) return false
        submitted = true
        editorError = ""
        send({action: id === "save" ? "save" : "test-connection", revision: info.revision, endpoint: endpointDraft(),
            username: draftUsername(), password: draftPassword(), authentication: authentication,
            clear_password: clearPassword, activate: activateOnSave})
        return true
    }
    function reveal(control) {
        Qt.callLater(function() {
            if (!control || !control.visible) return
            if (embedded && !editorOpen) { revealRequested(control); return }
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
        control.activeFocusChanged.connect(function() {
            if (control.activeFocus && (control.focusReason === Qt.TabFocusReason
                    || control.focusReason === Qt.BacktabFocusReason)) reveal(control)
        })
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
        Loader {
            active: !root.embedded
            visible: !root.editorOpen && !root.embedded
            Layout.fillWidth: true; Layout.maximumWidth: runixControlStyle.settingsGroupMaxWidth; Layout.minimumWidth: 0
            sourceComponent: networkSection
        }
        Label {
            id: statusLabel; objectName: "network-proxy-status"
            Layout.fillWidth: true; visible: root.operationMessage.length > 0
            text: root.operationMessage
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
                        sourceComponent: row.key === "protocol" ? runixComboBoxComponent
                            : row.key === "authentication" ? runixCheckBoxComponent : runixTextFieldComponent
                        onLoaded: {
                            row.fieldRef.item = item
                            root.prepare(item, row.key === "authentication" ? "Use username and password" : row.label)
                            if (row.key === "protocol") {
                                item.model = ["HTTP", "HTTPS", "SOCKS5", "SOCKS5H"]
                                item.activated.connect(function() { root.fieldsChanged(row.key) })
                            } else if (row.key === "authentication") {
                                item.text = "Use username and password"
                                item.checked = Qt.binding(function() { return root.authentication })
                                item.toggled.connect(function() {
                                    root.authentication = item.checked
                                    if (!item.checked && passwordField.item) passwordField.item.clear()
                                    root.fieldsChanged("authentication")
                                })
                            } else {
                                if (row.key === "password") item.echoMode = TextInput.Password
                                if (row.key === "port") item.inputMethodHints = Qt.ImhDigitsOnly
                                item.placeholderText = Qt.binding(function() { return row.placeholder })
                                item.errorText = Qt.binding(function() { return root.fieldError(row.key) })
                                item.textChanged.connect(function() { root.fieldsChanged(row.key) })
                            }
                            item.Accessible.description = Qt.binding(function() { return root.fieldError(row.key) })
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
                    Label {
                        Layout.fillWidth: true
                        visible: row.key === "password" && root.authentication
                        text: root.info.has_password && root.info.config.username === root.draftUsername()
                            && JSON.stringify(root.info.endpoint) === JSON.stringify(root.endpointDraft())
                            && (!passwordField.item || !passwordField.item.text.length)
                            ? "Your password is stored in your " + (root.info.secret_mode === "local"
                                ? "runix database." : "system keyring.")
                            : "Your password will be stored in your " + (root.info.secret_mode === "local"
                                ? "runix database." : "system keyring.")
                        color: runixControlStyle.secondary
                        wrapMode: Text.Wrap
                    }
                }
            }
            FieldRow { label: "Protocol"; name: "network-proxy-protocol"; key: "protocol"; placeholder: "http"; fieldRef: protocolField }
            FieldRow { label: "Host"; name: "network-proxy-host"; key: "host"; placeholder: "proxy.example.com"; fieldRef: hostField }
            FieldRow {
                label: "Port (optional)"; name: "network-proxy-port"; key: "port"; fieldRef: portField
                placeholder: root.endpointDraft().protocol === "https" ? "443"
                    : root.endpointDraft().protocol === "http" ? "80" : "1080"
            }
            FieldRow {
                label: "Authentication"; name: "network-proxy-authentication"; key: "authentication"
                placeholder: ""; fieldRef: authenticationField
            }
            FieldRow {
                visible: root.authentication
                label: "Username"; name: "network-proxy-username"; key: "username"; placeholder: "Required"; fieldRef: usernameField
            }
            FieldRow {
                visible: root.authentication
                label: "Password"; name: "network-proxy-password"; key: "password"; fieldRef: passwordField
                placeholder: root.info.has_password && root.info.config.username === root.draftUsername()
                    && JSON.stringify(root.info.endpoint) === JSON.stringify(root.endpointDraft())
                    ? "Saved password will be kept" : "Required"
            }
        }
    }
    Component {
        id: networkSection
        Loader {
            sourceComponent: runixSettingsSectionComponent
            onLoaded: { item.title = "Network"; item.contentComponent = networkRows }
        }
    }
    Component {
        id: networkRows
        ColumnLayout {
            spacing: 0
            Loader { Layout.fillWidth: true; Layout.minimumWidth: 0; sourceComponent: modeSection }
            Loader { Layout.fillWidth: true; Layout.minimumWidth: 0; sourceComponent: profileSection }
            Label {
                Layout.fillWidth: true
                Layout.margins: runixControlStyle.settingsRowInset
                visible: root.info.warning.length > 0
                text: root.info.warning
                textFormat: Text.PlainText
                color: runixControlStyle.secondary
                wrapMode: Text.Wrap
            }
        }
    }
    Component {
        id: modeSection
        Loader {
            sourceComponent: runixSettingsRowComponent
            onLoaded: {
                item.label = "Proxy"; item.anchorId = "proxy-mode"
                item.status = "Choose how runix connects to the internet."
                item.editorComponent = modeEditor
                item.errorText = Qt.binding(function() { return root.info.error || "" })
                item.revealRequested.connect(root.reveal)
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
                item.Accessible.name = "Proxy"
                item.currentIndex = Math.max(0, ["system", "direct", "custom"].indexOf(root.info.config.mode))
                item.available = Qt.binding(() => !root.editorOpen)
                item.inputPending = Qt.binding(() => root.info.busy || root.info.secret_busy)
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
                item.editorComponent = configureEditor
                item.separator = true
                item.revealRequested.connect(root.reveal)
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
                item.text = "Configure proxy"
                item.available = Qt.binding(() => !root.editorOpen && root.info.config.mode === "custom")
                item.inputPending = Qt.binding(() => root.info.busy || root.info.secret_busy)
                item.clicked.connect(function() { root.openEditor(false) })
            }
        }
    }
    property QtObject protocolField: QtObject { property Item item: null }
    property QtObject hostField: QtObject { property Item item: null }
    property QtObject portField: QtObject { property Item item: null }
    property QtObject usernameField: QtObject { property Item item: null }
    property QtObject passwordField: QtObject { property Item item: null }
    property QtObject authenticationField: QtObject { property Item item: null }
    Component.onCompleted: updateActive()
    Component.onDestruction: send({action: "active", active: false})
}
