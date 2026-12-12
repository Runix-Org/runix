import Runix.Input 1.0
import QtQuick
import QtQuick.Controls

Flickable {
    id: root

	function themeHTML(source) {
		const border = runixControlStyle.fieldBorder.toString()
		const field = runixControlStyle.surface.toString()
		const baseSize = Math.max(14, contentText.font.pixelSize > 0
			? contentText.font.pixelSize : Qt.application.font.pixelSize)
		return source
			.replace(/<h([1-6])>/g, (tag, level) => {
				const sizes = [1.65, 1.4, 1.22, 1.12, 1.05, 1]
				return '<h' + level + ' style="font-size:' + Math.round(baseSize * sizes[level - 1])
					+ 'px; margin-top:0.8em; margin-bottom:0.4em">'
			})
			.replace(/<blockquote>/g, '<blockquote style="border-left:2px solid ' + border
				+ '; padding-left:8px; margin-left:4px">')
			.replace(/<table width="100%" border="1" cellspacing="0" cellpadding="4">/g,
				'<table width="100%" border="1" cellspacing="0" cellpadding="4" style="border-color:'
				+ border + '; border-collapse:collapse">')
			.replace(/<(th|td) align="(left|center|right)">/g, (tag, cell, alignment) =>
				'<' + cell + ' align="' + alignment + '" style="border-color:' + border + '; padding:4px'
				+ (cell === "th" ? '; background-color:' + field : '') + '">')
			.replace(/<p class="code-language">/g, '<p style="color:'
				+ runixControlStyle.secondary.toString() + '; font-size:small; margin:0 0 4px 0">')
			.replace(/<span class="task-checked">/g, '<span style="color:'
				+ runixControlStyle.hueText("blue").toString() + '; font-weight:bold">')
			.replace(/<span class="task-open">/g, '<span style="color:'
				+ runixControlStyle.secondary.toString() + '; font-weight:bold">')
			.replace(/<pre style="white-space:pre-wrap"><code>/g,
				'<pre style="white-space:pre-wrap; background-color:' + field
				+ '; border:1px solid ' + border + '; padding:8px"><code>')
			.replace(/<code>/g, '<code style="font-family:monospace; background-color:' + field + '">')
			.replace(/<hr>/g, '<hr color="' + border + '">')
	}

	function updateRenderedHTML() {
		const index = runixMarkdownBridge.index(0, 0)
		runixMarkdownBridge.setData(index,
			JSON.stringify({text: text, owner: ownerID, view: attachmentViewID, visible: visible,
				width: Math.floor(Math.max(0,
					width - contentText.leftPadding - contentText.rightPadding)),
				foreground: contentText.color.toString(),
				accent: runixControlStyle.hueText("blue").toString(),
				secondary: runixControlStyle.secondary.toString()}), Qt.UserRole + 2)
		if (visible) {
			renderedHTML = runixMarkdownBridge.data(index, Qt.UserRole + 3)
			rendered = true
		}
	}
	Component.onCompleted: updateRenderedHTML()
	onTextChanged: {
		contentY = 0
		updateRenderedHTML()
	}
	onVisibleChanged: updateRenderedHTML()
	onOwnerIDChanged: {
		contentY = 0
		updateRenderedHTML()
	}
	onWidthChanged: if (visible) updateRenderedHTML()
	property string renderedHTML: ""
	property bool rendered: false
	readonly property alias document: contentText
	property string text: ""
	property string ownerID: ""
	property bool modeShortcutEnabled: true
    property bool insetDocument: false
	property string themeSignature: [contentText.color, contentText.font.pixelSize,
		runixControlStyle.hueText("blue"), runixControlStyle.secondary,
		runixControlStyle.fieldBorder, runixControlStyle.surface].join("|")
	onThemeSignatureChanged: if (visible) updateRenderedHTML()
	readonly property string attachmentViewID: Math.random().toString(36).slice(2)
	signal linkActivated(string url)
	signal modeToggleRequested()
	Connections {
		target: runixMarkdownBridge
		function onDataChanged(topLeft, bottomRight, roles) {
			if (roles && roles.indexOf(Qt.UserRole + 10) >= 0 && root.visible)
				root.updateRenderedHTML()
		}
	}
	Component.onDestruction: {
		const index = runixMarkdownBridge.index(0, 0)
		runixMarkdownBridge.setData(index,
			JSON.stringify({text: text, owner: ownerID, view: attachmentViewID,
				visible: false, width: 0}), Qt.UserRole + 2)
	}
    clip: true
    boundsBehavior: Flickable.StopAtBounds
    contentWidth: width
    contentHeight: contentText.implicitHeight
    focus: true
    ScrollBar.vertical: runixScrollBarComponent.createObject(null,
        {policy: ScrollBar.AsNeeded})

    PhysicalShortcut {
        sequence: "Ctrl+E"
        enabled: root.modeShortcutEnabled && (root.activeFocus || contentText.activeFocus)
        onActivated: root.modeToggleRequested()
    }

    TextArea {
        id: contentText
        width: root.width
        Binding on padding {
            when: root.insetDocument
            value: runixControlStyle.contentInset
        }
        onLeftPaddingChanged: if (root.visible) root.updateRenderedHTML()
        onRightPaddingChanged: if (root.visible) root.updateRenderedHTML()
        text: root.rendered ? '<div style="color:' + contentText.color + '">'
            + root.themeHTML(root.renderedHTML).replace(/<a href=/g,
                '<a style="color:' + activeAppearance.foregrounds["blue-text"]
                    + '; text-decoration:underline" href=') + '</div>' : root.text
        textFormat: root.rendered ? TextEdit.RichText : TextEdit.PlainText
        wrapMode: TextEdit.WrapAnywhere
        readOnly: true
        selectByMouse: true
        persistentSelection: true
        onLinkActivated: link => {
            const index = runixMarkdownBridge.index(0, 0)
            runixMarkdownBridge.setData(index, link, Qt.UserRole + 4)
            if (runixMarkdownBridge.data(index, Qt.UserRole + 5)) root.linkActivated(link)
        }
        focus: root.visible
        background: Item {}
        color: runixControlStyle.foreground(contentText)
        selectionColor: activeAppearance.surfaces.selection
        selectedTextColor: runixControlStyle.selectedText
    }
}
