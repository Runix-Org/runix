#include <cstddef>
#include <cstdio>
#include <cstdint>
#include <cstdlib>
#include <cstring>
#include <utility>
#include <new>
#include <jpeglib.h>
#include <png.h>
#include <setjmp.h>
#include <QBuffer>
#include <QByteArray>
#include <QImage>
#include <QImageWriter>
#include <QIODevice>
#include <QTransform>

namespace {
constexpr qsizetype maxEncodedBytes = 10 * 1024 * 1024;

class BoundedBuffer final : public QIODevice {
public:
    QByteArray bytes;
    bool overflow = false;

    bool open(OpenMode mode) { return QIODevice::open(mode); }

protected:
    qint64 readData(char *, qint64) override { return -1; }
    qint64 writeData(const char *data, qint64 length) override {
        if (length < 0 || length > maxEncodedBytes - bytes.size()) {
            overflow = true;
            return -1;
        }
        bytes.append(data, length);
        return length;
    }
};
}

extern "C" int imageio_encode_png(void *rawImage, unsigned char **output, int *length) {
    auto *image = static_cast<QImage *>(rawImage);
    BoundedBuffer buffer;
    if (!image || !buffer.open(QIODevice::WriteOnly)) return 0;
    QImageWriter writer(&buffer, "png");
    if (!writer.write(*image) || buffer.overflow || buffer.bytes.isEmpty()) return 0;
    auto *copy = static_cast<unsigned char *>(std::malloc(static_cast<size_t>(buffer.bytes.size())));
    if (!copy) return 0;
    std::memcpy(copy, buffer.bytes.constData(), static_cast<size_t>(buffer.bytes.size()));
    *output = copy;
    *length = static_cast<int>(buffer.bytes.size());
    return 1;
}


