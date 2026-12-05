import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import QtQuick.Window

ScrollView {
    id: gallery
    ScrollBar.vertical: runixScrollBarComponent.createObject(null)
    clip: true
    contentWidth: availableWidth
    contentHeight: galleryContent.implicitHeight + 8
    readonly property var firstInput: searchField.item
    readonly property var controlPicker: controlPickerLoader.item
    readonly property var rolePicker: rolePickerLoader.item
    property var controls: ({})
    readonly property var settingsEditState: runixSettingsEditComponent.createObject(gallery,
        {committedValue: "A sample label", localValue: "A sample label"})
    readonly property var settingsChoiceEditState: runixSettingsEditComponent.createObject(gallery,
        {committedValue: "Comfortable", localValue: "Comfortable"})
    property var settingsLongRow: null
    property var settingsChoiceRow: null
    property var settingsTextRow: null
    property var settingsLongField: null
    property var settingsChoice: null
    property var settingsTextEditor: null
    property var settingsTextField: null
    property var settingsResetButton: null
    property int settingsCommitCount: 0
    property string selectedID: "gallery-search"
    property string selectedRole: "primary"
    readonly property var selectedControl: controls[selectedID]
    property int activationCount: 0
    property var activeChoice: null
    property string markdownLink: ""
    readonly property string markdownSample: "# Markdown — Заметка 👋\n\n"
        + "A **bold** word, *emphasis*, ~~removed~~ and `inline code`.\n\n"
        + "This paragraph checks wrapping in a narrow editor and preview without changing the source; "
        + "русский текст and emoji 👋 remain readable when the available line width changes.\n\n"
        + "> A quote with a [safe link](https://example.com/markdown).\n\n"
        + "- [x] Finished task\n- [ ] Next task\n\n"
        + "| Name | Value |\n| --- | --- |\n| Русский | Emoji 👋 |\n\n"
        + "```go\n// Source stays unchanged\nfmt.Println(\"hello\")\n"
        + "// This deliberately long code line checks that narrow previews wrap readable code "
        + "without losing the end of the line or changing the authoritative Markdown source.\n```\n\n"
        + "![Private image](file:///private/image.png)\n\n<script>blocked()</script>"
    function openMarkdownLink(url) {
        gallery.markdownLink = url
        const bridge = markdownLinks.objectAt(0)
        if (bridge) bridge.open(url)
    }
    Instantiator {
        id: markdownLinks
        model: detailState
        delegate: QtObject {
            required property var model
            function open(url) { model.command = JSON.stringify({op: "link", url: url}) }
        }
    }
    function markdownLinkBounds() {
        const editor = markdownEditor.item
        if (!editor || !editor.preview || !editor.previewView) return null
        const field = editor.previewView.document
        const position = field.getText(0, field.length).indexOf("safe link")
        if (position < 0) return null
        const rect = field.positionToRectangle(position)
        const origin = field.mapToItem(gallery.Window.window.contentItem, rect.x, rect.y)
        return {x: origin.x, y: origin.y, width: 40, height: rect.height}
    }
    function choiceIsComposing() {
        return activeChoice && activeChoice.opened && activeChoice.searchFieldItem.inputMethodComposing
    }
    function closeChoice() {
        if (activeChoice && activeChoice.opened) { activeChoice.close(); return true }
        return false
    }
    function openChoice(loader, focusItem) {
        const picker = loader.item
        closeContextActions()
        for (const candidate of [providerPicker.item, sourcePicker.item, targetPicker.item, longPicker.item])
            if (candidate && candidate !== picker && candidate.opened) candidate.close(false)
        picker.fallbackFocus = focusItem || firstInput
        activeChoice = picker
        picker.open()
    }
    function closeContextActions() {
        if (!contextActions.item || !contextActions.item.opened) return false
        contextActions.item.close()
        return true
    }
    Loader {
        id: contextActions
        parent: gallery.Window.window ? gallery.Window.window.contentItem : gallery
        anchors.fill: parent
        z: 50
        sourceComponent: runixActionPanelComponent
        onLoaded: {
            item.allowed = Qt.binding(function() {
                return gallery.visible && !(gallery.activeChoice && gallery.activeChoice.opened)
                    && !(dialogPopup.item && dialogPopup.item.opened)
            })
            item.contextKey = "gallery-context-actions"
            item.fallbackFocus = Qt.binding(function() { return gallery.firstInput })
            item.bottomInset = 16
            item.actions = [
                {id: "long", label: "Open an action with a long label that must not overlap its shortcut or popup border",
                    shortcut: "Enter", enabled: true},
                {id: "disabled", label: "Unavailable action", enabled: false},
                {id: "busy", label: "Saving changes…", enabled: true, busy: true},
                {id: "delete", label: "Delete item", enabled: true, destructive: true}
            ].concat(Array.from({length: 12}, function(_, index) {
                return {id: "extra-" + index, label: "Additional action " + (index + 1), enabled: true}
            }))
            item.triggered.connect(function() { gallery.activationCount++ })
        }
    }
    function clearPassword() {
        if (passwordField.item) passwordField.item.clear()
    }
    onVisibleChanged: if (!visible) clearPassword()
    function reveal(item) {
        if (item === sourceEditor.item) item = sourceScroll
        if (markdownEditor.item && item === markdownEditor.item.sourceEditor) item = markdownEditor
        const view = contentItem
        const y = item.mapToItem(galleryContent, 0, 0).y + galleryContent.y
        const maximum = Math.max(0, contentHeight - availableHeight)
        if (y < view.contentY) view.contentY = Math.max(0, y - 4)
        else if (y + item.height > view.contentY + availableHeight)
            view.contentY = Math.min(maximum, y + item.height + 4 - availableHeight)
    }
    function choiceInspection(picker) {
        const result = {opened: picker.opened, commits: picker.snapshot.commits,
            chosen_id: picker.snapshot.chosen_id, editor_focused: sourceEditor.item.activeFocus,
            selection_start: sourceEditor.item.selectionStart, selection_end: sourceEditor.item.selectionEnd,
            cursor_position: sourceEditor.item.cursorPosition, scroll_y: sourceScroll.contentItem.contentY}
        if (picker.opened) Object.assign(result, {query: picker.query, selected_id: picker.selectedId,
            generation: picker.snapshot.generation, filter_pending: picker.filterPending,
            focused: picker.searchFieldItem.activeFocus, panel: picker.inspect()})
        return result
    }
    function inspect(control) {
        if (control === choiceProviderButton.item) return choiceInspection(providerPicker.item)
        if (control === choiceSourceButton.item) return choiceInspection(sourcePicker.item)
        if (control === choiceTargetButton.item) return choiceInspection(targetPicker.item)
        if (control === choiceLongButton.item) return choiceInspection(longPicker.item)
        const result = {
            focused: control.activeFocus, visual_focus: control.visualFocus,
            hovered: control.hovered, pressed: control.pressed,
            opened: control.opened,
            popup_open: control.popup && control.popup.visible !== undefined ? control.popup.visible
                : control === actionMenuButton.item ? actionMenu.item.opened
                : control === contextActionsButton.item ? !!contextActions.item && contextActions.item.opened
                : control === dialogButton.item ? dialogPopup.item.opened
                : control === popoverButton.item ? popoverPopup.item.opened
                : control === tooltipButton.item ? tooltipPopup.item.visible : undefined,
            checked: control.checked,
            read_only: control.readOnly,
            value: control.value,
            selection_start: control.selectionStart,
            selection_end: control.selectionEnd,
            busy: control.busy,
            enabled: control.enabled, activations: activationCount
        }
        if (control.currentIndex !== undefined) {
            result.current_index = control.currentIndex
            result.display_text = control.displayText
        }
        if (control.recording !== undefined) {
            result.recording = control.recording
            result.shortcut = control.sequence
        }
        if (control === actionMenuButton.item) result.menu_index = actionMenu.item.currentIndex
        if (control === contextActionsButton.item && contextActions.item) result.panel = contextActions.item.inspect()
        return result
    }
    ButtonGroup { id: radioChoices }
    ColumnLayout {
        id: galleryContent
        x: 4
        y: 4
        width: Math.max(0, gallery.availableWidth - 8)
        spacing: runixControlStyle.spacing
        Label { text: "Shared Markdown source and safe preview"; font.bold: true }
        Loader {
            id: markdownEditor
            Layout.fillWidth: true
            Layout.preferredHeight: 300
            sourceComponent: runixMarkdownEditorComponent
            onLoaded: {
                item.text = gallery.markdownSample
                item.sourceEditor.Accessible.name = "Markdown source"
                item.linkActivated.connect(gallery.openMarkdownLink)
            }
        }
        Loader {
            id: markdownMode
            sourceComponent: runixButtonComponent
            onLoaded: {
                item.text = Qt.binding(function() {
                    return markdownEditor.item && markdownEditor.item.preview ? "Edit source" : "Preview"
                })
                item.focusPolicy = Qt.TabFocus
                item.clicked.connect(function() {
                    markdownEditor.item.preview = !markdownEditor.item.preview
                })
            }
        }
        Label { text: "Independent read-only Markdown view" }
        Loader {
            id: markdownView
            Layout.fillWidth: true
            Layout.preferredHeight: 260
            sourceComponent: runixMarkdownViewComponent
            onLoaded: {
                item.text = gallery.markdownSample
                item.linkActivated.connect(gallery.openMarkdownLink)
            }
        }
        Label { text: "Translation choice laboratory"; font.bold: true }
        Label {
            Layout.fillWidth: true
            wrapMode: Text.Wrap
            text: "Local specimens only. These controls do not send translation requests."
        }
        RowLayout {
            Layout.fillWidth: true
            Loader {
                id: choiceProviderButton
                Layout.fillWidth: true
                sourceComponent: runixButtonComponent
                onLoaded: { item.text = "Provider"; item.focusPolicy = Qt.TabFocus; item.objectName = "gallery-choice-provider"; item.clicked.connect(function() { gallery.openChoice(providerPicker, gallery.firstInput) }) }
            }
            Loader {
                id: choiceSourceButton
                Layout.fillWidth: true
                sourceComponent: runixButtonComponent
                onLoaded: { item.text = "Source"; item.focusPolicy = Qt.TabFocus; item.objectName = "gallery-choice-source"; item.clicked.connect(function() { gallery.openChoice(sourcePicker, sourceEditor.item) }) }
            }
            Loader {
                id: choiceTargetButton
                Layout.fillWidth: true
                sourceComponent: runixButtonComponent
                onLoaded: { item.text = "Target"; item.focusPolicy = Qt.TabFocus; item.objectName = "gallery-choice-target"; item.clicked.connect(function() { gallery.openChoice(targetPicker, sourceEditor.item) }) }
            }
            Loader {
                id: choiceLongButton
                Layout.fillWidth: true
                sourceComponent: runixButtonComponent
                onLoaded: { item.text = "Long catalog"; item.focusPolicy = Qt.TabFocus; item.objectName = "gallery-choice-long"; item.clicked.connect(function() { gallery.openChoice(longPicker, gallery.firstInput) }) }
            }
        }
        Label { text: "Source editor — focus and selection specimen" }
        ScrollView {
            id: sourceScroll
            Layout.fillWidth: true
            Layout.preferredHeight: 100
            contentWidth: availableWidth
            contentHeight: sourceEditor.height
            clip: true
            ScrollBar.vertical: runixScrollBarComponent.createObject(null)
            Loader {
                id: sourceEditor
                width: sourceScroll.availableWidth
                height: item ? Math.max(sourceScroll.availableHeight, item.implicitHeight) : 100
                sourceComponent: runixTextAreaComponent
                onLoaded: {
                    item.objectName = "gallery-translation-source"
                    item.Accessible.name = "Translation source editor"
                    item.text = Array.from({length: 16}, (_, index) => "Source line " + (index + 1)).join("\n")
                }
            }
        }
        Loader {
            id: providerPicker
            parent: gallery.Window.window ? gallery.Window.window.contentItem : gallery
            anchors.fill: parent
            z: 60
            sourceComponent: runixSearchableChoiceComponent
        }
        Loader {
            id: sourcePicker
            parent: gallery.Window.window ? gallery.Window.window.contentItem : gallery
            anchors.fill: parent
            z: 60
            sourceComponent: runixSearchableChoiceComponent
        }
        Loader {
            id: targetPicker
            parent: gallery.Window.window ? gallery.Window.window.contentItem : gallery
            anchors.fill: parent
            z: 60
            sourceComponent: runixSearchableChoiceComponent
        }
        Loader {
            id: longPicker
            parent: gallery.Window.window ? gallery.Window.window.contentItem : gallery
            anchors.fill: parent
            z: 60
            sourceComponent: runixSearchableChoiceComponent
        }
        Repeater {
            model: galleryProviderChoices
            delegate: Item {
                id: providerChoiceState
                required property var model
                Binding { target: providerPicker.item; property: "snapshot"; value: JSON.parse(providerChoiceState.model.snapshot) }
                Connections {
                    target: providerPicker.item
                    function onFilterRequested(query) {
                        providerChoiceState.model.command = JSON.stringify({action: "filter", query: query})
                    }
                    function onChosen(id, generation) {
                        providerChoiceState.model.command = JSON.stringify({action: "choose", id: id, generation: generation})
                    }
                }
            }
        }
        Repeater {
            model: gallerySourceChoices
            delegate: Item {
                id: sourceChoiceState
                required property var model
                Binding { target: sourcePicker.item; property: "snapshot"; value: JSON.parse(sourceChoiceState.model.snapshot) }
                Connections {
                    target: sourcePicker.item
                    function onFilterRequested(query) {
                        sourceChoiceState.model.command = JSON.stringify({action: "filter", query: query})
                    }
                    function onChosen(id, generation) {
                        sourceChoiceState.model.command = JSON.stringify({action: "choose", id: id, generation: generation})
                    }
                }
            }
        }
        Repeater {
            model: galleryTargetChoices
            delegate: Item {
                id: targetChoiceState
                required property var model
                Binding { target: targetPicker.item; property: "snapshot"; value: JSON.parse(targetChoiceState.model.snapshot) }
                Connections {
                    target: targetPicker.item
                    function onFilterRequested(query) {
                        targetChoiceState.model.command = JSON.stringify({action: "filter", query: query})
                    }
                    function onChosen(id, generation) {
                        targetChoiceState.model.command = JSON.stringify({action: "choose", id: id, generation: generation})
                    }
                }
            }
        }
        Repeater {
            model: galleryLongChoices
            delegate: Item {
                id: longChoiceState
                required property var model
                Binding { target: longPicker.item; property: "snapshot"; value: JSON.parse(longChoiceState.model.snapshot) }
                Connections {
                    target: longPicker.item
                    function onFilterRequested(query) {
                        longChoiceState.model.command = JSON.stringify({action: "filter", query: query})
                    }
                    function onChosen(id, generation) {
                        longChoiceState.model.command = JSON.stringify({action: "choose", id: id, generation: generation})
                    }
                }
            }
        }
        Component.onCompleted: {
            for (const pair of [[providerPicker, "galleryProviderChoices", "Choose a provider"],
                [sourcePicker, "gallerySourceChoices", "Choose a source language"],
                [targetPicker, "galleryTargetChoices", "Choose a target language"],
                [longPicker, "galleryLongChoices", "Laboratory long catalog"]]) {
                const picker = pair[0].item
                picker.allowed = Qt.binding(function() {
                    return gallery.visible && !(dialogPopup.item && dialogPopup.item.opened)
                })
                picker.contextKey = pair[1]
                picker.title = pair[2]
                picker.bottomInset = 16
                picker.currentId = Qt.binding(function() { return picker.snapshot.chosen_id || "" })
            }
        }
        Label { text: "Shared controls"; font.pixelSize: 18 }
        Label {
            Layout.fillWidth: true
            wrapMode: Text.Wrap
            color: activeAppearance.foregrounds.secondary
            text: "Use Tab, Space, arrow keys, and the pointer. These specimens use the shared product controls."
        }
        Label { text: "Search" }
        Loader {
            id: searchField
            Layout.fillWidth: true
            sourceComponent: runixTextFieldComponent
            onLoaded: { item.search = true; item.placeholderText = "Search text" }
        }
        Label { text: "Calculator result card"; font.bold: true }
        Loader {
            id: calculatorFixture
            Layout.fillWidth: true
            sourceComponent: runixCalculatorCardComponent
            onLoaded: {
                item.info = Qt.binding(function() { return JSON.parse(calculatorFixtureState.snapshot) })
                item.selected = true
            }
        }
        QtObject {
            id: calculatorFixtureState
            property string command: ""
            property string snapshot: JSON.stringify({input_revision: 1, result_revision: 1,
                status: "ready", visible: true, copyable: true, expression: "(18.5 km) / (2 h)",
                answer: "9.25 km/h", approximate: false, currency: "", warning: "",
                initial_selection: false, availability: "available", replacement_revision: 0,
                replacement_text: ""})
        }
        Label { text: "Text" }
        Loader {
            id: plainField
            Layout.fillWidth: true
            sourceComponent: runixTextFieldComponent
            onLoaded: { item.placeholderText = "Enter text"; item.text = "Editable text" }
        }
        Label { text: "Password" }
        Loader {
            id: passwordField
            Layout.fillWidth: true
            sourceComponent: runixTextFieldComponent
            onLoaded: { item.placeholderText = "Enter a sample password"; item.echoMode = TextInput.Password }
        }
        Label { text: "Validation and editing focus" }
        Loader {
            id: errorField
            Layout.fillWidth: true
            sourceComponent: runixTextFieldComponent
            onLoaded: { item.errorText = "This value needs attention"; item.text = "Invalid value" }
        }
        Label {
            Layout.fillWidth: true
            wrapMode: Text.Wrap
            text: "! This value needs attention"
            color: activeAppearance.foregrounds["red-text"]
        }
        Label { text: "Read-only text — select and copy" }
        Loader {
            id: readOnlyField
            Layout.fillWidth: true
            sourceComponent: runixTextFieldComponent
            onLoaded: { item.readOnly = true; item.text = "Select and copy this text" }
        }
        Label { text: "Disabled text" }
        Loader {
            id: disabledField
            Layout.fillWidth: true
            sourceComponent: runixTextFieldComponent
            onLoaded: { item.enabled = false; item.text = "Disabled text" }
        }
        Label { text: "Multiline notes" }
        Loader {
            id: notes
            Layout.fillWidth: true
            Layout.preferredHeight: 100
            sourceComponent: runixTextAreaComponent
            onLoaded: { item.placeholderText = "Enter notes"; item.text = "First line\nSecond line" }
        }
        Label { text: "Multiline validation" }
        Loader {
            id: errorNotes
            Layout.fillWidth: true
            Layout.preferredHeight: 70
            sourceComponent: runixTextAreaComponent
            onLoaded: { item.errorText = "Review these notes"; item.text = "Example notes" }
        }
        Label { text: "! Review these notes"; color: activeAppearance.foregrounds["red-text"] }
        Label { text: "Read-only notes" }
        Loader {
            id: readOnlyNotes
            Layout.fillWidth: true
            Layout.preferredHeight: 70
            sourceComponent: runixTextAreaComponent
            onLoaded: { item.readOnly = true; item.text = "Read-only notes\nSelect and copy either line" }
        }
        Label { text: "Disabled notes" }
        Loader {
            id: disabledNotes
            Layout.fillWidth: true
            Layout.preferredHeight: 70
            sourceComponent: runixTextAreaComponent
            onLoaded: { item.enabled = false; item.text = "Disabled notes" }
        }
        Connections {
            target: gallery.settingsEditState
            function onCommitRequested(value, token) {
                gallery.settingsCommitCount++
                settingsEditCompletion.completionToken = token
                settingsEditCompletion.completionValue = value
                settingsEditCompletion.restart()
            }
        }
        Connections {
            target: gallery.settingsChoiceEditState
            function onCommitRequested(value, token) { gallery.settingsChoiceEditState.complete(token, value, "") }
        }
        Timer {
            id: settingsEditCompletion
            property int completionToken: 0
            property var completionValue: ""
            onTriggered: gallery.settingsEditState.complete(completionToken, completionValue,
                completionValue === "fail" ? "This sample value was not accepted. Try another label." : "")
        }
        Loader {
            id: settingsSpecimen
            Layout.fillWidth: true
            sourceComponent: runixSettingsSectionComponent
            onLoaded: {
                item.title = "Settings primitives"
                item.description = "Shared groups, labelled rows, immediate choices, and local text editing."
                item.contentComponent = settingsRowsComponent
            }
        }
        Component {
            id: settingsRowsComponent
            ColumnLayout {
                Loader {
                    id: settingsLongRow
                    Layout.fillWidth: true
                    sourceComponent: runixSettingsRowComponent
                    onLoaded: {
                        item.label = "Long description"
                        item.description = "This supporting text is intentionally long to show wrapping without clipping in a narrow window."
                        item.anchorId = "gallery-settings-long-row"
                        item.separator = false
                        item.editorComponent = settingsLongEditorComponent
                        gallery.settingsLongRow = item
                    }
                }
                Loader {
                    id: settingsChoiceRow
                    Layout.fillWidth: true
                    sourceComponent: runixSettingsRowComponent
                    onLoaded: {
                        item.label = "Immediate choice"
                        item.description = "Choose a display example; selection applies immediately."
                        item.status = Qt.binding(function() { return gallery.settingsChoiceEditState.committedValue })
                        item.anchorId = "gallery-settings-choice"
                        item.separator = true
                        item.editorComponent = settingsChoiceEditorComponent
                        gallery.settingsChoiceRow = item
                    }
                }
                Loader {
                    id: settingsTextRow
                    Layout.fillWidth: true
                    sourceComponent: runixSettingsRowComponent
                    onLoaded: {
                        item.label = "Sample label"
                        item.description = "Enter a label and finish editing to save. Enter ‘fail’ to show a sample failure."
                        item.anchorId = "gallery-settings-text"
                        item.separator = true
                        item.pending = Qt.binding(function() { return gallery.settingsEditState.pending })
                        item.errorText = Qt.binding(function() { return gallery.settingsEditState.visibleError })
                        item.editorComponent = settingsTextEditorComponent
                        gallery.settingsTextRow = item
                    }
                }
                Loader {
                    id: settingsSummaryRow
                    Layout.fillWidth: true
                    sourceComponent: runixSettingsRowComponent
                    onLoaded: {
                        item.label = "Committed value"
                        item.description = "A read-only summary of the local completion specimen."
                        item.anchorId = "gallery-settings-summary"
                        item.separator = true
                        item.status = Qt.binding(function() {
                            return gallery.settingsEditState.pending ? "Saving…" : gallery.settingsEditState.committedValue
                        })
                        item.editorComponent = settingsResetEditorComponent
                    }
                }
            }
        }
        Component {
            id: settingsLongEditorComponent
            Loader {
                sourceComponent: runixTextFieldComponent
                onLoaded: {
                    item.placeholderText = "Sample value"
                    item.Accessible.name = "Long description sample"
                    gallery.settingsLongField = item
                }
            }
        }
        Component {
            id: settingsChoiceEditorComponent
            Loader {
                sourceComponent: runixComboBoxComponent
                onLoaded: {
                    item.model = ["Compact", "Comfortable", "Expanded"]
                    item.Accessible.name = "Immediate choice"
                    item.currentIndex = 1
                    item.activated.connect(function(index) {
                        gallery.settingsChoiceEditState.activate(item.model[index])
                    })
                    gallery.settingsChoice = item
                }
            }
        }
        Component {
            id: settingsTextEditorComponent
            Loader {
                sourceComponent: runixSettingsTextEditorComponent
                onLoaded: {
                    item.editState = gallery.settingsEditState
                    item.label = "Sample label"
                    gallery.settingsTextEditor = item
                    gallery.settingsTextField = item.field
                }
            }
        }
        Component {
            id: settingsResetEditorComponent
            Loader {
                sourceComponent: runixButtonComponent
                onLoaded: {
                    item.text = "Reset sample"
                    item.clicked.connect(function() { gallery.settingsEditState.reset("A sample label") })
                    gallery.settingsResetButton = item
                }
            }
        }
        Connections {
            target: gallery.settingsLongRow
            function onRevealRequested(target) { gallery.reveal(target) }
        }
        Connections {
            target: gallery.settingsTextEditor
            function onRevealRequested(target) { gallery.reveal(target) }
        }
        Connections {
            target: gallery.settingsChoiceRow
            function onRevealRequested(target) { gallery.reveal(target) }
        }
        Connections {
            target: gallery.settingsEditState
            function onLocalValueChanged() {
                gallery.settingsEditState.valid = String(gallery.settingsEditState.localValue).trim().length > 0
                gallery.settingsEditState.validationError = gallery.settingsEditState.valid ? "" : "Enter a label."
            }
        }
        Label { text: "Buttons"; font.bold: true }
        GridLayout {
            columns: 4
            Loader {
                id: actionButton
                sourceComponent: runixButtonComponent
                onLoaded: { item.text = "Action"; item.clicked.connect(function() { gallery.activationCount++ }) }
            }
            Loader {
                id: iconButton
                sourceComponent: runixButtonComponent
                onLoaded: {
                    item.text = "Add"
                    item.iconName = "plus"
                    item.iconOnly = true
                    item.Accessible.name = "Add"
                    item.clicked.connect(function() { gallery.activationCount++ })
                }
            }
            Loader {
                id: destructiveButton
                sourceComponent: runixButtonComponent
                onLoaded: {
                    item.text = "Delete"
                    item.destructive = true
                    item.clicked.connect(function() { gallery.activationCount++ })
                }
            }
            Loader {
                id: busyButton
                sourceComponent: runixButtonComponent
                onLoaded: { item.text = "Working"; item.busy = true; item.enabled = false }
            }
            Loader {
                id: disabledButton
                sourceComponent: runixButtonComponent
                onLoaded: { item.text = "Disabled"; item.enabled = false }
            }
        }
        Label { text: "Gallery activations: " + gallery.activationCount }
        Label { text: "Checkboxes"; font.bold: true }
        GridLayout {
            columns: gallery.availableWidth < 700 ? 2 : 4
            Loader { id: checkedBox; sourceComponent: runixCheckBoxComponent; onLoaded: { item.text = "Checked"; item.checked = true } }
            Loader { id: uncheckedBox; sourceComponent: runixCheckBoxComponent; onLoaded: item.text = "Unchecked" }
            Loader { id: disabledBox; sourceComponent: runixCheckBoxComponent; onLoaded: { item.text = "Disabled checked"; item.checked = true; item.enabled = false } }
            Loader { id: disabledUncheckedBox; sourceComponent: runixCheckBoxComponent; onLoaded: { item.text = "Disabled unchecked"; item.enabled = false } }
        }
        Label { text: "Radio buttons"; font.bold: true }
        GridLayout {
            columns: gallery.availableWidth < 700 ? 2 : 4
            Loader { id: checkedRadio; sourceComponent: runixRadioButtonComponent; onLoaded: { item.text = "Selected"; item.checked = true; item.ButtonGroup.group = radioChoices } }
            Loader { id: uncheckedRadio; sourceComponent: runixRadioButtonComponent; onLoaded: { item.text = "Unselected"; item.ButtonGroup.group = radioChoices } }
            Loader { id: disabledRadio; sourceComponent: runixRadioButtonComponent; onLoaded: { item.text = "Disabled selected"; item.checked = true; item.enabled = false; item.autoExclusive = false } }
            Loader { id: disabledUncheckedRadio; sourceComponent: runixRadioButtonComponent; onLoaded: { item.text = "Disabled unselected"; item.enabled = false } }
        }
        Label { text: "Switches"; font.bold: true }
        GridLayout {
            columns: gallery.availableWidth < 700 ? 2 : 4
            Loader { id: onSwitch; sourceComponent: runixSwitchComponent; onLoaded: { item.text = "On"; item.checked = true } }
            Loader { id: offSwitch; sourceComponent: runixSwitchComponent; onLoaded: item.text = "Off" }
            Loader { id: disabledSwitch; sourceComponent: runixSwitchComponent; onLoaded: { item.text = "Disabled on"; item.checked = true; item.enabled = false } }
            Loader { id: disabledOffSwitch; sourceComponent: runixSwitchComponent; onLoaded: { item.text = "Disabled off"; item.enabled = false } }
        }
        Label { text: "Slider: " + (slider.item ? slider.item.value.toFixed(0) : "") }
        Loader {
            id: slider
            Layout.fillWidth: true
            sourceComponent: runixSliderComponent
            onLoaded: { item.from = 0; item.to = 100; item.stepSize = 1; item.value = 65 }
        }
        Label { text: "Disabled slider: 35" }
        Loader {
            id: disabledSlider
            Layout.fillWidth: true
            sourceComponent: runixSliderComponent
            onLoaded: { item.from = 0; item.to = 100; item.value = 35; item.enabled = false }
        }
        Label { text: "Selection and menus"; font.bold: true }
        RowLayout {
            Layout.fillWidth: true
            Loader {
                id: selectionBox
                sourceComponent: runixComboBoxComponent
                onLoaded: { item.textRole = "text"; item.model = [{text: "Choose an action"}, {text: "Open item"}, {text: "Copy link"}, {text: "Move to folder"}, {text: "Archive item"}, {text: "View details"}, {text: "Share item"}, {text: "Export item"}]; item.currentIndex = 0; item.popup.height = 144; item.activated.connect(function() { gallery.activationCount++ }) }
            }
            Loader { id: disabledSelectionBox; sourceComponent: runixComboBoxComponent; onLoaded: { item.textRole = "text"; item.model = [{text: "Unavailable choice"}]; item.enabled = false } }
        }
        Loader {
            id: actionMenuButton
            sourceComponent: runixButtonComponent
            onLoaded: {
                item.text = "Open action menu"
                item.clicked.connect(function() {
                    item.forceActiveFocus(Qt.TabFocusReason)
                    actionMenu.item.x = item.mapToItem(gallery, 0, 0).x
                    actionMenu.item.y = item.mapToItem(gallery, 0, item.height).y
                    actionMenu.item.open()
                })
            }
        }
        Loader {
            id: contextActionsButton
            sourceComponent: runixButtonComponent
            onLoaded: {
                item.text = "Open contextual Actions"
                item.clicked.connect(function() {
                    item.forceActiveFocus(Qt.TabFocusReason)
                    contextActions.item.open()
                })
            }
        }
        Loader {
            id: actionMenu
            sourceComponent: runixMenuComponent
            onLoaded: {
                item.parent = gallery
                item.width = 240
                for (const properties of [
                    {text: "Open"}, {text: "Mark as read", checkable: true, checked: true},
                    {text: "Unavailable", enabled: false}, {text: "Delete", destructive: true}
                ]) {
                    const row = runixMenuItemComponent.createObject(item.contentItem, properties)
                    row.triggered.connect(function() { gallery.activationCount++ })
                    item.addItem(row)
                }
            }
        }
        Label { text: "Dialog, popover, and tooltip"; font.bold: true }
        RowLayout {
            Loader {
                id: dialogButton
                sourceComponent: runixButtonComponent
                onLoaded: {
                    item.text = "Show dialog"
                    item.clicked.connect(function() { item.forceActiveFocus(Qt.TabFocusReason); dialogPopup.item.open() })
                }
            }
            Loader {
                id: popoverButton
                sourceComponent: runixButtonComponent
                onLoaded: {
                    item.text = "Show popover"
                    item.clicked.connect(function() { item.forceActiveFocus(Qt.TabFocusReason); popoverPopup.item.open() })
                }
            }
            Loader {
                id: tooltipButton
                sourceComponent: runixButtonComponent
                onLoaded: {
                    item.text = "Tooltip"
                    item.clicked.connect(function() { item.forceActiveFocus(Qt.TabFocusReason) })
                    tooltipPopup.item = runixToolTipComponent.createObject(item, {
                        parent: item, text: "The same themed hint for pointer and keyboard focus", delay: 0, timeout: -1
                    })
                    tooltipPopup.item.visible = Qt.binding(function() { return item.hovered || item.visualFocus })
                }
            }
        }
        QtObject { id: tooltipPopup; property var item: null }
        Loader {
            id: dialogPopup
            sourceComponent: runixPopupComponent
            onLoaded: {
                item.parent = gallery
                item.modalScrim = true
                item.width = 320
                item.x = Qt.binding(function() { return Math.max(0, (gallery.width - item.width) / 2) })
                item.y = Qt.binding(function() { return Math.max(0, (gallery.height - item.height) / 2) })
                item.height = 120
                item.contentItem = dialogContent.createObject(item)
            }
        }
        Loader {
            id: popoverPopup
            sourceComponent: runixPopupComponent
            onLoaded: {
                item.parent = gallery
                item.width = 280
                item.x = Qt.binding(function() { return Math.max(0, (gallery.width - item.width) / 2) })
                item.y = Qt.binding(function() { return Math.max(0, (gallery.height - item.height) / 2) })
                item.height = 100
                item.contentItem = popoverContent.createObject(item)
            }
        }
        Component {
            id: dialogContent
            Column {
                spacing: 8
                Text { text: "Dialog specimen"; textFormat: Text.PlainText; color: activeAppearance.foregrounds.primary }
                Text {
                    width: 296
                    wrapMode: Text.Wrap
                    textFormat: Text.PlainText
                    text: "A themed modal surface with focus restoration."
                    color: activeAppearance.foregrounds.secondary
                }
                Loader { sourceComponent: runixButtonComponent; onLoaded: { item.text = "Close"; item.clicked.connect(function() { dialogPopup.item.close() }) } }
            }
        }
        Component {
            id: popoverContent
            Column {
                spacing: 8
                Text { text: "Popover specimen"; color: activeAppearance.foregrounds.primary }
                Text { text: "A non-modal B1 surface."; color: activeAppearance.foregrounds.secondary }
                Loader { sourceComponent: runixButtonComponent; onLoaded: { item.text = "Close"; item.clicked.connect(function() { popoverPopup.item.close() }) } }
            }
        }
        Label { text: "Shortcut and supporting specimens"; font.bold: true }
        GridLayout {
            columns: 2
            Loader { id: keycapSample; sourceComponent: runixSupportingComponent; onLoaded: { item.kind = "keycap"; item.text = "Ctrl" } }
            Loader { id: recorderSample; sourceComponent: runixSupportingComponent; onLoaded: { item.kind = "recorder"; item.text = "Record shortcut" } }
            Loader { id: tagSample; sourceComponent: runixSupportingComponent; onLoaded: { item.kind = "tag"; item.text = "Featured"; item.hue = "purple" } }
            Loader { id: sectionSample; sourceComponent: runixSupportingComponent; onLoaded: { item.kind = "section"; item.text = "Recent items"; item.detail = "6" } }
            Loader { id: statusSample; sourceComponent: runixSupportingComponent; onLoaded: { item.kind = "status"; item.text = "Connected"; item.hue = "green" } }
            Loader { id: iconSample; sourceComponent: runixSupportingComponent; onLoaded: { item.kind = "glyph"; item.iconName = "app-window"; item.detail = "Monochrome UI icon" } }
            Loader {
                id: emptySample
                Layout.fillWidth: true
                Layout.columnSpan: 2
                Layout.minimumWidth: 0
                sourceComponent: runixEmptyStateComponent
                onLoaded: { item.title = "Nothing here yet"; item.description = "Items will appear when available." }
            }
            Loader {
                id: loadingSample
                Layout.fillWidth: true
                Layout.columnSpan: 2
                Layout.minimumWidth: 0
                sourceComponent: runixEmptyStateComponent
                onLoaded: { item.kind = "loading"; item.title = "Loading items"; item.description = "Please wait." }
            }
            Loader { sourceComponent: runixSupportingComponent; onLoaded: { item.kind = "status"; item.text = "Warning"; item.detail = "Review this value"; item.hue = "yellow" } }
            Loader { sourceComponent: runixSupportingComponent; onLoaded: { item.kind = "status"; item.text = "Error"; item.detail = "The sample action failed"; item.hue = "red" } }
            Loader { sourceComponent: runixSupportingComponent; onLoaded: { item.kind = "status"; item.text = "Information"; item.detail = "No action is needed"; item.hue = "blue" } }
        }
        Repeater {
            id: semanticStates
            model: [
                {kind: "no-results", title: "No results", description: "Try a different search."},
                {kind: "error", title: "Could not load items", description: "Items are not available right now."},
                {kind: "permission", title: "Permission required", description: "Allow access before loading these items."},
                {kind: "configuration", title: "Configuration required",
                    description: "Complete setup before loading these items. Other features remain available."}
            ]
            delegate: Loader {
                required property var modelData
                Layout.fillWidth: true
                sourceComponent: runixEmptyStateComponent
                onLoaded: {
                    item.kind = modelData.kind
                    item.title = modelData.title
                    item.description = modelData.description
                }
            }
        }
        Label { text: "Control and sampled contrast inspection"; font.bold: true }
        Loader {
            id: controlPickerLoader
            Layout.fillWidth: true
            sourceComponent: runixComboBoxComponent
            onLoaded: {
                item.model = Qt.binding(function() { return Object.keys(gallery.controls) })
                item.currentIndex = Qt.binding(function() { return item.model.indexOf(gallery.selectedID) })
                item.activated.connect(function() { gallery.selectedID = item.currentText })
            }
        }
        Loader {
            id: rolePickerLoader
            Layout.fillWidth: true
            sourceComponent: runixComboBoxComponent
            onLoaded: {
                item.model = Qt.binding(function() {
                    return activeAppearance.diagnostics.map(function(role) { return role.name })
                })
                item.currentIndex = Qt.binding(function() { return item.model.indexOf(gallery.selectedRole) })
                item.activated.connect(function() { gallery.selectedRole = item.currentText })
            }
        }

        Label {
            id: inspection
            Layout.fillWidth: true
            wrapMode: Text.Wrap
            textFormat: Text.PlainText
            text: {
                const control = gallery.selectedControl
                if (!control) return "Select a control"
                const state = gallery.selectedID === "gallery-password" ? "[redacted]" :
                    JSON.stringify(gallery.inspect(control)) + "\nValue: " +
                    (control.text === undefined ? control.value : control.text)
                const role = activeAppearance.diagnostics.find(function(role) { return role.name === gallery.selectedRole })
                if (!role) return state
                const d = role.diagnostic
                return "Control: " + gallery.selectedID + "\n" + state + "\nRole: " + role.name
                    + "\nOriginal: " + JSON.stringify(role.original) + "\nEffective: " + JSON.stringify(role.effective)
                    + "\nWorst sampled background: " + JSON.stringify(d.worst.color)
                    + "\nContext: " + d.worst.context + " · y=" + d.worst.y
                    + "\nSampled minimum: " + d.minimum.toFixed(3) + " / target " + d.target
                    + " · " + (d.passing ? "passing" : "below target")
                    + " · correction " + (d.changed ? "changed" : "unchanged")
                    + (activeAppearance.preferences.background_mode === "desktop"
                        ? "\nOpaque background only; actual desktop contrast is unknown." : "")
            }
        }
    }
    Component.onCompleted: {
        const entries = [
            ["gallery-markdown", markdownEditor.item.sourceEditor, "multiline", "Markdown source", false],
            ["gallery-markdown-preview", markdownEditor.item.previewView, "status", "Markdown editor preview", false],
            ["gallery-search", searchField, "textbox", "Search", false],
            ["gallery-text", plainField, "textbox", "Text", false],
            ["gallery-password", passwordField, "password", "Password", true],
            ["gallery-error", errorField, "textbox", "Validation", false],
            ["gallery-readonly", readOnlyField, "textbox", "Read-only text", false],
            ["gallery-disabled", disabledField, "textbox", "Disabled text", false],
            ["gallery-notes", notes, "multiline", "Notes", false],
            ["gallery-notes-error", errorNotes, "multiline", "Notes validation", false],
            ["gallery-notes-readonly", readOnlyNotes, "multiline", "Read-only notes", false],
            ["gallery-notes-disabled", disabledNotes, "multiline", "Disabled notes", false],
            ["gallery-translation-source", sourceEditor, "multiline", "Translation source editor", false],
            ["gallery-settings-long", gallery.settingsLongField, "textbox", "Long description sample", false],
            ["gallery-settings-choice", gallery.settingsChoice, "combobox", "Immediate choice", false],
            ["gallery-settings-text", gallery.settingsTextField, "textbox", "Sample label", false],
            ["gallery-settings-reset", gallery.settingsResetButton, "button", "Reset sample", false],
            ["gallery-action", actionButton, "button", "Action", false],
            ["gallery-icon", iconButton, "button", "Add", false],
            ["gallery-destructive", destructiveButton, "button", "Delete", false],
            ["gallery-busy", busyButton, "button", "Working", false],
            ["gallery-disabled-button", disabledButton, "button", "Disabled button", false],
            ["gallery-checked", checkedBox, "checkbox", "Checked", false],
            ["gallery-unchecked", uncheckedBox, "checkbox", "Unchecked", false],
            ["gallery-disabled-checked", disabledBox, "checkbox", "Disabled checked", false],
            ["gallery-disabled-unchecked", disabledUncheckedBox, "checkbox", "Disabled unchecked", false],
            ["gallery-radio-selected", checkedRadio, "radio", "Selected", false],
            ["gallery-radio-unselected", uncheckedRadio, "radio", "Unselected", false],
            ["gallery-radio-disabled", disabledRadio, "radio", "Disabled selected", false],
            ["gallery-radio-disabled-unselected", disabledUncheckedRadio, "radio", "Disabled unselected", false],
            ["gallery-switch-on", onSwitch, "switch", "On", false],
            ["gallery-switch-off", offSwitch, "switch", "Off", false],
            ["gallery-switch-disabled", disabledSwitch, "switch", "Disabled on", false],
            ["gallery-switch-disabled-off", disabledOffSwitch, "switch", "Disabled off", false],
            ["gallery-slider", slider, "slider", "Slider", false],
            ["gallery-slider-disabled", disabledSlider, "slider", "Disabled slider", false],
            ["gallery-selection", selectionBox, "combobox", "Selection", false],
            ["gallery-selection-disabled", disabledSelectionBox, "combobox", "Disabled selection", false],
            ["gallery-menu", actionMenuButton, "button", "Action menu", false],
            ["gallery-context-actions", contextActionsButton, "button", "Contextual Actions", false],
            ["gallery-dialog", dialogButton, "button", "Dialog", false],
            ["gallery-popover", popoverButton, "button", "Popover", false],
            ["gallery-tooltip", tooltipButton, "button", "Tooltip", false],
            ["gallery-keycap", keycapSample, "status", "Shortcut keycap", false],
            ["gallery-recorder", recorderSample, "status", "Shortcut recorder", false],
            ["gallery-tag", tagSample, "status", "Tag", false],
            ["gallery-section", sectionSample, "status", "Section header", false],
            ["gallery-status", statusSample, "status", "Status", false],
            ["gallery-icon-sample", iconSample, "status", "Monochrome icon", false],
            ["gallery-empty", emptySample, "status", "Empty state", false],
            ["gallery-loading", loadingSample, "status", "Loading state", false],
            ["gallery-choice-provider", choiceProviderButton, "button", "Provider choice", false],
            ["gallery-choice-source", choiceSourceButton, "button", "Source choice", false],
            ["gallery-choice-target", choiceTargetButton, "button", "Target choice", false],
            ["gallery-choice-long", choiceLongButton, "button", "Long choice catalog", false],
        ]
        for (let index = 0; index < semanticStates.count; ++index) {
            const loader = semanticStates.itemAt(index)
            entries.push(["gallery-state-" + loader.modelData.kind, loader, "status", loader.modelData.title, false])
        }
        const registered = ({})
        for (const entry of entries) {
            const control = entry[1] && entry[1].item !== undefined ? entry[1].item : entry[1]
            registered[entry[0]] = control
            if (typeof semanticDebug === "undefined") continue
            const button = ["button", "checkbox", "radio", "switch"].indexOf(entry[2]) >= 0
            const actions = button ? ["focus", "activate", "key"] : entry[2] === "slider" ? ["focus", "key"]
                : entry[2] === "combobox" ? ["focus", "select", "key"]
                : control.kind === "recorder" ? ["focus", "key"] : entry[2] === "status" ? []
                : control.readOnly ? ["focus", "select", "key"] : ["focus", "replace", "select", "key"]
            semanticDebug.registerControl(entry[0], control, entry[2], entry[3], actions,
                button ? function() { control.click() } : null, entry[4])
            semanticDebug.controls[entry[0]].inspect = function() {
                // Keep offscreen specimen details from crowding the bounded snapshot.
                if (!entry[0].startsWith("gallery-choice-") && control !== gallery.selectedControl) {
                    const y = gallery.visible ? control.mapToItem(gallery, 0, 0).y : 0
                    if (!gallery.visible || y + control.height <= 0 || y >= gallery.height)
                        return {focused: control.activeFocus}
                }
                return typeof control.inspect === "function" ? control.inspect() : gallery.inspect(control)
            }
            if (entry[0] === "gallery-markdown") {
                semanticDebug.controls[entry[0]].readValue = function() {
                    return gallery.visible ? control.text.slice(0, 2048) : ""
                }
                semanticDebug.controls[entry[0]].inspect = function() {
                    if (!gallery.visible) return {focused: control.activeFocus}
                    return {text: control.text.slice(0, 2048), text_length: control.length, focused: control.activeFocus,
                        selection_start: control.selectionStart, selection_end: control.selectionEnd,
                        cursor_position: control.cursorPosition, can_undo: control.canUndo,
                        can_redo: control.canRedo, preview: markdownEditor.item.preview,
                        last_link: gallery.markdownLink, link_bounds: gallery.markdownLinkBounds()}
                }
            }
            if (entry[0] === "gallery-markdown-preview") {
                semanticDebug.controls[entry[0]].actions = ["scroll"]
                semanticDebug.controls[entry[0]].scroll = function(value) {
                    if (value !== "top" && value !== "bottom") return false
                    control.contentY = value === "top" ? 0 : Math.max(0, control.contentHeight - control.height)
                    return true
                }
            }
            if (entry[0] === "gallery-translation-source") {
                semanticDebug.controls[entry[0]].inspect = function() {
                    return {text: control.text, focused: control.activeFocus,
                        selection_start: control.selectionStart, selection_end: control.selectionEnd,
                        cursor_position: control.cursorPosition, scroll_y: sourceScroll.contentItem.contentY}
                }
            }
            if (entry[0] === "gallery-settings-text") {
                semanticDebug.controls[entry[0]].inspect = function() {
                    return {
                        focused: control.activeFocus,
                        enabled: control.enabled,
                        value: control.text,
                        committed: gallery.settingsEditState.committedValue,
                        local: gallery.settingsEditState.localValue,
                        pending: gallery.settingsEditState.pending,
                        visible_error: gallery.settingsEditState.visibleError,
                        touched: gallery.settingsEditState.touched,
                        submitted: gallery.settingsEditState.submitted,
                        valid: gallery.settingsEditState.valid,
                        commits: gallery.settingsCommitCount
                    }
                }
            }
        }
        const focusOrder = entries.map(function(entry) {
            return entry[1] && entry[1].item !== undefined ? entry[1].item : entry[1]
        })
            .filter(function(control) { return control.enabled && (control.activeFocusOnTab || control.kind === "recorder") })
        focusOrder.push(controlPicker, rolePicker)
        for (let i = 0; i < focusOrder.length; ++i) {
            const control = focusOrder[i]
            control.KeyNavigation.priority = KeyNavigation.BeforeItem
            control.KeyNavigation.tab = focusOrder[(i + 1) % focusOrder.length]
            control.KeyNavigation.backtab = focusOrder[(i + focusOrder.length - 1) % focusOrder.length]
        }
        controls = registered
        if (typeof semanticDebug === "undefined") return
        semanticDebug.registerControl("gallery-scroll", gallery, "scroll", "Gallery specimens", ["scroll"], null, false)
        const bar = gallery.ScrollBar.vertical
        semanticDebug.registerControl("gallery-scrollbar", bar, "scrollbar", "Gallery scrollbar", [], null, false)
        semanticDebug.controls["gallery-scrollbar"].inspect = function() {
            return {position: bar.position, size: bar.size, hovered: bar.hovered, pressed: bar.pressed}
        }
        semanticDebug.controls["gallery-scroll"].scroll = function(id) {
            if (id === "gallery-inspection") { gallery.reveal(inspection); return true }
            if (!Object.prototype.hasOwnProperty.call(gallery.controls, id)) return false
            gallery.reveal(gallery.controls[id])
            return true
        }
        semanticDebug.registerControl("gallery-inspection", inspection, "status", "Control inspection", [], null, false)
        for (const pair of [["gallery-control", controlPicker], ["gallery-role", rolePicker]]) {
            const picker = pair[1]
            semanticDebug.registerControl(pair[0], picker, "combobox", pair[0], ["focus", "select"], null, false)
            semanticDebug.controls[pair[0]].select = function(value) {
                const index = picker.model.indexOf(value)
                if (index < 0) return false
                picker.currentIndex = index
                picker.activated(index)
                return true
            }
        }
    }
    Instantiator {
        model: Object.keys(gallery.controls)
        delegate: Connections {
            target: gallery.controls[modelData]
            function onActiveFocusChanged() {
                if (!target.activeFocus) return
                gallery.selectedID = modelData
                gallery.reveal(target)
            }
        }
    }
}
