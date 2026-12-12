#include "src/crown/repair/RepairReport.h"

#include <algorithm>

#include <QDateTime>
#include <QMutex>
#include <QMutexLocker>
#include <QProcess>
#include <QRegularExpression>
#include <QSet>
#include <QStringList>
#include <QSysInfo>

#include "NkrVersion.h"
#include "include/database/GroupsRepo.h"
#include "include/database/ProfilesRepo.h"
#include "include/global/Configs.hpp"
#include "include/global/LogBuffer.hpp"
#include "include/global/Utils.hpp"

namespace {

    // The most lines the log buffer holds (LogBuffer.cpp); the time window picks the last minutes among them.
    constexpr int kCrownReportLogLines = 5000;
    // The profiles loaded at once.
    constexpr int kCrownReportProfileBatch = 500;
    // How long `core --version` may take.
    constexpr int kCrownReportCoreVersionMs = 3000;
    // How long after the next Start a stopped config may still be named in the log: its teardown lines come with that
    // Start, stamped when the client reads them (LogBuffer, whole seconds).
    constexpr qint64 kCrownReportStopLogSecs = 5;

    // The configs of the Starts, oldest first: the last one, and the earlier ones that were in effect within the log
    // window (until the next Start).
    struct CrownReportStartConfig {
        struct Entry {
            qint64 startedSecs = 0;
            QString config;
        };
        QMutex mutex;
        QList<Entry> entries;
        // When kMaxStartConfigs pushed out a config still in effect within the window: the log starts only after the Start
        // after it and kCrownReportStopLogSecs more, so no server of that config is left in the log unhidden.
        qint64 logFromSecs = 0;
    };

    // Leaked, as the log buffer: a late Start may note its config during the exit.
    CrownReportStartConfig &crownReportStartConfig() {
        static auto *const instance = new CrownReportStartConfig;
        return *instance;
    }

    std::string crownReportStd(const QString &text) {
        return text.toStdString();
    }

    // "sing-box 1.12.x, Xray-core 25.x, Go 1.x" from the core's --version, as «О программе» reads it.
    QString crownReportCoreVersion() {
        QProcess core;
        core.setStandardInputFile(QProcess::nullDevice());
        core.setProcessChannelMode(QProcess::SeparateChannels);
        core.start(Configs::FindCoreRealPath(), {QStringLiteral("--version")});
        if (!core.waitForStarted(kCrownReportCoreVersionMs)) return QStringLiteral("unknown (the core did not start)");
        if (!core.waitForFinished(kCrownReportCoreVersionMs)) {
            core.kill();
            core.waitForFinished(1000);
        }
        QStringList parts;
        for (const auto &line : QString::fromUtf8(core.readAllStandardOutput()).split(QLatin1Char('\n'))) {
            const auto colon = line.indexOf(QLatin1String(": "));
            if (colon <= 0) continue;
            const QString name = line.left(colon).trimmed();
            if (name == QLatin1String("sing-box") || name == QLatin1String("Xray-core") || name == QLatin1String("Go")) {
                parts << name + QLatin1Char(' ') + line.mid(colon + 2).trimmed();
            }
        }
        return parts.isEmpty() ? QStringLiteral("unknown") : parts.join(QStringLiteral(", "));
    }

    // The version of Crown and the kind of build: "1.2.0", "stable"/"preview"/"development", the architecture.
    void crownReportVersions(crown::RepairDevice &device) {
        const QString version = QStringLiteral(NKR_VERSION).trimmed();
        device.app = crownReportStd(version.isEmpty() ? QStringLiteral("development build") : version);
        const QString channel = version.isEmpty() ? QStringLiteral("development") : version.contains(QLatin1Char('-')) ? QStringLiteral("preview") : QStringLiteral("stable");
#ifdef QT_DEBUG
        const QString kind = QStringLiteral("debug");
#else
        const QString kind = QStringLiteral("release");
#endif
        device.build = crownReportStd(QStringLiteral("%1, %2, %3").arg(channel, QSysInfo::buildCpuArchitecture(), kind));
    }

    // Every profile's server and outbound, for the core to take their names and secrets (redact.ServerNames,
    // redact.SecretValues), and the subscription links of the groups.
    void crownReportProfiles(crown::RepairExportRequest &request) {
        const auto &profiles = Configs::dataManager->profilesRepo;
        const QList<int> ids = profiles->GetAllProfileIds();
        for (qsizetype first = 0; first < ids.size(); first += kCrownReportProfileBatch) {
            for (const auto &profile : profiles->GetProfileBatch(ids.mid(first, kCrownReportProfileBatch))) {
                if (profile == nullptr || profile->outbound == nullptr) continue;
                crown::RepairProfile item;
                item.server = crownReportStd(profile->outbound->GetAddress());
                item.outbound = crownReportStd(QJsonObject2QString(profile->outbound->ExportToJson(), true));
                request.profiles.push_back(std::move(item));
            }
        }
        QSet<QString> seen;
        const auto &groups = Configs::dataManager->groupsRepo;
        for (const int gid : groups->GetAllGroupIds()) {
            const auto group = groups->GetGroup(gid);
            if (group == nullptr) continue;
            const QString url = group->url.trimmed();
            if (url.isEmpty() || seen.contains(url)) continue;
            seen.insert(url);
            request.subscriptions.push_back(crownReportStd(url));
        }
    }

}

namespace Crown::Repair::Report {

