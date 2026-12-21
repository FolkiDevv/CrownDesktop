#pragma once

#include <QCryptographicHash>
#include <QFile>
#include <QFileInfo>

namespace Crown::Update {
    inline constexpr qint64 MaxPackageBytes = qint64(1) << 30;

    // Check an untrusted cache and the file about to be passed to the
    // installer in exactly the same way, using a fresh release's hash.
    inline QString PackageHash(const QString &path, qint64 expected) {
        const QFileInfo info(path);
        if (info.isSymLink() || !info.isFile() || info.size() <= 0 || info.size() > MaxPackageBytes ||
            (expected && info.size() != expected)) return {};
        QFile file(path);
        if (!file.open(QIODevice::ReadOnly)) return {};
        QCryptographicHash hash(QCryptographicHash::Sha256);
        if (!hash.addData(&file)) return {};
        return QString::fromLatin1(hash.result().toHex());
    }

    inline bool PublishPackage(const QString &path, const QString &ready) {
        // A transient file lock can outlast the first stale-cache cleanup.
        // Never replace a directory, or follow a link at the cache path.
        QFile::remove(ready);
        return QFile::rename(path, ready);
    }

    inline bool EnoughSpace(qint64 available, qint64 expected) {
        return available >= (expected > 0 ? expected : MaxPackageBytes);
    }
}
