package imageio

import (
	"bytes"
	"compress/zlib"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"unsafe"

	qt "github.com/mappu/miqt/qt6"
	"github.com/stretchr/testify/suite"

	"runix/internal/media"
)

type imageIOSuite struct{ suite.Suite }

func TestImageIOSuite(t *testing.T) { suite.Run(t, new(imageIOSuite)) }

func pngChunk(kind string, data []byte) []byte {
	length := len(data)
	if length > media.MaxEncodedBytes {
		panic("PNG test chunk is too large")
	}
	chunk := make([]byte, 12+len(data))
	binary.BigEndian.PutUint32(chunk[:4], uint32(length))
	copy(chunk[4:8], kind)
	copy(chunk[8:], data)
	binary.BigEndian.PutUint32(chunk[8+len(data):], crc32.ChecksumIEEE(chunk[4:8+len(data)]))
	return chunk
}

func makeAnimatedPNG(encoded []byte) []byte {
	var ihdr, frameData []byte
	for offset := 8; offset+12 <= len(encoded); {
		length := int(binary.BigEndian.Uint32(encoded[offset : offset+4]))
		end := offset + 12 + length
		if end > len(encoded) {
			return nil
		}
		kind := string(encoded[offset+4 : offset+8])
		data := encoded[offset+8 : offset+8+length]
		if kind == "IHDR" {
			ihdr = append([]byte(nil), data...)
		}
		if kind == "IDAT" {
			frameData = append([]byte(nil), data...)
		}
		if kind == "IEND" {
			break
		}
		offset = end
	}
	if ihdr == nil || frameData == nil {
		return nil
	}
	frameControl := func(sequence uint32) []byte {
		data := make([]byte, 26)
		binary.BigEndian.PutUint32(data[:4], sequence)
		copy(data[4:12], ihdr[:8])
		binary.BigEndian.PutUint32(data[20:24], 1)
		binary.BigEndian.PutUint16(data[24:26], 10)
		return pngChunk("fcTL", data)
	}
	control := make([]byte, 8)
	binary.BigEndian.PutUint32(control[:4], 2)
	result := append([]byte(nil), encoded[:8]...)
	result = append(result, pngChunk("IHDR", ihdr)...)
	result = append(result, pngChunk("acTL", control)...)
	result = append(result, frameControl(0)...)
	result = append(result, pngChunk("IDAT", frameData)...)
	result = append(result, frameControl(1)...)
	frame := make([]byte, 4+len(frameData))
	binary.BigEndian.PutUint32(frame[:4], 2)
	copy(frame[4:], frameData)
	result = append(result, pngChunk("fdAT", frame)...)
	result = append(result, pngChunk("IEND", nil)...)
	return result
}

func makeSolidPNG(width, height int) []byte {
	if width <= 0 || height <= 0 || width > media.MaxPixels || height > media.MaxPixels {
		return nil
	}
	var compressed bytes.Buffer
	writer := zlib.NewWriter(&compressed)
	row := make([]byte, width*4+1)
	for i := 1; i < len(row); i += 4 {
		row[i+3] = 0xff
	}
	for y := 0; y < height; y++ {
		if _, err := writer.Write(row); err != nil {
			return nil
		}
	}
	if err := writer.Close(); err != nil {
		return nil
	}
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[:4], uint32(width))
	binary.BigEndian.PutUint32(ihdr[4:8], uint32(height))
	ihdr[8], ihdr[9] = 8, 6
	result := append([]byte(nil), []byte("\x89PNG\r\n\x1a\n")...)
	result = append(result, pngChunk("IHDR", ihdr)...)
	result = append(result, pngChunk("IDAT", compressed.Bytes())...)
	result = append(result, pngChunk("IEND", nil)...)
	return result
}

func (s *imageIOSuite) TestDimensionLimits() {
	s.Require().NoError(validateDimensions(4000, 8000))
	s.ErrorIs(validateDimensions(0, 1), ErrInvalidImage)
	s.ErrorIs(validateDimensions(media.MaxPixels+1, 1), ErrInvalidImage)
	s.ErrorIs(validateDimensions(int(^uint(0)>>1), 2), ErrInvalidImage)
}

