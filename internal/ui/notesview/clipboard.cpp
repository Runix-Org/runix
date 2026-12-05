#include <QClipboard>
#include <QGuiApplication>
#include <QImage>
#include <QMimeData>
#include <QVariant>
#include <cstdlib>
#include <cstring>

// Snapshot only on the GUI thread. Encoded data is bounded before crossing cgo;
// bitmap pixels are implicitly shared and checked before any encoding or copy.
extern "C" int runix_notes_clipboard_image(char **bytes, int *length, void **bitmap) {
    const QMimeData *mime = QGuiApplication::clipboard()->mimeData();
    if (!mime) return 0;
    for (const char *format : {"image/png", "image/jpeg"}) {
        if (!mime->hasFormat(QString::fromLatin1(format))) continue;
        const QByteArray data = mime->data(QString::fromLatin1(format));
        if (data.isEmpty() || data.size() > 10 * 1024 * 1024) return -1;
        *bytes = static_cast<char *>(std::malloc(data.size()));
        if (!*bytes) return -1;
        std::memcpy(*bytes, data.constData(), data.size());
        *length = static_cast<int>(data.size());
        return 1;
    }
    for (const QString &format : mime->formats()) {
        if (format.startsWith(QStringLiteral("image/"))) return -2;
    }
    if (mime->hasImage()) {
        QImage image = qvariant_cast<QImage>(mime->imageData());
        if (image.isNull() || image.width() <= 0 || image.height() <= 0 ||
            qint64(image.width()) * image.height() > 32000000 ||
            image.sizeInBytes() > 128 * 1024 * 1024) return -1;
        *bitmap = new QImage(image);
        return 2;
    }
    return 0;
}
