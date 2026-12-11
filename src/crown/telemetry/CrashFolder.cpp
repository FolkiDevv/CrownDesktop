#include "src/crown/telemetry/CrashFolder.h"

#include <algorithm>
#include <utility>

#include <QDateTime>
#include <QDir>
#include <QFile>
#include <QFileInfo>
#include <QJsonDocument>
#include <QJsonObject>
#include <QRegularExpression>
#include <QUuid>

namespace Crown::Telemetry {
    namespace {
        const QString kTmpSuffix = QStringLiteral(".tmp");
        // The first line of a core crash file; its header ends at the first empty line.
        const QByteArray kCoreMagic = QByteArrayLiteral("crown-core-crash 1");

        const QRegularExpression &crashFolderNativeName() {
            static const QRegularExpression re(QStringLiteral(R"(^crash-[0-9a-f-]{36}\.json$)"));
            return re;
        }

        const QRegularExpression &crashFolderCoreName() {
            static const QRegularExpression re(QStringLiteral(R"(^core-crash-[0-9a-f-]{36}\.txt$)"));
            return re;
        }

        bool crashFolderIsCrashFile(const QString &name) {
            return crashFolderNativeName().match(name).hasMatch() || crashFolderCoreName().match(name).hasMatch();
        }

        // The crash files, oldest first.
        QFileInfoList crashFolderFiles(const QString &dir) {
            QFileInfoList files;
            // No symbolic links: a planted link would make the drain read and delete its target.
            const auto all = QDir(dir).entryInfoList({QStringLiteral("crash-*.json"), QStringLiteral("core-crash-*.txt")},
                                                     QDir::Files | QDir::Hidden | QDir::NoSymLinks);
            for (const auto &info : all) {
                if (crashFolderIsCrashFile(info.fileName())) files.append(info);
            }
            std::sort(files.begin(), files.end(), [](const QFileInfo &a, const QFileInfo &b) {
                const auto ta = a.lastModified(), tb = b.lastModified();
                return ta != tb ? ta < tb : a.fileName() < b.fileName();
            });
            return files;
        }

        // Writes data as name: aside first, then renamed, so a reader never sees half a file.
        bool crashFolderWriteAside(const QString &dir, const QString &name, const QByteArray &data) {
            const QString path = QDir(dir).absoluteFilePath(name);
            const QString tmp = path + kTmpSuffix;
            QFile file(tmp);
            // The owner's only: a core's stderr tail can hold what the core logged.
            if (!file.open(QIODevice::WriteOnly | QIODevice::Truncate, QFileDevice::ReadOwner | QFileDevice::WriteOwner))
                return false;
            const bool written = file.write(data) == data.size() && file.flush();
            file.close();
            if (!written || !QFile::rename(tmp, path)) {
                QFile::remove(tmp);
                return false;
            }
            return true;
        }

        CrashFolder::Entry crashFolderReadNative(const QByteArray &data) {
            CrashFolder::Entry entry;
            entry.source = QStringLiteral("native_record");
            QJsonParseError error{};
            const auto doc = QJsonDocument::fromJson(data, &error);
            if (error.error != QJsonParseError::NoError || !doc.isObject()) return entry;
            const auto object = doc.object();
            if (object.value(QStringLiteral("v")).toInt() != 1 || object.value(QStringLiteral("id")).toString().isEmpty())
                return entry;
            entry.payload = data;
            entry.uptimeS = static_cast<qint64>(object.value(QStringLiteral("uptime_s")).toDouble());
            entry.valid = true;
            return entry;
        }

