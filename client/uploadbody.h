#pragma once

#include <QFile>
#include <QIODevice>
#include <algorithm>
#include <cstring>

// Seekable upload body: small metadata/screenshot prefix followed by the ZIP on
// disk (or Android document). Never loads or buffers the archive in memory.
class UploadBody final : public QIODevice {
public:
    UploadBody(QByteArray prefix, const QString &archive, QObject *parent = nullptr)
        : QIODevice(parent), prefix_(std::move(prefix)), file_(archive) {}
    bool start() {
        if (!file_.open(QIODevice::ReadOnly)) { setErrorString(file_.errorString()); return false; }
        length_ = file_.size();
        return length_ > 0 && QIODevice::open(QIODevice::ReadOnly);
    }
    qint64 size() const override { return prefix_.size() + length_; }
    qint64 archiveSize() const { return length_; }
    bool isSequential() const override { return false; }
    bool seek(qint64 position) override {
        if (position < 0 || position > size() || !file_.seek(std::max<qint64>(0, position - prefix_.size())))
            return false;
        cursor_ = position;
        return QIODevice::seek(position);
    }
protected:
    qint64 readData(char *data, qint64 maximum) override {
        qint64 read = 0;
        if (cursor_ < prefix_.size()) {
            read = std::min<qint64>(maximum, prefix_.size() - cursor_);
            std::memcpy(data, prefix_.constData() + cursor_, size_t(read));
            cursor_ += read;
        }
        if (read < maximum && cursor_ < size()) {
            const qint64 offset = cursor_ - prefix_.size();
            if (file_.pos() != offset && !file_.seek(offset)) { setErrorString(file_.errorString()); return -1; }
            const qint64 count = file_.read(data + read, std::min(maximum - read, size() - cursor_));
            if (count <= 0) { setErrorString(QStringLiteral("The ZIP could not be read completely.")); return -1; }
            cursor_ += count;
            read += count;
        }
        return read;
    }
    qint64 writeData(const char *, qint64) override { return -1; }
private:
    QByteArray prefix_;
    QFile file_;
    qint64 length_ = 0;
    qint64 cursor_ = 0;
};
