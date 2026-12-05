package imageio

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"runtime"
	"syscall"

	qt "github.com/mappu/miqt/qt6"

	"runix/internal/media"
)

var (
	ErrInvalidImage = errors.New("image must be a valid static PNG or JPEG within size limits")
	ErrCancelled    = errors.New("image operation canceled")
	decodeSlots     = make(chan struct{}, media.MaxDecodeConcurrency)
)

func init() {
	qt.QImageReader_SetAllocationLimit(int(media.MaxDecodedBytes / (1 << 20)))
}

func jpegHasMultiplePictures(encoded []byte) bool {
	for offset, inScan := 2, false; offset < len(encoded); {
		var marker byte
		if inScan {
			for offset < len(encoded) && encoded[offset] != 0xff {
				offset++
			}
			for offset < len(encoded) && encoded[offset] == 0xff {
				offset++
			}
			if offset >= len(encoded) {
				return false
			}
			marker = encoded[offset]
			offset++
			if marker == 0 || marker >= 0xd0 && marker <= 0xd7 {
				continue
			}
			inScan = false
		} else {
			if encoded[offset] != 0xff {
				return false
			}
			for offset < len(encoded) && encoded[offset] == 0xff {
				offset++
			}
			if offset >= len(encoded) {
				return false
			}
			marker = encoded[offset]
			offset++
		}
		if marker == 0xd9 {
			return bytes.Contains(encoded[offset:], []byte{0xff, 0xd8})
		}
		if marker == 0xd8 {
			return true
		}
		if marker >= 0xd0 && marker <= 0xd7 {
			continue
		}
		if offset+2 > len(encoded) {
			return false
		}
		length := int(binary.BigEndian.Uint16(encoded[offset : offset+2]))
		if length < 2 || offset+length > len(encoded) {
			return false
		}
		if marker == 0xe2 && bytes.HasPrefix(encoded[offset+2:offset+length], []byte("MPF\x00")) {
			return true
		}
		offset += length
		if marker == 0xda {
			inScan = true
		}
	}
	return false
}

func validateContainer(encoded []byte, format string) error {
	if format == "jpeg" || format == "jpg" {
		if len(encoded) < 4 || !bytes.Contains(encoded, []byte{0xff, 0xd9}) || jpegHasMultiplePictures(encoded) {
			return ErrInvalidImage
		}
		return nil
	}
	if len(encoded) < 20 || string(encoded[:8]) != "\x89PNG\r\n\x1a\n" {
		return ErrInvalidImage
	}
	for offset := int64(8); offset+12 <= int64(len(encoded)); {
		length := int64(binary.BigEndian.Uint32(encoded[offset : offset+4]))
		end := offset + 12 + length
		if end > int64(len(encoded)) {
			return ErrInvalidImage
		}
		kind := string(encoded[offset+4 : offset+8])
		if kind == "acTL" {
			return ErrInvalidImage
		}
		if kind == "IEND" {
			if length != 0 || end != int64(len(encoded)) {
				return ErrInvalidImage
			}
			return nil
		}
		offset = end
	}
	return ErrInvalidImage
}

func acquire(ctx context.Context) error {
	select {
	case decodeSlots <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ErrCancelled
	}
}

func release() { <-decodeSlots }

func validateDimensions(width, height int) error {
	if width <= 0 || height <= 0 || width > media.MaxPixels/height {
		return ErrInvalidImage
	}
	return nil
}

// Decode returns a caller-owned image with display orientation applied.
func Decode(ctx context.Context, encoded []byte) (*qt.QImage, error) {
	image, _, _, err := decode(ctx, encoded, 0)
	return image, err
}

// DecodePreview decodes to a cache-bounded width and returns natural display dimensions,
// including any EXIF orientation applied to the returned image.
func DecodePreview(ctx context.Context, encoded []byte, maxWidth int) (*qt.QImage, int, int, error) {
	if maxWidth <= 0 {
		return nil, 0, 0, ErrInvalidImage
	}
	return decode(ctx, encoded, maxWidth)
}

func decode(ctx context.Context, encoded []byte, maxWidth int) (*qt.QImage, int, int, error) {
	if len(encoded) == 0 || len(encoded) > media.MaxEncodedBytes {
		return nil, 0, 0, ErrInvalidImage
	}
	if err := acquire(ctx); err != nil {
		return nil, 0, 0, err
	}
	defer release()
	if ctx.Err() != nil {
		return nil, 0, 0, ErrCancelled
	}
	return decodeReader(ctx, encoded, maxWidth)
}

