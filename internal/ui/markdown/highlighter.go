package markdown

/*
#cgo CXXFLAGS: -std=c++17 -I/usr/include/KF6/KSyntaxHighlighting
#cgo pkg-config: Qt6Quick Qt6Gui
#cgo LDFLAGS: -lKF6SyntaxHighlighting -lstdc++
#include <stdlib.h>
extern char *runix_markdown_highlight_code(const char *language, const char *code,
    const char *foreground, const char *accent, const char *secondary);
extern void runix_markdown_free(char *value);
extern int runix_markdown_attach(void *source);
extern int runix_markdown_attach_variant(void *value);
extern int runix_markdown_format_flags_variant(void *value, int position);
extern int runix_markdown_edit_variant(void *value, int *innerStart, int *innerEnd, int *backward);
*/
import "C"

import (
	"fmt"
	"html"
	"runtime"
	"unsafe"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/qml"
	semanticMarkdown "runix/internal/markdown"
)

const (
	sourceRole             = int(qt.UserRole) + 1
	markdownRole           = sourceRole + 1
	htmlRole               = sourceRole + 2
	linkRole               = sourceRole + 3
	validLinkRole          = sourceRole + 4
	editRole               = sourceRole + 5
	selectionStartRole     = sourceRole + 6
	selectionEndRole       = sourceRole + 7
	selectionBackwardRole  = sourceRole + 8
	attachmentRevisionRole = sourceRole + 9
)

type renderState struct {
	html              string
	validLink         bool
	selectionStart    int
	selectionEnd      int
	selectionBackward bool
	revision          int
}

// Install exposes an engine-owned model used to attach native highlighters and
// provide bounded semantic preview output.
func Install(engine *qml.QQmlApplicationEngine) error {
	if engine == nil {
		return fmt.Errorf("markdown engine is nil")
	}
	if err := installResources(engine); err != nil {
		return err
	}
	model := qt.NewQStandardItemModel2(1, 1)
	runtime.SetFinalizer(model, nil)
	model.SetParent(engine.QObject)
	model.SetItemRoleNames(map[int][]byte{
		sourceRole: []byte("sourceEditor"), markdownRole: []byte("markdown"), htmlRole: []byte("renderedHTML"),
		linkRole: []byte("link"), validLinkRole: []byte("validLink"), editRole: []byte("edit"),
		selectionStartRole: []byte("selectionStart"), selectionEndRole: []byte("selectionEnd"),
		selectionBackwardRole: []byte("selectionBackward"), attachmentRevisionRole: []byte("attachmentRevision"),
	})
	item := qt.NewQStandardItem()
	runtime.SetFinalizer(item, nil)
	model.SetItem2(0, item)
	state := &renderState{}
	model.OnData(func(super func(index *qt.QModelIndex, role int) *qt.QVariant,
		index *qt.QModelIndex, role int,
	) *qt.QVariant {
		if !index.IsValid() || index.Row() != 0 {
			return super(index, role)
		}
		if role == htmlRole {
			return qt.NewQVariant14(state.html)
		}
		if role == validLinkRole {
			return qt.NewQVariant8(state.validLink)
		}
		if role == selectionStartRole {
			return qt.NewQVariant4(state.selectionStart)
		}
		if role == selectionEndRole {
			return qt.NewQVariant4(state.selectionEnd)
		}
		if role == selectionBackwardRole {
			return qt.NewQVariant8(state.selectionBackward)
		}
		if role == attachmentRevisionRole {
			return qt.NewQVariant4(state.revision)
		}
		return super(index, role)
	})
	model.OnSetData(func(super func(index *qt.QModelIndex, value *qt.QVariant, role int) bool,
		index *qt.QModelIndex, value *qt.QVariant, role int,
	) bool {
		if value == nil || !index.IsValid() || index.Row() != 0 {
			return false
		}
		switch role {
		case sourceRole:
			C.runix_markdown_attach_variant(value.UnsafePointer())
		case markdownRole:
			state.html = renderPreview(value.ToString(), engine)
		case linkRole:
			state.validLink = semanticMarkdown.ValidateLink(value.ToString()) == nil
		case editRole:
			var start, end, backward C.int
			if C.runix_markdown_edit_variant(value.UnsafePointer(), &start, &end, &backward) == 0 {
				return false
			}
			state.selectionStart = int(start)
			state.selectionEnd = int(end)
			state.selectionBackward = backward != 0
		default:
			return false
		}
		changed := model.Index(0, 0, qt.NewQModelIndex())
		runtime.SetFinalizer(changed, nil)
		defer changed.Delete()
		model.DataChanged(changed, changed)
		return super(index, value, role)
	})
	installAttachmentManager(engine, func() {
		state.revision++
		changed := model.Index(0, 0, qt.NewQModelIndex())
		runtime.SetFinalizer(changed, nil)
		defer changed.Delete()
		model.DataChanged2(changed, changed, []int{attachmentRevisionRole})
	})
	engine.RootContext().SetContextProperty("runixMarkdownBridge", model.QObject)
	return nil
}

// Attach binds a native highlighter to a QML TextArea's QQuickTextDocument.
// Qt owns the highlighter as a child of its QTextDocument. Call on the GUI
// thread after the TextArea is complete.
func Attach(sourceEditor *qt.QObject) error {
	if sourceEditor == nil {
		return fmt.Errorf("markdown source editor is nil")
	}
	if C.runix_markdown_attach(sourceEditor.UnsafePointer()) == 0 {
		return fmt.Errorf("markdown source editor has no QQuickTextDocument")
	}
	return nil
}

func attachVariant(value *qt.QVariant) error {
	if value == nil || C.runix_markdown_attach_variant(value.UnsafePointer()) == 0 {
		return fmt.Errorf("markdown source editor has no QQuickTextDocument")
	}
	return nil
}

// HighlightCode returns escaped HTML with syntax styling from the system's
// KSyntaxHighlighting definitions. Unknown languages return escaped plain code.
// The result is a fragment; callers should place it inside a preformatted block.
func HighlightCode(language, code, foreground, accent, secondary string) string {
	cLanguage := C.CString(language)
	defer C.free(unsafe.Pointer(cLanguage))
	cCode := C.CString(code)
	defer C.free(unsafe.Pointer(cCode))
	cForeground := C.CString(foreground)
	defer C.free(unsafe.Pointer(cForeground))
	cAccent := C.CString(accent)
	defer C.free(unsafe.Pointer(cAccent))
	cSecondary := C.CString(secondary)
	defer C.free(unsafe.Pointer(cSecondary))

	result := C.runix_markdown_highlight_code(
		cLanguage, cCode, cForeground, cAccent, cSecondary,
	)
	if result == nil {
		return html.EscapeString(code)
	}
	defer C.runix_markdown_free(result)
	return C.GoString(result)
}

func formatFlagsVariant(value *qt.QVariant, position int) int {
	if value == nil {
		return 0
	}
	return int(C.runix_markdown_format_flags_variant(value.UnsafePointer(), C.int(position)))
}
