import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

Rectangle {
    id: root
    objectName: "settings-theme-preview"
    property var appearance: activeAppearance
    readonly property var previewStyle: runixControlStyleComponent.createObject(root,
        {foregrounds: Qt.binding(() => root.appearance.foregrounds),
         surfaces: Qt.binding(() => root.appearance.surfaces)})
    implicitHeight: content.implicitHeight + 2
    radius: previewStyle.settingsGroupRadius
    border.width: 1
    border.color: previewStyle.fieldBorder
    clip: true
    // A neutral procedural sample, never a desktop capture or wallpaper file.
    color: appearance.effectiveAppearance === "light" ? Qt.rgba(0.90, 0.90, 0.90, 1) : Qt.rgba(0.26, 0.26, 0.26, 1)
    Rectangle {
        anchors.fill: parent
        anchors.margins: 1
        radius: root.radius
        opacity: root.appearance.rootOpacity
        gradient: Gradient {
            GradientStop { position: 0; color: root.appearance.surfaces.root_0 }
            GradientStop { position: 0.25; color: root.appearance.surfaces.root_25 }
            GradientStop { position: 0.5; color: root.appearance.surfaces.root_50 }
            GradientStop { position: 0.7; color: root.appearance.surfaces.root_70 }
            GradientStop { position: 1; color: root.appearance.surfaces.root_100 }
        }
    }
    Accessible.role: Accessible.StaticText
    Accessible.name: "Theme preview"
    Accessible.description: "Search, selected and normal results, and the action bar."
    ColumnLayout {
        id: content
        x: 1
        y: 1
        width: Math.max(0, root.width - 2)
        spacing: 0
        Loader {
            Layout.fillWidth: true
            sourceComponent: runixTextFieldComponent
            onLoaded: {
                item.controlStyle = Qt.binding(() => root.previewStyle)
                item.launcherSearch = true
                item.readOnly = true
                item.focusPolicy = Qt.NoFocus
                item.placeholderText = "Search applications, shortcuts and commands…"
                item.Accessible.ignored = true
            }
        }
        Label {
            Layout.fillWidth: true
            Layout.leftMargin: root.previewStyle.resultHorizontalPadding
            Layout.rightMargin: root.previewStyle.resultHorizontalPadding
            Layout.topMargin: root.previewStyle.resultSectionSpacing / 2
            Layout.bottomMargin: root.previewStyle.resultSectionSpacing / 2
            text: "Favorites"
            textFormat: Text.PlainText
            font.pixelSize: root.previewStyle.resultSectionSize
            font.bold: true
            color: root.previewStyle.secondary
            elide: Text.ElideRight
        }
        Loader {
            Layout.fillWidth: true
            objectName: "settings-theme-preview-row"
            sourceComponent: runixCollectionRowComponent
            onLoaded: {
                item.controlStyle = Qt.binding(() => root.previewStyle)
                item.title = "Settings"
                item.badges = [{text: "prefs", accessibleText: "Alias: prefs"}]
                item.secondaryText = "Change appearance"
                item.accessories = [{kind: "icon", name: "pin", accessibleText: "Pinned to Favorites"},
                    {kind: "text", text: "Command", accessibleText: "Command"}]
                item.iconSource = "runix-icon:settings"
                item.selected = true
            }
        }
        Loader {
            Layout.fillWidth: true
            objectName: "settings-theme-preview-plain-row"
            sourceComponent: runixCollectionRowComponent
            onLoaded: {
                item.controlStyle = Qt.binding(() => root.previewStyle)
                item.title = "Create shortcut"
                item.secondaryText = "Save a website"
                item.accessories = [{kind: "text", text: "Command", accessibleText: "Command"}]
                item.iconSource = "runix-icon:link"
            }
        }
        Loader {
            Layout.fillWidth: true
            Layout.leftMargin: root.previewStyle.contentInset
            Layout.rightMargin: root.previewStyle.contentInset
            sourceComponent: runixActionFooterComponent
            onLoaded: {
                item.controlStyle = Qt.binding(() => root.previewStyle)
                item.contextLabel = "Search"
                item.contextIcon = "runix-icon:runix"
                item.primaryObjectName = ""
                item.backControl.objectName = ""
                item.primaryControl.Accessible.ignored = true
                item.actionsControl.Accessible.ignored = true
                item.actions = [{id: "preview-open", role: "primary", label: "Open settings",
                    enabled: true, shortcut: "Enter"}]
            }
        }
    }
    // Keep sample controls out of pointer interaction without disabled colors.
    MouseArea {
        anchors.fill: parent
        acceptedButtons: Qt.AllButtons
        hoverEnabled: true
        onWheel: function(event) { event.accepted = false }
    }
}