func estimateBytesPerPixel(encoded []byte, format string) (int64, error) {
	bytesPerPixel := int64(4)
	if format != "png" {
		return bytesPerPixel, nil
	}
	if len(encoded) < 26 {
		return 0, ErrInvalidImage
	}
	depth, colorType := encoded[24], encoded[25]
	if depth != 16 {
		if depth != 1 && depth != 2 && depth != 4 && depth != 8 {
			return 0, ErrInvalidImage
		}
		return bytesPerPixel, nil
	}
	switch colorType {
	case 0:
		return 2, nil
	case 2, 6:
		return 8, nil
	case 4:
		return 4, nil
	default:
		return 0, ErrInvalidImage
	}
}

func validateDecodeEstimate(encoded []byte, format string, width, height int, budget int64) error {
	bytesPerPixel, err := estimateBytesPerPixel(encoded, format)
	if err != nil {
		return err
	}
	if int64(width)*int64(height) > budget/bytesPerPixel {
		return ErrInvalidImage
	}
	return nil
}

func fitPreviewSize(width, height, maxWidth int, maxPixels int64) (int, int) {
	targetWidth := width
	if maxWidth > 0 && targetWidth > maxWidth {
		targetWidth = maxWidth
	}
	targetHeight := int(int64(height) * int64(targetWidth) / int64(width))
	if targetHeight < 1 {
		targetHeight = 1
	}
	if int64(targetWidth)*int64(targetHeight) > maxPixels {
		targetWidth = int(math.Sqrt(float64(maxPixels) * float64(width) / float64(height)))
		if targetWidth < 1 {
			targetWidth = 1
		}
		if targetWidth > width {
			targetWidth = width
		}
		if maxWidth > 0 && targetWidth > maxWidth {
			targetWidth = maxWidth
		}
		if int64(targetWidth) > maxPixels {
			targetWidth = int(maxPixels)
		}
		targetHeight = int(int64(height) * int64(targetWidth) / int64(width))
		if targetHeight < 1 {
			targetHeight = 1
		}
		if int64(targetWidth)*int64(targetHeight) > maxPixels {
			targetHeight = int(maxPixels / int64(targetWidth))
		}
	}
	return targetWidth, targetHeight
}