        CrashFolder::Entry crashFolderReadCore(const QByteArray &data) {
            CrashFolder::Entry entry;
            entry.source = QStringLiteral("core_stderr");
            const qsizetype headerEnd = data.indexOf("\n\n");
            if (headerEnd < 0) return entry;
            const auto lines = data.left(headerEnd).split('\n');
            if (lines.isEmpty() || lines.first() != kCoreMagic) return entry;
            bool haveExit = false, haveUptime = false;
            for (const auto &line : lines.mid(1)) {
                const qsizetype colon = line.indexOf(':');
                if (colon < 0) return entry;
                const QByteArray key = line.left(colon).trimmed();
                bool ok = false;
                const qint64 value = line.mid(colon + 1).trimmed().toLongLong(&ok);
                if (!ok) return entry;
                if (key == "exit_code") {
                    entry.exitCode = static_cast<int>(value);
                    haveExit = true;
                } else if (key == "uptime_s") {
                    entry.uptimeS = value;
                    haveUptime = true;
                }
            }
            entry.payload = data.mid(headerEnd + 2);
            entry.valid = haveExit && haveUptime && !entry.payload.isEmpty() && entry.payload.size() <= CrashFolder::kMaxPayloadBytes;
            if (!entry.valid) entry.payload.clear();
            return entry;
        }
    } // namespace

    CrashFolder::CrashFolder(QString dir) : m_dir(std::move(dir)) {}

    int CrashFolder::count() const { return static_cast<int>(crashFolderFiles(m_dir).size()); }

    void CrashFolder::prune(qint64 nowMs) const {
        const QDir dir(m_dir);
        const auto tmps = dir.entryInfoList({QStringLiteral("crash-*.json.tmp"), QStringLiteral("core-crash-*.txt.tmp")},
                                            QDir::Files | QDir::Hidden);
        for (const auto &tmp : tmps) {
            if (nowMs - tmp.lastModified().toMSecsSinceEpoch() > kStaleTmpMs) QFile::remove(tmp.absoluteFilePath());
        }
        auto files = crashFolderFiles(m_dir);
        QFileInfoList kept;
        for (const auto &file : files) {
            if (nowMs - file.lastModified().toMSecsSinceEpoch() > kMaxAgeMs) QFile::remove(file.absoluteFilePath());
            else kept.append(file);
        }
        // The oldest stay, as a full folder takes no new file.
        for (qsizetype i = kMaxFiles; i < kept.size(); ++i) QFile::remove(kept.at(i).absoluteFilePath());
    }

    bool CrashFolder::writeCoreCrash(const QByteArray &tail, int exitCode, qint64 uptimeS, qint64 nowMs, QString *id) const {
        if (tail.isEmpty() || !QDir().mkpath(m_dir) || !hasRoom()) return false;
        const QString fileId = QUuid::createUuid().toString(QUuid::WithoutBraces);
        QByteArray data = kCoreMagic + '\n';
        data += "exit_code: " + QByteArray::number(exitCode) + '\n';
        data += "uptime_s: " + QByteArray::number(std::max<qint64>(uptimeS, 0)) + '\n';
        data += "t: " + QByteArray::number(nowMs) + "\n\n";
        data += tail.left(kMaxPayloadBytes);
        if (!crashFolderWriteAside(m_dir, QStringLiteral("core-crash-%1.txt").arg(fileId), data)) return false;
        if (id != nullptr) *id = fileId;
        return true;
    }

    CrashFolder::Entry CrashFolder::read(const QString &path) {
        const QFileInfo info(path);
        const bool core = crashFolderCoreName().match(info.fileName()).hasMatch();
        Entry broken;
        broken.source = core ? QStringLiteral("core_stderr") : QStringLiteral("native_record");
        broken.fileName = info.fileName();
        if (info.size() > (core ? kMaxCoreFileBytes : kMaxPayloadBytes)) return broken;
        QFile file(path);
        if (!file.open(QIODevice::ReadOnly)) return broken;
        const QByteArray data = file.readAll();
        Entry entry = core ? crashFolderReadCore(data) : crashFolderReadNative(data);
        entry.fileName = info.fileName();
        return entry;
    }

    int CrashFolder::drain(const std::function<Take(const Entry &)> &take) const {
        int handled = 0;
        for (const auto &file : crashFolderFiles(m_dir)) {
            const Entry entry = read(file.absoluteFilePath());
            if (take(entry) == Take::Keep) break;
            // A file that stays would be sent again at the next drain: stop until it can go.
            if (!QFile::remove(file.absoluteFilePath())) break;
            ++handled;
        }
        return handled;
    }
} // namespace Crown::Telemetry