    void NoteStartConfig(const QString &config) {
        auto &store = crownReportStartConfig();
        const qint64 now = QDateTime::currentSecsSinceEpoch();
        QMutexLocker lock(&store.mutex);
        auto &entries = store.entries;
        // A config is in effect until the next Start: an earlier one that ended before the window says nothing the
        // log still holds.
        while (entries.size() > 1 && entries[1].startedSecs + kCrownReportStopLogSecs < now - kLogWindowSecs) entries.removeFirst();
        // The same config again (a reconnection) takes no new slot: its values are the same.
        entries.removeIf([&config](const auto &entry) { return entry.config == config; });
        entries.append({now, config});
        while (entries.size() > kMaxStartConfigs) {
            entries.removeFirst();
            store.logFromSecs = std::max(store.logFromSecs, entries.constFirst().startedSecs + kCrownReportStopLogSecs + 1);
        }
    }

    qint64 LogFromSecs() {
        auto &store = crownReportStartConfig();
        QMutexLocker lock(&store.mutex);
        return store.logFromSecs;
    }

    QString LastStartConfig() {
        auto &store = crownReportStartConfig();
        QMutexLocker lock(&store.mutex);
        return store.entries.isEmpty() ? QString() : store.entries.constLast().config;
    }

    QStringList EarlierStartConfigs(qint64 nowSecs) {
        auto &store = crownReportStartConfig();
        QMutexLocker lock(&store.mutex);
        const auto &entries = store.entries;
        QStringList earlier;
        for (qsizetype i = 0; i + 1 < entries.size(); i++) {
            // In effect until entries[i + 1] started; the same config as the last one adds nothing.
            if (entries[i + 1].startedSecs + kCrownReportStopLogSecs < nowSecs - kLogWindowSecs || entries[i].config == entries.constLast().config) continue;
            if (!earlier.contains(entries[i].config)) earlier << entries[i].config;
        }
        return earlier;
    }

    QString LogTail(const QList<Logging::BufferedLine> &lines, qint64 nowSecs, qint64 fromSecs) {
        QStringList kept;
        for (const auto &line : lines) {
            if (line.time >= std::max(nowSecs - kLogWindowSecs, fromSecs)) kept << line.text;
        }
        return kept.isEmpty() ? QString() : kept.join(QLatin1Char('\n')) + QLatin1Char('\n');
    }

    crown::RepairExportRequest BuildRequest(const Run &run, const ClientState &state) {
        crown::RepairExportRequest request;
        request.results = run.results;
        if (run.verdict.has_value()) request.verdict = *run.verdict;

        crown::RepairDevice device;
        device.os = crownReportStd(QSysInfo::productType());
        device.os_version = crownReportStd(QStringLiteral("%1 (%2 %3)").arg(QSysInfo::prettyProductName(), QSysInfo::kernelType(), QSysInfo::kernelVersion()));
        crownReportVersions(device);
        device.core = crownReportStd(crownReportCoreVersion());
        device.network = crownReportStd(state.network.isEmpty() ? QStringLiteral("unknown") : state.network);
        if (!state.method.isEmpty()) device.state["method"] = crownReportStd(state.method);
        if (!state.mode.isEmpty()) device.state["mode"] = crownReportStd(state.mode);
        if (!state.vpn.isEmpty()) device.state["vpn"] = crownReportStd(state.vpn);
        if (run.demonstration) device.state["repair"] = "demonstration: no real checks ran";
        request.device = std::move(device);

        const qint64 now = QDateTime::currentSecsSinceEpoch();
        request.log = crownReportStd(LogTail(Logging::BufferedTail(kCrownReportLogLines).lines, now, LogFromSecs()));
        request.config = crownReportStd(LastStartConfig());
        for (const auto &config : EarlierStartConfigs(now)) request.earlier_configs.push_back(crownReportStd(config));
        crownReportProfiles(request);
        request.created_at_ms = run.endedAtMs > 0 ? run.endedAtMs : QDateTime::currentMSecsSinceEpoch();
        return request;
    }

    QString SafeFileName(const QString &coreName) {
        // The last part of a path, whichever separator the name uses.
        QString name = coreName.trimmed();
        const qsizetype slash = std::max(name.lastIndexOf(QLatin1Char('/')), name.lastIndexOf(QLatin1Char('\\')));
        if (slash >= 0) name = name.mid(slash + 1);
        QString safe;
        for (const QChar c : std::as_const(name)) {
            const bool allowed = (c >= QLatin1Char('a') && c <= QLatin1Char('z')) || (c >= QLatin1Char('A') && c <= QLatin1Char('Z')) ||
                                 (c >= QLatin1Char('0') && c <= QLatin1Char('9')) || c == QLatin1Char('-') || c == QLatin1Char('_') ||
                                 c == QLatin1Char('.');
            if (allowed) safe += c;
        }
        // No "..", no name of dots alone, no hidden file.
        while (safe.contains(QStringLiteral(".."))) safe.replace(QStringLiteral(".."), QStringLiteral("."));
        while (safe.startsWith(QLatin1Char('.'))) safe.remove(0, 1);
        if (safe.endsWith(QStringLiteral(".zip"), Qt::CaseInsensitive)) safe.chop(4);
        while (safe.endsWith(QLatin1Char('.'))) safe.chop(1);
        if (safe.isEmpty()) return QStringLiteral("crown-repair.zip");
        safe = safe.left(96);
        // A device name of Windows (CON, NUL, COM1…) is no file there, whatever its extension.
        static const QRegularExpression device(QStringLiteral("^(?:con|prn|aux|nul|com[0-9]|lpt[0-9])(?:\\.|$)"), QRegularExpression::CaseInsensitiveOption);
        if (device.match(safe).hasMatch()) safe.prepend(QStringLiteral("crown-"));
        return safe + QStringLiteral(".zip");
    }

}
