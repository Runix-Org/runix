package product

const shortcutWheelDriver = `import QtQuick
import QtQuick.Controls
import QtTest
ApplicationWindow {
    id: window
    visible: true
    width: 720
    height: 480
    property string outcome: "pending"
    property int stage: 0
    property int ticks: 0
    ScrollView {
        id: outer
        anchors.fill: parent
        contentWidth: availableWidth
        contentHeight: 1400
        Column {
            width: outer.availableWidth
            Loader {
                id: panel
                visible: false
                sourceComponent: recorderSettingsComponent
                onLoaded: {
                    item.embedded = true
                    item.info = {available: true, capabilities: {Ownership: 1, Keyboard: true}}
                }
            }
            Loader {
                width: parent.width
                sourceComponent: panel.item ? panel.item.settingsComponent : null
            }
        }
    }
    TestEvent { id: events }
    Timer {
        interval: 30; running: true; repeat: true
        onTriggered: {
            if (++window.ticks > 100) {
                window.outcome = "Wheel over the embedded shortcut did not scroll its parent"
                Qt.quit()
                return
            }
            if (!panel.item || !panel.item.recordControl) return
            if (window.stage === 0) {
                events.mouseMove(panel.item.recordControl, 10, 10, 0, Qt.NoButton, Qt.NoModifier)
                events.mouseWheel(panel.item.recordControl, 10, 10, Qt.NoButton, Qt.NoModifier, 0, -120, 0)
                window.stage++
            } else if (outer.contentItem.contentY > 0) {
                window.outcome = "ok"
                Qt.quit()
            }
        }
    }
}`