func decodeReader(ctx context.Context, encoded []byte, maxWidth int) (*qt.QImage, int, int, error) {
	fail := func(err error) (*qt.QImage, int, int, error) { return nil, 0, 0, err }
	buffer := qt.NewQBuffer()
	defer buffer.Delete()
	buffer.SetData(encoded)
	if !buffer.Open(qt.QIODeviceBase__ReadOnly) {
		return fail(ErrInvalidImage)
	}
	reader := qt.NewQImageReader2(buffer.QIODevice)
	defer reader.Delete()
	reader.SetAutoDetectImageFormat(true)
	reader.SetDecideFormatFromContent(true)
	reader.SetAutoTransform(false)
	if !reader.CanRead() {
		return fail(ErrInvalidImage)
	}
	format := string(reader.Format())
	if format != "png" && format != "jpeg" && format != "jpg" {
		return fail(ErrInvalidImage)
	}
	size := reader.Size()
	if size == nil {
		return fail(ErrInvalidImage)
	}
	width, height := size.Width(), size.Height()
	runtime.SetFinalizer(size, nil)
	size.Delete()
	if err := validateDimensions(width, height); err != nil {
		return fail(err)
	}
	if err := validateContainer(encoded, format); err != nil {
		return fail(err)
	}
	if reader.ImageCount() > 1 {
		return fail(ErrInvalidImage)
	}
	if ctx.Err() != nil {
		return fail(ErrCancelled)
	}
	transformation := reader.Transformation()
	rotated := transformation >= qt.QImageIOHandler__TransformationRotate90
	orientedWidth, orientedHeight := width, height
	if rotated {
		orientedWidth, orientedHeight = height, width
	}
	displayWidth, displayHeight := width, height
	if maxWidth > 0 {
		displayWidth, displayHeight = orientedWidth, orientedHeight
	}
	budget := int64(media.MaxDecodedBytes)
	if maxWidth > 0 {
		budget = media.MaxCacheBytes / 2
	} else if transformation != qt.QImageIOHandler__TransformationNone {
		budget /= 2
	}
	bytesPerPixel, err := estimateBytesPerPixel(encoded, format)
	if err != nil {
		return fail(err)
	}
	maxPixels := budget / bytesPerPixel
	targetWidth, targetHeight := fitPreviewSize(orientedWidth, orientedHeight, maxWidth, maxPixels)
	storageWidth, storageHeight := targetWidth, targetHeight
	if rotated {
		storageWidth, storageHeight = targetHeight, targetWidth
	}
	if err := validateDecodeEstimate(encoded, format, storageWidth, storageHeight, budget); err != nil {
		return fail(err)
	}
	scaled := targetWidth != orientedWidth || targetHeight != orientedHeight
	if scaled {
		image, err := decodePreviewNative(encoded, storageWidth, storageHeight, format, int(transformation))
		if err != nil {
			return fail(err)
		}
		runtime.SetFinalizer(image, nil)
		if image.Width() != targetWidth || image.Height() != targetHeight || image.BytesPerLine() <= 0 ||
			image.SizeInBytes() < 0 || image.SizeInBytes() > budget ||
			image.BytesPerLine()*int64(image.Height()) > budget {
			image.Delete()
			return fail(ErrInvalidImage)
		}
		if ctx.Err() != nil {
			image.Delete()
			return fail(ErrCancelled)
		}
		return image, displayWidth, displayHeight, nil
	}
	reader.SetAutoTransform(true)
	image := reader.Read()
	if image == nil {
		return fail(ErrInvalidImage)
	}
	runtime.SetFinalizer(image, nil)
	if image.Width() != targetWidth || image.Height() != targetHeight || image.BytesPerLine() <= 0 ||
		image.SizeInBytes() < 0 || image.SizeInBytes() > budget ||
		image.BytesPerLine()*int64(image.Height()) > budget {
		image.Delete()
		return fail(ErrInvalidImage)
	}
	if ctx.Err() != nil {
		image.Delete()
		return fail(ErrCancelled)
	}
	return image, displayWidth, displayHeight, nil
}

func Prepare(ctx context.Context, encoded []byte) (media.Prepared, error) {
	image, width, height, err := decode(ctx, encoded, 0)
	if err != nil {
		return media.Prepared{}, err
	}
	defer image.Delete()
	format := "jpeg"
	if len(encoded) >= 8 && string(encoded[:8]) == "\x89PNG\r\n\x1a\n" {
		format = "png"
	}
	return media.Prepare(encoded, format, width, height)
}

func PrepareFile(ctx context.Context, path string) (media.Prepared, error) {
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return media.Prepared{}, fmt.Errorf("open image: %w", err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return media.Prepared{}, fmt.Errorf("stat image: %w", err)
	}
	if !info.Mode().IsRegular() {
		return media.Prepared{}, ErrInvalidImage
	}
	if info.Size() < 0 || info.Size() > media.MaxEncodedBytes {
		return media.Prepared{}, ErrInvalidImage
	}
	encoded, err := io.ReadAll(io.LimitReader(file, media.MaxEncodedBytes+1))
	if err != nil {
		return media.Prepared{}, fmt.Errorf("read image: %w", err)
	}
	if len(encoded) > media.MaxEncodedBytes {
		return media.Prepared{}, ErrInvalidImage
	}
	return Prepare(ctx, encoded)
}

func EncodeBitmap(ctx context.Context, image *qt.QImage) ([]byte, error) {
	if image == nil {
		return nil, ErrInvalidImage
	}
	width, height := image.Width(), image.Height()
	if err := validateDimensions(width, height); err != nil {
		return nil, err
	}
	stride := image.BytesPerLine()
	storageBytes := image.SizeInBytes()
	if stride <= 0 || storageBytes < 0 || storageBytes > media.MaxDecodedBytes ||
		stride > media.MaxDecodedBytes/int64(height) {
		return nil, ErrInvalidImage
	}
	if err := acquire(ctx); err != nil {
		return nil, err
	}
	defer release()
	if ctx.Err() != nil {
		return nil, ErrCancelled
	}
	encoded, err := encodePNGBounded(image)
	if err != nil {
		return nil, err
	}
	if len(encoded) == 0 || len(encoded) > media.MaxEncodedBytes {
		return nil, ErrInvalidImage
	}
	return encoded, nil
}
