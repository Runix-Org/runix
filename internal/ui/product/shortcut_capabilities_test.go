package product

const shortcutCapabilityDriver = `import QtQuick
import QtQuick.Controls
ApplicationWindow {
    id: window
    visible: true
    width: 720
    height: 600
    property string outcome: "pending"
    property int stage: 0
    property int requests: 0
    readonly property var target: ({action: "toggle"})
    Loader {
        id: panel
        anchors.fill: parent
        sourceComponent: recorderSettingsComponent
        onLoaded: item.requested.connect(function() { window.requests++ })
    }
    function finish(message) { outcome = message; Qt.quit() }
    function action(id) { return panel.item.contextActions.find(value => value.id === id) }
    Timer {
        interval: 40; running: true; repeat: true
        onTriggered: {
            if (!panel.item || !panel.item.recorder) return
            const page = panel.item
            switch (window.stage++) {
            case 0:
                page.info = {available: true, selected_target: target,
                    capabilities: {Ownership: 2, Keyboard: true, ExternalConfigure: false},
                    saved: {action: "toggle", enabled: true}, saved_label: "Super + P",
                    choices: [{id: "toggle", target: target, available: true, assigned: true,
                        title: "Show or hide runix", saved_label: "Super + P", description: "Desktop choice",
                        state: "unconfirmed"}],
                    targets: [{target: target, state: "unconfirmed", registration: "registered",
                        description: "Desktop choice"}]}
                break
            case 1:
                if (page.chosenLabel !== "Super + P" || page.recordControl.text !== "Super + P"
                        || !page.feedbackError || !page.feedback
                        || page.registrationState !== "unconfirmed" || !action("assign").enabled
                        || action("configure") || !page.recorder.systemManaged) {
                    finish("unconfirmed chosen shortcut or v1 operations are wrong"); return
                }
                page.info = Object.assign({}, page.info,
                    {capabilities: {Ownership: 2, Keyboard: true, ExternalConfigure: true}})
                break
            case 2:
                if (!action("configure") || !action("configure").enabled) {
                    finish("v2 whole-session configuration is unreachable"); return
                }
                page.info = Object.assign({}, page.info,
                    {state: "active", targets: [{target: target, state: "active"}]})
                break
            case 3:
                if (page.feedback || page.feedbackError || page.chosenLabel !== "Super + P") {
                    finish("confirmed shortcut has redundant status or lost chosen keys"); return
                }
                for (const enabled of [true, false]) {
                    page.info = Object.assign({}, page.info, {busy: true, autostart_pending: enabled})
                    const button = page.recordControl
                    const keys = button.contentItem.item
                    if (button.enabled || !keys.presentationEnabled || keys.text !== "Super + P") {
                        finish("Startup save dimmed or unlocked the shortcut button"); return
                    }
                }
                page.info = Object.assign({}, page.info, {busy: false, autostart_pending: undefined,
                    available: false, capabilities: {}})
                break
            case 4:
                if (page.recordControl.contentItem.item.presentationEnabled
                        || action("record").enabled || action("check").enabled || action("configure")
                        || !action("remove").enabled || !action("disable").enabled) {
                    finish("no-backend mode allows registration or blocks removal/disable"); return
                }
                if (requests !== 0 || page.recorder.visible) {
                    finish("reading capabilities started an operation"); return
                }
                finish("ok"); break
            }
        }
    }
}`