func (s *imageIOSuite) TestFitPreviewSizeForTallNarrowSource() {
	width, height := fitPreviewSize(1, media.MaxPixels, 1024, media.MaxCacheBytes/8)
	s.Equal(1, width)
	s.LessOrEqual(int64(width)*int64(height), int64(media.MaxCacheBytes/8))
}

func (s *imageIOSuite) TestPreviewScalesNearPixelLimitSource() {
	encoded := makeSolidPNG(8000, 4000)
	s.Require().NotEmpty(encoded)
	preview, width, height, err := DecodePreview(context.Background(), encoded, 1024)
	s.Require().NoError(err)
	defer preview.Delete()
	s.Equal(8000, width)
	s.Equal(4000, height)
	s.Equal(1024, preview.Width())
	s.Equal(512, preview.Height())
	s.LessOrEqual(preview.BytesPerLine()*int64(preview.Height()), int64(media.MaxCacheBytes/2))
}

func (s *imageIOSuite) TestScaledPreviewRejectsCorruptPNG() {
	encoded := makeSolidPNG(64, 32)
	s.Require().NotEmpty(encoded)
	corrupted := append([]byte(nil), encoded...)
	for offset := 8; offset+12 <= len(corrupted); {
		length := int(binary.BigEndian.Uint32(corrupted[offset : offset+4]))
		if string(corrupted[offset+4:offset+8]) == "IDAT" && length > 0 {
			corrupted[offset+8+length/2] ^= 0xff
			break
		}
		offset += 12 + length
	}
	_, err := decodePreviewNative(corrupted, 32, 16, "png", 0)
	s.ErrorIs(err, ErrInvalidImage)
	_, _, _, err = DecodePreview(context.Background(), corrupted, 32)
	s.ErrorIs(err, ErrInvalidImage)
}

func (s *imageIOSuite) TestScaledPreviewRejectsTruncatedJPEG() {
	var encoded bytes.Buffer
	s.Require().NoError(jpeg.Encode(&encoded, image.NewRGBA(image.Rect(0, 0, 64, 32)), nil))
	data := encoded.Bytes()
	sos := bytes.Index(data, []byte{0xff, 0xda})
	s.Require().GreaterOrEqual(sos, 0)
	segmentLength := int(binary.BigEndian.Uint16(data[sos+2 : sos+4]))
	entropyStart := sos + 2 + segmentLength
	s.Require().Less(entropyStart+4, len(data))
	truncated := append([]byte(nil), data[:entropyStart+4]...)
	truncated = append(truncated, 0xff, 0xd9)
	_, err := decodePreviewNative(truncated, 32, 16, "jpeg", 0)
	s.ErrorIs(err, ErrInvalidImage)
	_, _, _, err = DecodePreview(context.Background(), truncated, 32)
	s.ErrorIs(err, ErrInvalidImage)
}

func (s *imageIOSuite) TestScaledCMYKJPEGPreview() {
	encoded, err := base64.StdEncoding.DecodeString(
		"/9j/7gAOQWRvYmUAZAAAAAAA/9sAQwABAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEB" +
			"AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEB/8AAFAgAAgAEBEMRAE0RAFkRAEsRAP/EAB8AAAEFAQEB" +
			"AQEBAAAAAAAAAAABAgMEBQYHCAkKC//EALUQAAIBAwMCBAMFBQQEAAABfQECAwAEEQUSITFBBhNRYQci" +
			"cRQygZGhCCNCscEVUtHwJDNicoIJChYXGBkaJSYnKCkqNDU2Nzg5OkNERUZHSElKU1RVVldYWVpjZGVm" +
			"Z2hpanN0dXZ3eHl6g4SFhoeIiYqSk5SVlpeYmZqio6Slpqeoqaqys7S1tre4ubrCw8TFxsfIycrS09TV" +
			"1tfY2drh4uPk5ebm6Onq8fLz9PX29/j5+v/aAA4EQwBNAFkASwAAPwD9+v8AggX/AM5qP+0/3/BRv/3j" +
			"dfv1/wAG6v8AyZ542/7x4f8Arij/AIJG1+/X/Brj/wAoKP2Gf+7mf/Ww/wBoKvz8/wCD1b/lKb8A/wDs" +
			"wD4Wf+tFftVV/9k=")
	s.Require().NoError(err)
	full, err := Decode(context.Background(), encoded)
	s.Require().NoError(err)
	defer full.Delete()
	preview, width, height, err := DecodePreview(context.Background(), encoded, 2)
	s.Require().NoError(err)
	defer preview.Delete()
	s.Equal(4, width)
	s.Equal(2, height)
	s.Equal(2, preview.Width())
	s.Equal(1, preview.Height())
	fullColor := full.PixelColor(0, 0)
	defer fullColor.Delete()
	previewColor := preview.PixelColor(0, 0)
	defer previewColor.Delete()
	s.InDelta(fullColor.Red(), previewColor.Red(), 3)
	s.InDelta(fullColor.Green(), previewColor.Green(), 3)
	s.InDelta(fullColor.Blue(), previewColor.Blue(), 3)
}

