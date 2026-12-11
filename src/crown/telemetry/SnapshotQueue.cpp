#include "src/crown/telemetry/SnapshotQueue.h"

#include <QDir>
#include <QFile>
#include <QFileInfo>
#include <QJsonDocument>
#include <QJsonObject>
#include <QSaveFile>

namespace Crown::Telemetry::SnapshotQueue {

    bool Due(const std::optional<State> &stored, const QString &hash, qint64 now) {
        if (!stored || stored->hash != hash || stored->at <= 0) return true;
        return now - stored->at >= kDayMs || now < stored->at;
    }

    Outcome Offer(std::optional<State> *stored, const QString &hash, qint64 now, const std::function<std::optional<bool>()> &record) {
        if (!Due(*stored, hash, now)) return Outcome::Unchanged;
        const auto queued = record();
        if (!queued) return Outcome::Failed;
        if (!*queued) {
            // Off: when telemetry goes on again, its first snapshot goes at once.
            stored->reset();
            return Outcome::Off;
        }
        *stored = State{hash, now};
        return Outcome::Queued;
    }

    QString StatePath(const QString &dataDir) {
        return QDir(dataDir).absoluteFilePath(QStringLiteral("crown/telemetry/snapshot.json"));
    }

    std::optional<State> Load(const QString &path) {
        QFile file(path);
        if (!file.open(QIODevice::ReadOnly)) return std::nullopt;
        const auto document = QJsonDocument::fromJson(file.read(64 * 1024));
        if (!document.isObject()) return std::nullopt;
        const auto object = document.object();
        State state;
        state.hash = object.value(QStringLiteral("hash")).toString();
        state.at = static_cast<qint64>(object.value(QStringLiteral("at")).toDouble(0));
        if (state.hash.isEmpty() || state.at <= 0) return std::nullopt;
        return state;
    }

    bool Save(const QString &path, const std::optional<State> &state) {
        if (!state) return !QFileInfo::exists(path) || QFile::remove(path);
        if (!QDir().mkpath(QFileInfo(path).absolutePath())) return false;
        QSaveFile file(path);
        if (!file.open(QIODevice::WriteOnly)) return false;
        const QJsonObject object{{QStringLiteral("hash"), state->hash}, {QStringLiteral("at"), static_cast<double>(state->at)}};
        file.write(QJsonDocument(object).toJson(QJsonDocument::Compact));
        return file.commit();
    }

} // namespace Crown::Telemetry::SnapshotQueue
