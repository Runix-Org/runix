#include "resources.h"

#include <QHash>
#include <QImage>
#include <QMutex>
#include <QMutexLocker>
#include <QQmlEngine>
#include <QQuickImageProvider>
#include <cstring>

namespace {
constexpr qint64 maxBytes = 128 * 1024 * 1024;
constexpr qint64 maxPixels = 32000000;
constexpr qsizetype maxResources = 256;
const QString providerName = QStringLiteral("runix-markdown");

// Only already-decoded QImages enter this provider. Qt callbacks never read a
// file, query a database, decode bytes, scale a bitmap, or dispatch a URL.
class AttachmentProvider final : public QQuickImageProvider {
public:
    AttachmentProvider() : QQuickImageProvider(QQuickImageProvider::Image) {}

    QImage requestImage(const QString &id, QSize *size, const QSize &) override {
        QMutexLocker lock(&mutex);
        const auto image = images.constFind(id);
        if (image == images.cend()) {
            if (size) *size = QSize();
            return QImage();
        }
        if (size) *size = image->size();
        return *image; // QImage shares immutable pixels; no payload copy.
    }

    int put(const QString &owner, const QString &attachment, const QString &token, const QImage &image) {
        const qint64 pixels = qint64(image.width()) * image.height();
        if (image.isNull() || pixels <= 0 || pixels > maxPixels || image.sizeInBytes() > maxBytes) return 2;
        QMutexLocker lock(&mutex);
        const auto ownerIt = owners.constFind(owner);
        const QString old = ownerIt == owners.cend() ? QString() : ownerIt->value(attachment);
        const auto previous = images.constFind(old);
        const qint64 oldBytes = previous == images.cend() ? 0 : previous->sizeInBytes();
        if (bytes - oldBytes + image.sizeInBytes() > maxBytes ||
            (old.isEmpty() && images.size() >= maxResources)) return 3;
        if (!old.isEmpty()) images.remove(old);
        images.insert(token, image);
        owners[owner].insert(attachment, token);
        bytes += image.sizeInBytes() - oldBytes;
        return 0;
    }

    RunixMarkdownResource find(const QString &owner, const QString &attachment) {
        QMutexLocker lock(&mutex);
        RunixMarkdownResource result{};
        const auto ownerIt = owners.constFind(owner);
        if (ownerIt == owners.cend()) return result;
        const auto tokenIt = ownerIt->constFind(attachment);
        if (tokenIt == ownerIt->cend()) return result;
        const auto image = images.constFind(*tokenIt);
        if (image == images.cend()) return result;
        const QByteArray token = tokenIt->toLatin1();
        if (token.size() >= qsizetype(sizeof(result.token))) return result;
        std::memcpy(result.token, token.constData(), size_t(token.size()));
        result.width = image->width();
        result.height = image->height();
        return result;
    }

    void clear(const QString &owner) {
        QMutexLocker lock(&mutex);
        const auto ownerIt = owners.find(owner);
        if (ownerIt == owners.end()) return;
        for (const QString &token : *ownerIt) {
            auto image = images.find(token);
            if (image != images.end()) {
                bytes -= image->sizeInBytes();
                images.erase(image);
            }
        }
        owners.erase(ownerIt);
    }

private:
    QMutex mutex;
    QHash<QString, QImage> images;
    QHash<QString, QHash<QString, QString>> owners;
    qint64 bytes = 0;
};

AttachmentProvider *provider(void *engine) {
    if (!engine) return nullptr;
    return dynamic_cast<AttachmentProvider *>(static_cast<QQmlEngine *>(engine)->imageProvider(providerName));
}
}

extern "C" int runix_markdown_resources_install(void *engine) {
    if (!engine) return 0;
    auto *qml = static_cast<QQmlEngine *>(engine);
    if (qml->imageProvider(providerName)) return provider(engine) != nullptr;
    qml->addImageProvider(providerName, new AttachmentProvider());
    return 1;
}

extern "C" int runix_markdown_resource_put(void *engine, const char *owner, const char *attachment,
                                          const char *token, void *image) {
    auto *store = provider(engine);
    if (!store || !image) return 1;
    return store->put(QString::fromUtf8(owner), QString::fromUtf8(attachment), QString::fromUtf8(token),
                      *static_cast<QImage *>(image));
}

extern "C" RunixMarkdownResource runix_markdown_resource_find(void *engine, const char *owner,
                                                            const char *attachment) {
    auto *store = provider(engine);
    return store ? store->find(QString::fromUtf8(owner), QString::fromUtf8(attachment)) : RunixMarkdownResource{};
}

extern "C" void runix_markdown_resources_clear(void *engine, const char *owner) {
    if (auto *store = provider(engine)) store->clear(QString::fromUtf8(owner));
}
