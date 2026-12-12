package markdown

/*
#cgo pkg-config: Qt6Quick Qt6Gui Qt6Qml
#include <stdlib.h>
#include "resources.h"
*/
import "C"

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"html"
	"strings"
	"unsafe"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/qml"
	semantic "runix/internal/markdown"
	"runix/internal/media"
)

func registeredResourceBytes(engine *qml.QQmlApplicationEngine) int64 {
	if engine == nil {
		return 0
	}
	return int64(C.runix_markdown_resources_bytes(engine.QQmlEngine.UnsafePointer()))
}

func installResources(engine *qml.QQmlApplicationEngine) error {
	if engine == nil || C.runix_markdown_resources_install(engine.QQmlEngine.UnsafePointer()) == 0 {
		return fmt.Errorf("could not install the Markdown image provider")
	}
	return nil
}

// RegisterAttachment admits a preloaded, decoded image for one document owner.
// Call on the GUI thread with a living engine. Decode and authorize outside the
// provider first; no bytes, file paths or global media IDs enter this adapter.
// Qt shares immutable pixels and owns the provider until engine destruction.
// Admission is bounded to 256 images, 32 million natural pixels per image and
// 64 MiB of registered decoded storage per engine.
func RegisterAttachment(engine *qml.QQmlApplicationEngine, ownerID, attachmentURI string, image *qt.QImage) error {
	if image == nil {
		return fmt.Errorf("provide a document owner, attachment URI and decoded image")
	}
	return registerAttachment(engine, ownerID, attachmentURI, image, image.Width(), image.Height())
}

func registerAttachment(engine *qml.QQmlApplicationEngine, ownerID, attachmentURI string,
	image *qt.QImage, naturalWidth, naturalHeight int,
) error {
	if engine == nil || image == nil || ownerID == "" || strings.ContainsRune(ownerID, 0) ||
		!semantic.AttachmentURI(attachmentURI) {
		return fmt.Errorf("provide a document owner, attachment URI and decoded image")
	}
	if manager := managerFor(engine); manager != nil && manager.resolver != nil &&
		registeredResourceBytes(engine)+manager.reservedBytes+image.SizeInBytes() > media.MaxCacheBytes {
		return fmt.Errorf("preview image storage for Markdown is full")
	}
	owner := C.CString(ownerID)
	defer C.free(unsafe.Pointer(owner))
	attachment := C.CString(attachmentURI)
	defer C.free(unsafe.Pointer(attachment))
	token := C.CString(rand.Text())
	defer C.free(unsafe.Pointer(token))
	status := C.runix_markdown_resource_put(
		engine.QQmlEngine.UnsafePointer(), owner, attachment, token, image.UnsafePointer(),
		C.int(naturalWidth), C.int(naturalHeight),
	)
	switch status {
	case 0:
		return nil
	case 2:
		return fmt.Errorf("image exceeds the Markdown preview pixel or memory limit")
	case 3:
		return fmt.Errorf("preview image storage for Markdown is full")
	default:
		return fmt.Errorf("image provider for Markdown is unavailable")
	}
}

// ClearAttachments releases this owner's registrations, not another document's
// images. Call after its previews stop using the scope, before engine teardown.
func ClearAttachments(engine *qml.QQmlApplicationEngine, ownerID string) {
	if engine == nil || ownerID == "" || strings.ContainsRune(ownerID, 0) {
		return
	}
	if manager := managerFor(engine); manager != nil {
		manager.clearOwnerState(ownerID)
	}
	owner := C.CString(ownerID)
	defer C.free(unsafe.Pointer(owner))
	C.runix_markdown_resources_clear(engine.QQmlEngine.UnsafePointer(), owner)
}

func renderPreview(raw string, engine *qml.QQmlApplicationEngine) string {
	const unavailable = "<p>Markdown preview is unavailable.</p>"
	if len(raw) > 6*semantic.MaxInputBytes+4096 {
		return unavailable
	}
	var request struct {
		Text       string `json:"text"`
		Owner      string `json:"owner"`
		View       string `json:"view"`
		Visible    bool   `json:"visible"`
		Width      int    `json:"width"`
		Foreground string `json:"foreground"`
		Accent     string `json:"accent"`
		Secondary  string `json:"secondary"`
	}
	if json.Unmarshal([]byte(raw), &request) != nil {
		return unavailable
	}
	if request.View != "" {
		if manager := managerFor(engine); manager != nil {
			manager.update(request.View, request.Owner, request.Text, request.Visible)
		}
		if !request.Visible {
			return ""
		}
	}
	renderCode := func(language, source string) string {
		if len(source) > 256*1024 || len(language) > 64 || strings.ContainsRune(source, 0) ||
			strings.ContainsRune(language, 0) {
			return html.EscapeString(source)
		}
		return HighlightCode(language, source, request.Foreground, request.Accent, request.Secondary)
	}
	if request.Owner == "" || strings.ContainsRune(request.Owner, 0) {
		return semantic.AnalyzeWithCodeRenderer(request.Text, renderCode).HTML
	}
	owner := C.CString(request.Owner)
	defer C.free(unsafe.Pointer(owner))
	var cache map[string]semantic.Resource
	return semantic.AnalyzeWithResourcesAndCode(request.Text, request.Owner, min(request.Width, 32768),
		func(_, uri string) (semantic.Resource, bool) {
			if result, exists := cache[uri]; exists {
				return result, result.Token != ""
			}
			if manager := managerFor(engine); manager != nil {
				manager.schedule(request.View, request.Owner, uri, min(request.Width, 32768))
			}
			attachment := C.CString(uri)
			result := C.runix_markdown_resource_find(engine.QQmlEngine.UnsafePointer(), owner, attachment)
			C.free(unsafe.Pointer(attachment))
			resource := semantic.Resource{
				Token: C.GoString(&result.token[0]), Width: int(result.width), Height: int(result.height),
			}
			if cache == nil {
				cache = make(map[string]semantic.Resource)
			}
			cache[uri] = resource
			return resource, resource.Token != ""
		}, renderCode).HTML
}
