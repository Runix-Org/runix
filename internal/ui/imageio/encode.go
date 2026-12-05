package imageio

/*
#cgo CXXFLAGS: -std=c++17
#cgo pkg-config: Qt6Core Qt6Gui libpng libjpeg
#include <stdlib.h>
int imageio_encode_png(void *image, unsigned char **output, int *length);
void *imageio_decode_preview(const unsigned char *data, int length, int width, int height,
                            int format, int transformation);
*/
import "C"

import (
	"unsafe"

	qt "github.com/mappu/miqt/qt6"
)

func decodePreviewNative(encoded []byte, width, height int, format string, transformation int) (*qt.QImage, error) {
	formatCode := C.int(0)
	if format == "jpeg" || format == "jpg" {
		formatCode = 1
	}
	imagePointer := C.imageio_decode_preview(
		(*C.uchar)(unsafe.Pointer(unsafe.SliceData(encoded))), C.int(len(encoded)),
		C.int(width), C.int(height), formatCode, C.int(transformation),
	)
	if imagePointer == nil {
		return nil, ErrInvalidImage
	}
	return qt.UnsafeNewQImage(imagePointer), nil
}

func encodePNGBounded(image *qt.QImage) ([]byte, error) {
	var output *C.uchar
	var length C.int
	if C.imageio_encode_png(image.UnsafePointer(), &output, &length) == 0 {
		return nil, ErrInvalidImage
	}
	defer C.free(unsafe.Pointer(output))
	return C.GoBytes(unsafe.Pointer(output), length), nil
}