func (s *imageIOSuite) TestDecodeStorageEstimateBoundaries() {
	pngHeader := make([]byte, 26)
	pngHeader[24], pngHeader[25] = 8, 6
	s.NoError(validateDecodeEstimate(pngHeader, "png", media.MaxPixels, 1, media.MaxDecodedBytes))
	s.NoError(validateDecodeEstimate(nil, "jpeg", media.MaxPixels, 1, media.MaxDecodedBytes))
	pngHeader[24] = 16
	s.ErrorIs(validateDecodeEstimate(pngHeader, "png", media.MaxPixels, 1, media.MaxDecodedBytes), ErrInvalidImage)
}

func (s *imageIOSuite) TestEncodedBoundsAndFormatValidation() {
	_, err := Decode(context.Background(), nil)
	s.ErrorIs(err, ErrInvalidImage)
	_, err = Decode(context.Background(), make([]byte, media.MaxEncodedBytes+1))
	s.ErrorIs(err, ErrInvalidImage)
	_, err = Decode(context.Background(), []byte("not an image"))
	s.ErrorIs(err, ErrInvalidImage)
}

func (s *imageIOSuite) TestScaledPreviewReturnsNaturalDimensions() {
	input := image.NewRGBA(image.Rect(0, 0, 2, 1))
	input.Set(1, 0, color.RGBA{R: 255, A: 255})
	var encoded bytes.Buffer
	s.Require().NoError(png.Encode(&encoded, input))
	preview, width, height, err := DecodePreview(context.Background(), encoded.Bytes(), 1)
	s.Require().NoError(err)
	defer preview.Delete()
	s.Equal(2, width)
	s.Equal(1, height)
	s.Equal(1, preview.Width())
	s.Equal(1, preview.Height())
	s.LessOrEqual(preview.SizeInBytes(), int64(media.MaxCacheBytes/2))
}

func (s *imageIOSuite) TestContentBasedStaticPNG() {
	encoded, err := base64.StdEncoding.DecodeString(
		"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR4nGP4z8DwHwAFAAH/" +
			"iZk9HQAAAABJRU5ErkJggg==")
	s.Require().NoError(err)
	image, err := Decode(context.Background(), encoded)
	s.Require().NoError(err)
	s.Require().NotNil(image)
	s.Equal(1, image.Width())
	s.Equal(1, image.Height())
	image.Delete()
	_, err = Decode(context.Background(), encoded[:len(encoded)-4])
	s.ErrorIs(err, ErrInvalidImage)
	path := filepath.Join(s.T().TempDir(), "image.jpg")
	s.Require().NoError(os.WriteFile(path, encoded, 0o600))
	_, err = PrepareFile(context.Background(), path)
	s.NoError(err, "codec selection must use content rather than extension")
}

