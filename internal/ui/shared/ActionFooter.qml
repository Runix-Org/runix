import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

Item {
    id: root
    readonly property real footerHeight: Math.max(40, primaryButton.implicitHeight + 1,
        backButton.implicitHeight + 1, actionsButton.implicitHeight + 1)
    readonly property real statusHeight: Math.max(28, toastTitle.implicitHeight,
        percentage.implicitHeight, notificationButton.implicitHeight)
    implicitHeight: footerHeight + statusHeight
    property var actions: []
    property var controlStyle: runixControlStyle
    property var actionHost: null
    property bool allowed: true
    property bool toggleAllowed: true
    property bool presentationPending: false
    property bool actionsAvailable: actions.some(action => action.visible !== false)
    property string primaryObjectName: "context-primary-action"
    property string contextLabel: ""
    property string contextStatus: ""
    property bool overlayStatus: false
    property string contextIcon: ""
    property bool backAvailable: false
    property bool backAllowed: true
    property bool backPending: false
    property bool cancelExit: false
    property var screenIdentity: null
    readonly property alias backControl: backButton
    readonly property alias statusControl: leading
    signal backRequested(var screen)
    property var notificationEntry: null
    property real notificationProgress: -1
    property bool notificationAllowed: true
    property var notificationAction: null
    property bool reducedMotion: false
    readonly property var shownNotification: notificationEntry && notificationAllowed ? notificationEntry : null
    readonly property bool notificationPresented: !!shownNotification && toast.visible && toast.width >= 16
    readonly property real actionPanelInset: notificationPresented ? height : footerHeight
    readonly property alias notificationControl: toast
    signal notificationOpened()
    signal notificationTriggered(var action)
    signal notificationReadingChanged(bool reading)
    readonly property var primaryAction: actions.find(action => action.visible !== false && action.role === "primary") || null
    readonly property var primaryBinding: actionHost ? actionHost.binding("primary") : ({hint: primaryAction ? primaryAction.shortcut || "" : ""})
    property string primaryShortcut: primaryAction && primaryAction.shortcut || primaryBinding.hint || ""
    readonly property alias primaryControl: primaryButton
    readonly property alias actionsControl: actionsButton
    signal triggered(var action)
    signal toggleRequested()

    function invoke(captured) {
        if (!captured || !allowed || presentationPending) return
        if (actionHost) { actionHost.dispatch(captured, actionHost.actionContextKey); return }
        const current = actions.find(function(action) { return action.id === captured.id })
        if (current && current.visible !== false && current.enabled && !current.busy) triggered(captured)
    }
    component Target: Button {
        id: control
        property string shortcut: ""
        property bool busy: false
        property string operationKey: ""
        readonly property bool showBusy: !!spinner.item && spinner.item.active
        readonly property bool presentationEnabled: available || (busy && !showBusy)
        property bool destructive: false
        property bool available: true
        property bool pending: false
        enabled: available && !pending
        property var capture: null
        property var captureTarget: function() { return null }
        signal invoked(var captured)
        implicitWidth: contentItem.implicitWidth + leftPadding + rightPadding
        implicitHeight: Math.max(28, contentItem.implicitHeight)
        Layout.alignment: Qt.AlignVCenter
        topPadding: 0
        bottomPadding: 0
        leftPadding: root.controlStyle.spacing
        rightPadding: root.controlStyle.spacing
        focusPolicy: Qt.NoFocus
        autoRepeat: false
        Accessible.name: text
        Accessible.description: shortcut
        contentItem: RowLayout {
            spacing: root.controlStyle.spacing
            Loader {
                id: spinner
                Layout.alignment: Qt.AlignVCenter
                Layout.preferredWidth: 18
                Layout.preferredHeight: 18
                active: control.busy && control.visible
                visible: control.showBusy
                sourceComponent: runixControlStyle.busyIndicator
                onLoaded: {
                    item.operationKey = Qt.binding(() => control.operationKey)
                    item.reducedMotion = Qt.binding(() => root.reducedMotion)
                    item.tint = Qt.binding(() => root.controlStyle.loader)
                }
            }
            Label {
                id: label
                Layout.fillWidth: true
                Layout.minimumWidth: 0
                Layout.alignment: Qt.AlignVCenter
                verticalAlignment: Text.AlignVCenter
                text: control.text
                textFormat: Text.PlainText
                elide: Text.ElideRight
                color: !control.presentationEnabled ? root.controlStyle.disabled
                    : control.destructive ? root.controlStyle.error : root.controlStyle.text
            }
            Loader {
                id: keycap
                Layout.minimumWidth: implicitWidth
                Layout.alignment: Qt.AlignVCenter
                visible: control.shortcut.length > 0
                sourceComponent: runixKeycapsComponent
                onLoaded: {
                    item.controlStyle = Qt.binding(() => root.controlStyle)
                    item.compact = true
                    item.presentationEnabled = Qt.binding(() => control.presentationEnabled)
                    item.text = Qt.binding(() => control.shortcut)
                }
            }
        }
        background: Rectangle {
            radius: root.controlStyle.radius
            color: !control.available ? "transparent" : pointer.pressed ? root.controlStyle.press
                : pointer.containsMouse ? root.controlStyle.hover : "transparent"
            border.width: control.visualFocus ? 2 : 0
            border.color: root.controlStyle.focus
        }
        onClicked: invoked(captureTarget())
        Keys.onPressed: function(event) {
            if (![Qt.Key_Return, Qt.Key_Enter, Qt.Key_Space].includes(event.key)) return
            if (!event.isAutoRepeat) invoked(captureTarget())
            event.accepted = true
        }
        Keys.onReleased: function(event) {
            if ([Qt.Key_Return, Qt.Key_Enter, Qt.Key_Space].includes(event.key)) event.accepted = true
        }
        MouseArea {
            id: pointer
            anchors.fill: parent
            acceptedButtons: Qt.LeftButton
            hoverEnabled: true
            onPressed: {
                // Keep the native editor and its selection until dispatch captures them.
                control.capture = control.captureTarget()
            }
            onClicked: {
                const captured = control.capture
                control.capture = null
                control.invoked(captured)
            }
            onCanceled: control.capture = null
            onDoubleClicked: function(event) { event.accepted = true }
        }
    }
    Rectangle {
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.leftMargin: root.overlayStatus ? -root.controlStyle.contentInset : 0
        anchors.rightMargin: anchors.leftMargin
        y: root.statusHeight
        height: 1
        color: root.controlStyle.separator
    }
    Rectangle {
        id: leading
        color: root.overlayStatus && toast.visible ? root.controlStyle.popup : "transparent"
        radius: root.overlayStatus ? root.controlStyle.radius : 0
        border.width: root.overlayStatus && toast.visible ? 1 : 0
        border.color: root.controlStyle.popupBorder
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.top: parent.top
        height: root.statusHeight
        clip: true
        Item {
                id: toast
                objectName: "footer-notification"
                anchors.left: parent.left
                anchors.top: parent.top
                anchors.bottom: parent.bottom
                anchors.right: notificationButton.visible ? notificationButton.left : parent.right
                anchors.rightMargin: notificationButton.visible ? root.controlStyle.spacing : 0
                property var displayed: null
                property bool contentTransition: false
                property real reveal: 0
                readonly property bool interactive: root.notificationPresented
                    && !!displayed && displayed.id === root.shownNotification.id
                visible: !!displayed
                enabled: interactive
                Accessible.role: Accessible.Button
                Accessible.name: displayed ? displayed.title : ""
                Accessible.description: displayed ? displayed.message + ". Open notification details. Alt+N" : ""
                Accessible.onPressAction: if (interactive) root.notificationOpened()
                function update() {
                    const next = root.shownNotification
                    contentChange.stop()
                    if (!next) { reveal = 0; return }
                    const replaced = !displayed || displayed.id !== next.id
                    const changed = displayed && (displayed.title !== next.title
                        || displayed.message !== next.message || displayed.severity !== next.severity)
                    contentTransition = !replaced
                    displayed = next
                    if (replaced) { reveal = 0; Qt.callLater(function() { if (root.shownNotification) reveal = 1 }) }
                    else if (changed && !root.reducedMotion) contentChange.restart()
                    else reveal = 1
                }
                onRevealChanged: if (reveal === 0 && !root.shownNotification && !fade.running) displayed = null
                Behavior on reveal {
                    NumberAnimation {
                        id: fade
                        duration: root.reducedMotion ? 0 : !root.shownNotification ? 120
                            : toast.contentTransition ? 100 : 150
                        onRunningChanged: if (!running && !root.shownNotification) toast.displayed = null
                    }
                }
                SequentialAnimation {
                    id: contentChange
                    NumberAnimation { target: toast; property: "reveal"; to: 0.65; duration: 50 }
                    NumberAnimation { target: toast; property: "reveal"; to: 1; duration: 50 }
                }
                Connections {
                    target: root
                    function onShownNotificationChanged() { toast.update() }
                }
                Component.onCompleted: update()
                Rectangle {
                    anchors.fill: parent
                    radius: root.controlStyle.radius
                    color: pointer.pressed ? root.controlStyle.press
                        : pointer.containsMouse ? root.controlStyle.hover : "transparent"
                }
                Loader {
                    id: statusIcon
                    width: 16; height: 16
                    anchors.left: parent.left
                    anchors.verticalCenter: parent.verticalCenter
                    opacity: toast.reveal
                    readonly property string severity: toast.displayed ? toast.displayed.severity : "info"
                    readonly property bool progress: severity === "progress"
                    active: !progress || (toast.visible && !!root.shownNotification)
                    sourceComponent: progress ? runixControlStyle.busyIndicator : runixIconComponent
                    onLoaded: {
                        if (progress) {
                            item.operationKey = Qt.binding(() => toast.displayed ? String(toast.displayed.id) : "")
                            item.reducedMotion = Qt.binding(() => root.reducedMotion)
                            item.tint = Qt.binding(() => root.controlStyle.loader)
                            return
                        }
                        item.name = Qt.binding(() => ({error: "circle-x", warning: "triangle-alert",
                            success: "circle-check"})[statusIcon.severity] || "info")
                        item.size = 16
                        item.color = Qt.binding(() => root.controlStyle.hueIcon(
                            ({error: "red", warning: "yellow", success: "green"})[statusIcon.severity] || "blue"))
                    }
                }
                Label {
                    id: toastTitle
                    x: 24
                    anchors.verticalCenter: parent.verticalCenter
                    width: Math.max(0, Math.min(implicitWidth, parent.width - x
                        - (percentage.visible ? percentage.width + 8 : 0)))
                    text: toast.displayed ? toast.displayed.title : ""
                    textFormat: Text.PlainText
                    elide: Text.ElideRight
                    maximumLineCount: 1
                    color: root.controlStyle.text
                    opacity: toast.reveal
                }
                Label {
                    anchors.left: toastTitle.right
                    anchors.leftMargin: 8
                    anchors.right: percentage.visible ? percentage.left : parent.right
                    anchors.rightMargin: percentage.visible ? 8 : 0
                    anchors.verticalCenter: parent.verticalCenter
                    visible: width > 0
                    text: toast.displayed ? toast.displayed.message : ""
                    textFormat: Text.PlainText
                    maximumLineCount: 1
                    elide: Text.ElideRight
                    color: root.controlStyle.secondary
                    opacity: toast.reveal
                }
                Label {
                    id: percentage
                    anchors.right: parent.right
                    anchors.verticalCenter: parent.verticalCenter
                    visible: statusIcon.severity === "progress" && root.notificationProgress >= 0
                        && leading.width >= 80
                    text: root.controlStyle.percent(Math.max(0, Math.min(1, root.notificationProgress)), 0)
                    color: root.controlStyle.secondary
                    opacity: toast.reveal
                }
                MouseArea {
                    id: pointer
                    anchors.fill: parent
                    hoverEnabled: true
                    property var capturedID: null
                    property var capturedRevision: null
                    onContainsMouseChanged: root.notificationReadingChanged(containsMouse && toast.interactive)
                    onEnabledChanged: if (!enabled) root.notificationReadingChanged(false)
                    onPressed: {
                        capturedID = toast.displayed ? toast.displayed.id : null
                        capturedRevision = toast.displayed ? toast.displayed.action_revision : null
                    }
                    onClicked: {
                        if (toast.interactive && capturedID === root.shownNotification.id
                                && capturedRevision === root.shownNotification.action_revision)
                            root.notificationOpened()
                    }
                    onCanceled: capturedID = null
                    onDoubleClicked: function(event) { event.accepted = true }
                }
            }
            Target {
                id: notificationButton
                anchors.right: parent.right
                anchors.verticalCenter: parent.verticalCenter
                visible: !!root.shownNotification && !!root.notificationAction
                    && leading.width >= implicitWidth + 96 + root.controlStyle.spacing
                text: root.notificationAction ? root.notificationAction.label : ""
                shortcut: ""
                busy: !!root.notificationAction && !!root.notificationAction.busy
                operationKey: busy && root.shownNotification ? root.shownNotification.id + ":" + root.notificationAction.id : ""
                destructive: !!root.notificationAction && !!root.notificationAction.destructive
                available: visible && root.allowed && !!root.notificationAction
                    && root.notificationAction.enabled && !busy
                captureTarget: function() { return root.notificationAction }
                onInvoked: function(captured) { if (captured) root.notificationTriggered(captured) }
            }
    }
    RowLayout {
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.bottom: parent.bottom
        height: root.footerHeight
        spacing: root.controlStyle.spacing
        Target {
            id: backButton
            objectName: "screen-back"
            visible: root.backAvailable
            text: root.cancelExit ? "Cancel" : "Back"
            implicitWidth: Math.max(28, implicitHeight)
            available: root.backAllowed
            pending: root.backPending
            Accessible.description: text + " (Esc)"
            Loader {
                active: backButton.hovered
                sourceComponent: runixToolTipComponent
                onLoaded: { item.text = backButton.text + " (Esc)"; item.open() }
            }
            contentItem: Loader {
                width: 16; height: 16
                sourceComponent: runixIconComponent
                onLoaded: {
                    item.name = "chevron-left"
                    item.size = 16
                    item.color = Qt.binding(() => backButton.available ? root.controlStyle.icon : root.controlStyle.disabled)
                }
            }
            captureTarget: function() { return root.screenIdentity }
            onInvoked: function(screen) { if (root.backAllowed && !root.backPending) root.backRequested(screen) }
        }
        Rectangle {
            visible: backButton.visible
            Layout.preferredWidth: 1
            Layout.preferredHeight: 16
            Layout.alignment: Qt.AlignVCenter
            color: root.controlStyle.separator
        }
        RowLayout {
            id: identity
            Layout.fillWidth: true
            Layout.minimumWidth: 0
            spacing: root.controlStyle.spacing
            Accessible.role: Accessible.StaticText
            Accessible.name: root.contextLabel
            Accessible.description: root.contextLabel
            Loader {
                visible: root.contextIcon.length > 0
                width: visible ? 20 : 0
                height: 20
                Layout.alignment: Qt.AlignVCenter
                sourceComponent: runixIconComponent
                onLoaded: {
                    item.source = Qt.binding(() => root.contextIcon)
                    item.size = 20
                    item.color = Qt.binding(() => root.controlStyle.secondaryIcon)
                }
                Accessible.ignored: true
            }
            Label {
                id: identityLabel
                Layout.fillWidth: true
                Layout.minimumWidth: 0
                text: root.contextLabel
                textFormat: Text.PlainText
                color: root.controlStyle.secondary
                elide: Text.ElideRight
                Accessible.ignored: true
            }
            Label {
                visible: !!root.contextStatus
                text: root.contextStatus
                textFormat: Text.PlainText
                color: root.controlStyle.secondary
                Layout.minimumWidth: 0
                Layout.maximumWidth: Math.max(0, identity.width - 75)
                elide: Text.ElideRight
                Accessible.name: text
            }
            HoverHandler { id: identityHover }
            Loader {
                active: identityHover.hovered && identityLabel.truncated
                sourceComponent: runixToolTipComponent
                onLoaded: {
                    const tooltip = item
                    tooltip.parent = identity
                    tooltip.text = root.contextLabel
                    tooltip.x = 0
                    tooltip.y = Qt.binding(function() { return -tooltip.height - root.controlStyle.spacing })
                    tooltip.width = Qt.binding(function() { return Math.min(tooltip.implicitWidth, root.width) })
                    tooltip.open()
                }
            }
        }
        Target {
            id: primaryButton
            visible: !!root.primaryAction
            objectName: root.primaryObjectName
            Layout.minimumWidth: visible ? Math.min(implicitWidth, 100) : 0
            Layout.maximumWidth: Math.max(0, root.width / 2)
            operationKey: root.primaryAction ? root.screenIdentity + ":" + root.primaryAction.id : ""
            text: !root.primaryAction ? "" : showBusy
                ? root.primaryAction.busyLabel || "Working…" : root.primaryAction.label
            shortcut: root.primaryShortcut
            busy: !!root.primaryAction && !!root.primaryAction.busy
            destructive: !!root.primaryAction && !!root.primaryAction.destructive
            available: root.allowed && !!root.primaryAction && !!root.primaryAction.enabled && !busy
            pending: root.presentationPending
            captureTarget: function() { return root.primaryAction }
            onInvoked: function(captured) { root.invoke(captured) }
        }
        Target {
            id: actionsButton
            visible: root.actionsAvailable
            text: "Actions"
            shortcut: root.actionHost ? root.actionHost.binding("actions").hint : "Alt+A"
            available: root.toggleAllowed && root.actionsAvailable
            pending: root.presentationPending
            onInvoked: root.toggleRequested()
        }
    }
}