namespace {
struct PngInput {
    const unsigned char *data;
    size_t length;
    size_t offset;
};

void pngRead(png_structp png, png_bytep destination, png_size_t count) {
    auto *input = static_cast<PngInput *>(png_get_io_ptr(png));
    if (!input || count > input->length - input->offset) png_error(png, "truncated PNG input");
    std::memcpy(destination, input->data + input->offset, count);
    input->offset += count;
}

void pngError(png_structp png, png_const_charp) {
    png_longjmp(png, 1);
}

void pngWarning(png_structp png, png_const_charp) {
    png_longjmp(png, 1);
}

struct PngDecodeState {
    PngInput input{};
    unsigned char *row = nullptr;
    QImage *output = nullptr;
};

struct JpegError {
    jpeg_error_mgr base;
    jmp_buf jump;
};

void jpegError(j_common_ptr common) {
    auto *error = reinterpret_cast<JpegError *>(common->err);
    longjmp(error->jump, 1);
}

struct JpegDecodeState {
    jpeg_decompress_struct decoder{};
    JpegError error{};
    unsigned char *row = nullptr;
    QImage *output = nullptr;
    bool created = false;
};

void jpegWarning(j_common_ptr common, int messageLevel) {
	if (messageLevel < 0) jpegError(common);
}

QImage *orientImage(QImage *source, int transformation) {
    if (!source) return nullptr;
    QImage oriented;
    const QTransform rotate90 = QTransform().rotate(90);
    switch (transformation) {
    case 0: oriented = *source; break;
    case 1: oriented = source->flipped(Qt::Horizontal); break;
    case 2: oriented = source->flipped(Qt::Vertical); break;
    case 3: oriented = source->transformed(QTransform().rotate(180)); break;
    case 4: oriented = source->transformed(rotate90); break;
    case 5: oriented = source->flipped(Qt::Horizontal).transformed(rotate90); break;
    case 6: oriented = source->flipped(Qt::Vertical).transformed(rotate90); break;
    case 7: oriented = source->transformed(QTransform().rotate(270)); break;
    default: delete source; return nullptr;
    }
    delete source;
    return new QImage(std::move(oriented));
}

QImage *decodePngPreview(const unsigned char *data, size_t length, int targetWidth, int targetHeight) {
    auto *state = new (std::nothrow) PngDecodeState;
    if (!state) return nullptr;
    state->input = PngInput{data, length, 0};
    png_structp png = png_create_read_struct(PNG_LIBPNG_VER_STRING, nullptr, pngError, pngWarning);
    if (!png) {
        delete state;
        return nullptr;
    }
    png_infop info = png_create_info_struct(png);
    if (!info) {
        png_destroy_read_struct(&png, nullptr, nullptr);
        delete state;
        return nullptr;
    }
    if (setjmp(png_jmpbuf(png))) {
        std::free(state->row);
        delete state->output;
        png_destroy_read_struct(&png, &info, nullptr);
        delete state;
        return nullptr;
    }
    png_set_read_fn(png, &state->input, pngRead);
    png_read_info(png, info);
    const png_uint_32 sourceWidth = png_get_image_width(png, info);
    const png_uint_32 sourceHeight = png_get_image_height(png, info);
    const int depth = png_get_bit_depth(png, info);
    const int color = png_get_color_type(png, info);
    if (!sourceWidth || !sourceHeight || depth > 16) png_error(png, "invalid PNG dimensions or depth");
    if (depth == 16) png_set_strip_16(png);
    if (color == PNG_COLOR_TYPE_PALETTE) png_set_palette_to_rgb(png);
    if (color == PNG_COLOR_TYPE_GRAY && depth < 8) png_set_expand_gray_1_2_4_to_8(png);
    if (png_get_valid(png, info, PNG_INFO_tRNS)) png_set_tRNS_to_alpha(png);
    if (color == PNG_COLOR_TYPE_GRAY || color == PNG_COLOR_TYPE_GRAY_ALPHA) png_set_gray_to_rgb(png);
    if (!(color & PNG_COLOR_MASK_ALPHA) && !png_get_valid(png, info, PNG_INFO_tRNS)) png_set_add_alpha(png, 0xff, PNG_FILLER_AFTER);
    const int passes = png_set_interlace_handling(png);
    png_read_update_info(png, info);
    if (png_get_rowbytes(png, info) != static_cast<png_size_t>(sourceWidth) * 4) {
        png_error(png, "unexpected PNG row size");
    }
    state->output = new (std::nothrow) QImage(targetWidth, targetHeight, QImage::Format_RGBA8888);
    if (!state->output || state->output->isNull()) png_error(png, "preview allocation failed");
    state->output->fill(0);
    state->row = static_cast<unsigned char *>(std::malloc(static_cast<size_t>(sourceWidth) * 4));
    if (!state->row) png_error(png, "row allocation failed");
    const bool interlaced = png_get_interlace_type(png, info) != PNG_INTERLACE_NONE;
    for (int pass = 0; pass < passes; ++pass) {
        int outputY = 0;
        for (png_uint_32 y = 0; y < sourceHeight; ++y) {
            const bool sampled = outputY < targetHeight &&
                static_cast<png_uint_32>(static_cast<uint64_t>(outputY) * sourceHeight / targetHeight) == y;
            if (interlaced && sampled) {
                const auto *previous = state->output->constScanLine(outputY);
                for (int x = 0; x < targetWidth; ++x) {
                    const png_uint_32 sourceX = static_cast<png_uint_32>(static_cast<uint64_t>(x) * sourceWidth / targetWidth);
                    std::memcpy(state->row + sourceX * 4, previous + x * 4, 4);
                }
            }
            png_read_row(png, state->row, interlaced ? state->row : nullptr);
            if (!sampled) continue;
            auto *destination = state->output->scanLine(outputY);
            for (int x = 0; x < targetWidth; ++x) {
                const png_uint_32 sourceX = static_cast<png_uint_32>(static_cast<uint64_t>(x) * sourceWidth / targetWidth);
                std::memcpy(destination + x * 4, state->row + sourceX * 4, 4);
            }
            ++outputY;
        }
    }
    png_read_end(png, info);
    std::free(state->row);
    state->row = nullptr;
    png_destroy_read_struct(&png, &info, nullptr);
    QImage *output = state->output;
    state->output = nullptr;
    delete state;
    return output;
}

QImage *decodeJpegPreview(const unsigned char *data, size_t length, int targetWidth, int targetHeight, int transformation) {
    auto *state = new (std::nothrow) JpegDecodeState;
    if (!state) return nullptr;
    state->decoder.err = jpeg_std_error(&state->error.base);
    state->error.base.error_exit = jpegError;
    state->error.base.emit_message = jpegWarning;
    if (setjmp(state->error.jump)) {
        std::free(state->row);
        delete state->output;
        if (state->created) {
            state->created = false;
            jpeg_destroy_decompress(&state->decoder);
        }
        delete state;
        return nullptr;
    }
    state->created = true;
    jpeg_create_decompress(&state->decoder);
    jpeg_mem_src(&state->decoder, data, static_cast<unsigned long>(length));
	if (jpeg_read_header(&state->decoder, TRUE) != JPEG_HEADER_OK) longjmp(state->error.jump, 1);
    const bool cmyk = state->decoder.jpeg_color_space == JCS_CMYK || state->decoder.jpeg_color_space == JCS_YCCK;
	state->decoder.out_color_space = cmyk ? JCS_CMYK : JCS_RGB;
    if (!jpeg_start_decompress(&state->decoder)) longjmp(state->error.jump, 1);
    state->output = new (std::nothrow) QImage(targetWidth, targetHeight, QImage::Format_RGBA8888);
    if (!state->output || state->output->isNull()) longjmp(state->error.jump, 1);
	const int components = cmyk ? 4 : 3;
	if (state->decoder.output_components != components) longjmp(state->error.jump, 1);
	state->row = static_cast<unsigned char *>(std::malloc(static_cast<size_t>(state->decoder.output_width) * components));
	if (!state->row) longjmp(state->error.jump, 1);
    int outputY = 0;
    while (state->decoder.output_scanline < state->decoder.output_height) {
        JSAMPROW rows[] = {state->row};
        const auto sourceY = state->decoder.output_scanline;
        if (jpeg_read_scanlines(&state->decoder, rows, 1) != 1) longjmp(state->error.jump, 1);
	while (outputY < targetHeight && static_cast<uint64_t>(outputY) * state->decoder.output_height / targetHeight == sourceY) {
		auto *destination = state->output->scanLine(outputY);
		for (int x = 0; x < targetWidth; ++x) {
			const auto sourceX = static_cast<uint64_t>(x) * state->decoder.output_width / targetWidth;
			const auto *pixel = state->row + sourceX * components;
			if (cmyk) {
				const int cyan = pixel[0], magenta = pixel[1], yellow = pixel[2], black = pixel[3];
				if (state->decoder.saw_Adobe_marker) {
					destination[x * 4] = static_cast<unsigned char>((cyan * black + 127) / 255);
					destination[x * 4 + 1] = static_cast<unsigned char>((magenta * black + 127) / 255);
					destination[x * 4 + 2] = static_cast<unsigned char>((yellow * black + 127) / 255);
				} else {
					destination[x * 4] = static_cast<unsigned char>(((255 - cyan) * (255 - black) + 127) / 255);
					destination[x * 4 + 1] = static_cast<unsigned char>(((255 - magenta) * (255 - black) + 127) / 255);
					destination[x * 4 + 2] = static_cast<unsigned char>(((255 - yellow) * (255 - black) + 127) / 255);
				}
			} else {
				destination[x * 4] = pixel[0];
				destination[x * 4 + 1] = pixel[1];
				destination[x * 4 + 2] = pixel[2];
			}
			destination[x * 4 + 3] = 0xff;
		}
		++outputY;
	}
	}
    jpeg_finish_decompress(&state->decoder);
    state->created = false;
    jpeg_destroy_decompress(&state->decoder);
    std::free(state->row);
    state->row = nullptr;
    QImage *output = state->output;
    state->output = nullptr;
    delete state;
    return orientImage(output, transformation);
}
}

extern "C" void *imageio_decode_preview(const unsigned char *data, int length, int width, int height, int format, int transformation) {
    if (!data || length <= 0 || width <= 0 || height <= 0) return nullptr;
    if (format == 0) return decodePngPreview(data, static_cast<size_t>(length), width, height);
    if (format == 1) return decodeJpegPreview(data, static_cast<size_t>(length), width, height, transformation);
    return nullptr;
}