func (s *imageIOSuite) TestEXIFOrientationAndOriginalDimensions() {
	var jpegBytes bytes.Buffer
	s.Require().NoError(jpeg.Encode(&jpegBytes, image.NewRGBA(image.Rect(0, 0, 2, 1)), nil))
	base := jpegBytes.Bytes()
	exif := [...]byte{
		'E', 'x', 'i', 'f', 0, 0, 'M', 'M', 0, 42, 0, 0, 0, 8, 0, 1,
		1, 18, 0, 3, 0, 0, 0, 1, 0, 6, 0, 0, 0, 0, 0, 0,
	}
	segment := []byte{0xff, 0xe1, 0, byte(len(exif) + 2)}
	segment = append(segment, exif[:]...)
	encoded := append(append(append([]byte(nil), base[:2]...), segment...), base[2:]...)
	image, width, height, err := decode(context.Background(), encoded, 0)
	s.Require().NoError(err)
	s.Equal(1, image.Width())
	s.Equal(2, image.Height())
	image.Delete()
	s.Equal(2, width)
	s.Equal(1, height)
	preview, sourceWidth, sourceHeight, err := DecodePreview(context.Background(), encoded, 1)
	s.Require().NoError(err)
	defer preview.Delete()
	s.Equal(1, sourceWidth)
	s.Equal(2, sourceHeight)
	s.Equal(1, preview.Width())
	s.Equal(2, preview.Height())
	mpf := []byte{0xff, 0xd8, 0xff, 0xe2, 0, 6, 'M', 'P', 'F', 0}
	concatenated := append(append([]byte(nil), base...), base...)
	_, err = Decode(context.Background(), concatenated)
	s.ErrorIs(err, ErrInvalidImage)
	mpf = append(mpf, base[2:]...)
	_, err = Decode(context.Background(), mpf)
	s.ErrorIs(err, ErrInvalidImage)
}

func (s *imageIOSuite) TestClipboardPNGPreservesAlphaAndBoundsAnimation() {
	encoded, err := base64.StdEncoding.DecodeString(
		"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR4nGP4z8DwHwAFAAH/" +
			"iZk9HQAAAABJRU5ErkJggg==")
	s.Require().NoError(err)
	image, err := Decode(context.Background(), encoded)
	s.Require().NoError(err)
	defer image.Delete()
	s.True(image.HasAlphaChannel())
	clipboard, err := EncodeBitmap(context.Background(), image)
	s.Require().NoError(err)
	s.LessOrEqual(len(clipboard), media.MaxEncodedBytes)
	decoded, err := Decode(context.Background(), clipboard)
	s.Require().NoError(err)
	s.Equal(image.Width(), decoded.Width())
	s.Equal(image.Height(), decoded.Height())
	s.True(decoded.HasAlphaChannel())
	decoded.Delete()
	animated := makeAnimatedPNG(encoded)
	s.Require().NotEmpty(animated)
	_, err = Decode(context.Background(), animated)
	s.ErrorIs(err, ErrInvalidImage)
}

func (s *imageIOSuite) TestClipboardPNGRejectsEncodedOverflow() {
	image := qt.NewQImage3(1800, 1800, qt.QImage__Format_RGBA8888)
	s.Require().NotNil(image)
	defer image.Delete()
	storage := unsafe.Slice(image.Bits(), int(image.SizeInBytes()))
	_, err := rand.Read(storage)
	s.Require().NoError(err)
	_, err = EncodeBitmap(context.Background(), image)
	s.ErrorIs(err, ErrInvalidImage)
}

func (s *imageIOSuite) TestAnimatedGIFIsRejected() {
	palette := []color.Color{color.RGBA{R: 255, A: 255}, color.RGBA{B: 255, A: 255}}
	frames := []*image.Paletted{
		image.NewPaletted(image.Rect(0, 0, 1, 1), palette),
		image.NewPaletted(image.Rect(0, 0, 1, 1), palette),
	}
	frames[1].Pix[0] = 1
	var encoded bytes.Buffer
	s.Require().NoError(gif.EncodeAll(&encoded, &gif.GIF{Image: frames, Delay: []int{1, 1}, LoopCount: 0}))
	_, err := Decode(context.Background(), encoded.Bytes())
	s.ErrorIs(err, ErrInvalidImage)
}

func (s *imageIOSuite) TestFileMustBeRegularAndBounded() {
	directory := s.T().TempDir()
	fifo := filepath.Join(directory, "pipe")
	s.Require().NoError(syscall.Mkfifo(fifo, 0o600))
	_, err := PrepareFile(context.Background(), fifo)
	s.ErrorIs(err, ErrInvalidImage)
	path := filepath.Join(directory, "large")
	s.Require().NoError(os.WriteFile(path, make([]byte, media.MaxEncodedBytes+1), 0o600))
	_, err = PrepareFile(context.Background(), path)
	s.ErrorIs(err, ErrInvalidImage)
}
