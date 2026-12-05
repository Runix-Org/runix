package notesview

/*
#cgo CXXFLAGS: -std=c++17
#cgo pkg-config: Qt6Gui Qt6Widgets
#cgo LDFLAGS: -lstdc++
#include <stdlib.h>
extern int runix_notes_clipboard_image(char **bytes, int *length, void **bitmap);
*/
import "C"

import (
	"errors"
	"runtime"
	"unsafe"

	qt "github.com/mappu/miqt/qt6"
)

type clipboardImage struct {
	encoded  []byte
	bitmap   *qt.QImage
	files    []string
	rejected []string
}

// readClipboardImage reads only the current clipboard, on an explicit GUI-thread paste.
func readClipboardImage(explicit bool) (clipboardImage, bool, error) {
	var bytes *C.char
	var length C.int
	var bitmap unsafe.Pointer
	status := C.runix_notes_clipboard_image(&bytes, &length, &bitmap)
	switch status {
	case 1:
		defer C.free(unsafe.Pointer(bytes))
		return clipboardImage{encoded: C.GoBytes(unsafe.Pointer(bytes), length)}, true, nil
	case 2:
		image := qt.UnsafeNewQImage(bitmap)
		runtime.SetFinalizer(image, nil)
		return clipboardImage{bitmap: image}, true, nil
	case -1:
		return clipboardImage{}, true, errors.New(
			"the clipboard image is empty or exceeds 10 MiB, 32 MP or 128 MiB decoded")
	case -2:
		return clipboardImage{}, true, errors.New("use a static PNG or JPEG image")
	}
	if !explicit {
		return clipboardImage{}, false, nil
	}
	mime := qt.QGuiApplication_Clipboard().MimeData()
	if mime != nil && mime.HasUrls() {
		var input clipboardImage
		urls := mime.Urls()
		if len(urls) > 64 {
			return clipboardImage{}, true, errors.New("paste at most 64 local files at once")
		}
		for _, url := range urls {
			if !url.IsLocalFile() {
				input.rejected = append(input.rejected, "Remote URL: only local PNG or JPEG files can be added")
				continue
			}
			input.files = append(input.files, url.ToLocalFile())
		}
		if len(input.files) > 0 || len(input.rejected) > 0 {
			return input, true, nil
		}
	}
	return clipboardImage{}, true, errors.New("copy a PNG or JPEG image, then use Paste Image")
}
