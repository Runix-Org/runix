import QtQuick

Item {
    id: root
    property string feedback: ""
    property var view: null
    property var identifier: null
    property var unbroken: null
    property var source: null
    property var linkControl: null
    Instantiator {
        id: stateBridge
        model: detailState
        delegate: QtObject {
            required property var model
            readonly property var info: JSON.parse(model.snapshot)
            function copy(value) { model.command = JSON.stringify({op: "copy", text: value}) }
            function link(url) { model.command = JSON.stringify({op: "link", url: url}) }
            onInfoChanged: root.feedback = info.copy_status || info.link_status || ""
        }
    }
    function make(component, parent, properties) {
        const item = component.createObject(parent, properties || {})
        if (item) item.width = Qt.binding(function() { return parent.width })
        return item
    }
    function copyValue(value) {
        const bridge = stateBridge.objectAt(0)
        if (!bridge) return
        bridge.copy(value)
    }
    function openLink(url) {
        const bridge = stateBridge.objectAt(0)
        if (bridge) bridge.link(url)
    }
    function addCopyable(parent, properties) {
        const block = make(runixDetailTextComponent, parent, properties)
        block.copyRequested.connect(function(value) { root.copyValue(value) })
        return block
    }
    Component.onCompleted: {
        view = make(runixDetailViewComponent, root)
        view.anchors.fill = root

        const header = make(runixDetailHeaderComponent, view.contentItem, {
            title: "A long, wrapping specimen title for an installed detail view",
            subtitle: "Application · Utility", fallbackIcon: "app-window"
        })
        make(runixDetailStatusComponent, header.supportingItem, {text: "Ready", kind: "green"})
        make(runixDetailStatusComponent, header.supportingItem, {text: "Local specimen"})
        make(runixDetailHeaderComponent, view.contentItem, {
            title: "Artwork example",
            artwork: "data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' width='64' height='64'%3E"
                + "%3Crect width='64' height='64' rx='12' fill='%235b7cfa'/%3E"
                + "%3Cpath d='M18 32h28M32 18v28' stroke='white' stroke-width='6'/%3E%3C/svg%3E",
            fallbackIcon: ""
        })
        make(runixDetailTextComponent, view.contentItem, {
            text: "A selectable description with multiple lines. It wraps naturally and remains plain text, "
                + "even when its source contains <tags> or **markup**."
        })
        make(runixDetailSectionComponent, view.contentItem, {heading: "Omitted empty section"})

        const properties = make(runixDetailSectionComponent, view.contentItem, {heading: "Properties"})
        make(runixDetailTextComponent, properties.contentItem,
            {label: "Version", text: "2.4.0", compact: true})
        identifier = addCopyable(properties.contentItem, {
            label: "Identifier", text: "org.runix.specimen", compact: true, technical: true,
            copyEnabled: true, copyLabel: "Copy identifier", valueID: "detail-specimen-identifier"
        })

        const longValues = make(runixDetailSectionComponent, view.contentItem, {heading: "Long values"})
        unbroken = addCopyable(longValues.contentItem, {
            label: "Unbroken value", text: "runix-specimen-" + "0123456789abcdef".repeat(10),
            technical: true, copyEnabled: true, copyLabel: "Copy unbroken value",
            valueID: "detail-specimen-unbroken"
        })
        source = addCopyable(longValues.contentItem, {
            label: "Multiline technical source",
            text: "#!/usr/bin/env runix\nlaunch --profile " + "specimen-".repeat(12)
                + "\n# Source stays selectable and wraps in narrow views.\n"
                + "set MODE=detail\nrunix inspect --verbose",
            technical: true, code: true, copyEnabled: true, copyLabel: "Copy technical source",
            valueID: "detail-specimen-source"
        })

        const linkSection = make(runixDetailSectionComponent, view.contentItem, {heading: "Tags and links"})
        make(runixDetailTagsComponent, linkSection.contentItem,
            {values: ["desktop", "Wayland", "utility"]})
        linkControl = make(runixDetailLinkComponent, linkSection.contentItem, {
            text: "Open the specimen reference", url: "https://example.invalid/runix-specimen"
        })
        linkControl.activationRequested.connect(function(url) { root.openLink(url) })

        make(runixDetailDividerComponent, view.contentItem)
        make(runixDetailStatusComponent, view.contentItem,
            {text: "Native selection and exact source copying", kind: "blue"})
        make(runixDetailStatusComponent, view.contentItem,
            {text: "All specimen capabilities are shown", kind: "blue"})
    }
}
