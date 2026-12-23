#pragma once

#include <QByteArray>
#include <QString>

// The file with what «Авто» learned (ADR 0014): the core's own blob, digests of networks, selectors and servers. Pure
// (Qt Core only), any thread.
namespace Crown::AutoSelector::MemoryFile {

    // As the core's limit (experience.MaxStored): a larger file is not its blob.
    constexpr qint64 kMaxBytes = 4LL * 1024 * 1024;

    // Empty when there is none, or when it is not a regular file, too large or unreadable.
    QByteArray Read(const QString &path);

    // Over the old one in one step. An empty blob writes nothing: a core that knows nothing must not replace what an
    // earlier one learned. False with *error when it was not written.
    bool Write(const QString &path, const QByteArray &memory, QString *error);

}
