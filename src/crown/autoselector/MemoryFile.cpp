#include "src/crown/autoselector/MemoryFile.h"

#include <QDir>
#include <QFile>
#include <QFileInfo>
#include <QSaveFile>

namespace Crown::AutoSelector::MemoryFile {

    QByteArray Read(const QString &path) {
        // A pipe or a device in its place would hold the start up.
        if (!QFileInfo(path).isFile()) return {};
        QFile file(path);
        if (!file.open(QIODevice::ReadOnly)) return {};
        // Read no further than that, whatever size the file claims.
        auto memory = file.read(kMaxBytes + 1);
        if (memory.size() > kMaxBytes) return {};
        return memory;
    }

    bool Write(const QString &path, const QByteArray &memory, QString *error) {
        if (memory.isEmpty()) return true;
        if (!QDir().mkpath(QFileInfo(path).absolutePath())) {
            *error = QStringLiteral("no folder for it");
            return false;
        }
        QSaveFile file(path);
        if (!file.open(QIODevice::WriteOnly) || file.write(memory) != memory.size() || !file.commit()) {
            *error = file.errorString();
            return false;
        }
        return true;
    }

}
