#include "src/crown/telemetry/Crashes.h"

#include <atomic>

#include <QDateTime>
#include <QFile>
#include <QMutex>
#include <QMutexLocker>
#include <QRegularExpression>
#include <QUuid>

#ifdef Q_OS_UNIX
#include <sys/stat.h>
#include <unistd.h>
#endif

#include "NkrVersion.h"
#include "include/crown/api/CrownTelemetryApi.h"
#include "include/global/Logger.hpp"
#include "include/global/Utils.hpp"
#include "src/crown/telemetry/CrashFolder.h"
#include "src/crown/telemetry/CrashRecord.h"

#ifdef CROWN_TELEMETRY_TEST_HOOKS
#include <exception>

#include <QTimer>

#include "include/api/RPC.h"
#include "include/engine/EngineHost.h"
#include "include/engine/supervisor/CoreSupervisor.h"
#endif

namespace Crown::Telemetry::Crashes {
    namespace {
        // The core's answer of a method whose task is not merged yet (core/crown/api TelemetryNotReady).
        const QString kNotReady = QStringLiteral("telemetry: not ready");
        // A stderr line is looked at up to this length; a longer one is no panic line.
        constexpr qsizetype kCrashesLineCap = 4096;

        // A core that panicked exits right after its traces; a panic line long before the exit is no crash of it (a
        // subprocess's line passed through, a recovered panic).
        constexpr qint64 kCrashesPanicExitWindowMs = 10000;

        std::atomic<bool> g_sending{false};

        // The crash folder, set once by Start before any core runs; empty when this process keeps no crash files (a
        // headless run, or a folder that is another user's symbolic link).
        QString g_dir;

        QString crashesDir() { return g_dir; }

        // Logging::Init keeps CrashDir() when it is another user's symbolic link and only skips its own pruning there;
        // the crash files must not be read, written or deleted behind such a link.
        bool crashesForeignLink(const QString &path) {
#ifdef Q_OS_UNIX
            struct stat st{};
            if (::lstat(QFile::encodeName(path).constData(), &st) != 0 || !S_ISLNK(st.st_mode)) return false;
            return st.st_uid != ::geteuid() && st.st_uid != 0;
#else
            Q_UNUSED(path)
            return false;
#endif
        }

        // Counted and stored under one lock: the drain and the core's exit run on different threads.
        void crashesUpdateRoom(const CrashFolder &folder) {
            static QMutex mutex;
            QMutexLocker lock(&mutex);
            CrashRecord::SetRoom(folder.hasRoom());
        }

        // Whether the error is the core's own answer, not a failed call (src/crown/api/CrownCall.h words those).
        bool crashesCoreAnswered(const QString &error) {
            return !error.isEmpty() && !error.startsWith(QLatin1String("IPC call ")) &&
                   !error.startsWith(QLatin1String("the core is not running")) && !error.startsWith(QLatin1String("malformed "));
        }

        bool crashesIsPanicLine(QByteArray line) {
            if (line.endsWith('\r')) line.chop(1);
            static const QRegularExpression goLogStamp(QStringLiteral(R"(^\d{4}/\d{2}/\d{2} \d{2}:\d{2}:\d{2}(\.\d+)? )"));
            QString text = QString::fromUtf8(line);
            text.remove(goLogStamp);
            return text.startsWith(QLatin1String("panic:")) || text.startsWith(QLatin1String("fatal error:")) ||
                   text.startsWith(QLatin1String("Core panicked:"));
        }

#ifdef CROWN_TELEMETRY_TEST_HOOKS
        // A test build only: --crown-test-crash[=segv|abort|terminate] crashes the GUI 3 s after the start, and
        // --crown-test-send-crashes sends the crash files at every core connection as if SetDevice had said "on"
        // (without waiting for a SetDevice that turns telemetry on).
        void crashesInstallTestHooks(const QStringList &arguments) {
            for (const auto &argument : arguments) {
                if (argument != QLatin1String("--crown-test-crash") && !argument.startsWith(QLatin1String("--crown-test-crash=")))
                    continue;
                const QString mode = argument.section(u'=', 1);
                LOG_WARN(QStringLiteral("test build: crashing in 3 s (%1)").arg(mode.isEmpty() ? QStringLiteral("segv") : mode));
                QTimer::singleShot(3000, [mode] {
                    if (mode == QLatin1String("abort")) qFatal("crown test crash");
                    if (mode == QLatin1String("terminate")) std::terminate();
                    // A pointer the compiler cannot see is null: a plain null store compiles to a trap, not a fault.
                    static int *volatile null = nullptr;
                    *null = 1;
                });
            }
            if (arguments.contains(QStringLiteral("--crown-test-send-crashes"))) {
                QTimer::singleShot(0, [] {
                    auto *host = Engine::host();
                    if (host == nullptr || host->supervisor() == nullptr) return;
                    QObject::connect(host->supervisor(), &Engine::CoreSupervisor::rpcConnected, host->supervisor(), [] {
                        LOG_WARN(QStringLiteral("test build: sending the crash files without SetDevice"));
                        OnDeviceSet(::API::defaultClient, true);
                    });
                });
            }
        }
#endif
    } // namespace

    void Start(const QString &crashDir, const QStringList &arguments) {
        static QByteArray id;
        static QByteArray version;
        id = QUuid::createUuid().toString(QUuid::WithoutBraces).toLatin1();
        version = QByteArrayLiteral(NKR_VERSION).trimmed();
        CrashRecord::Prepare(id.constData(), version.constData());
        if (crashDir.isEmpty()) return;
        if (crashesForeignLink(crashDir)) {
            LOG_WARN(crashDir + " is a symbolic link of another user; no crash files are kept");
            return;
        }
        g_dir = crashDir;

        const CrashFolder folder(crashDir);
        folder.prune(QDateTime::currentMSecsSinceEpoch());
        crashesUpdateRoom(folder);
#ifndef _WIN32
        if (!CrashRecord::ArmPosix(crashDir.toLocal8Bit().constData())) LOG_WARN("the crash record handler is not installed");
#endif
        const int pending = folder.count();
        if (pending > 0) LOG_INFO(QStringLiteral("crash files waiting for telemetry: %1").arg(pending));
#ifdef CROWN_TELEMETRY_TEST_HOOKS
        crashesInstallTestHooks(arguments);
#else
        Q_UNUSED(arguments)
#endif
    }

    void OnDeviceSet(::API::Client *client, bool enabled, std::function<bool()> stillCurrent) {
        if (!enabled || client == nullptr || crashesDir().isEmpty()) return;
        if (g_sending.exchange(true)) return;
        runOnNewThread([client, stillCurrent = std::move(stillCurrent)] {
            const CrashFolder folder(crashesDir());
            const int sent = folder.drain([client, &stillCurrent](const CrashFolder::Entry &entry) {
                if (!entry.valid) {
                    LOG_WARN(QStringLiteral("crash file %1 is broken, dropped").arg(entry.fileName));
                    return CrashFolder::Take::Done;
                }
                // A new core process takes events only after its own RestoreState and SetDevice.
                if (stillCurrent && !stillCurrent()) {
                    LOG_INFO(QStringLiteral("crash file %1 kept for later: the core changed").arg(entry.fileName));
                    return CrashFolder::Take::Keep;
                }
                crown::TelemetryReportCrashRequest request;
                request.source = entry.source.toStdString();
                request.payload = API::Telemetry::ToBytes(entry.payload);
                if (entry.source == QLatin1String("core_stderr")) request.exit_code = entry.exitCode;
                request.uptime_s = entry.uptimeS;
                bool ok = false;
                QString error;
                const QString eventId = API::Telemetry::ReportCrash(client, &ok, request, &error);
                if (ok) {
                    LOG_INFO(QStringLiteral("crash file %1 sent to telemetry: %2")
                                 .arg(entry.fileName, eventId.isEmpty() ? QStringLiteral("no event") : "event " + eventId));
                    return CrashFolder::Take::Done;
                }
                if (!crashesCoreAnswered(error) || error.contains(kNotReady)) {
                    LOG_INFO(QStringLiteral("crash file %1 kept for later: %2").arg(entry.fileName, error));
                    return CrashFolder::Take::Keep;
                }
                LOG_WARN(QStringLiteral("crash file %1 refused by the core, dropped: %2").arg(entry.fileName, error));
                return CrashFolder::Take::Done;
            });
            crashesUpdateRoom(folder);
            if (sent > 0) LOG_INFO(QStringLiteral("crash files handled: %1").arg(sent));
            g_sending.store(false);
        });
    }

    void CoreCrashTail::reset(quint64 gen) {
        m_gen = gen;
        m_partial.clear();
        m_tail.clear();
        m_panicked = false;
        m_running.invalidate();
        m_panicAt.invalidate();
    }

    void CoreCrashTail::started(quint64 gen) {
        if (gen != m_gen) reset(gen);
        m_running.start();
    }

    void CoreCrashTail::feed(quint64 gen, const QByteArray &chunk) {
        if (gen != m_gen) reset(gen);
        if (m_panicked && m_panicAt.elapsed() > kCrashesPanicExitWindowMs) {
            // The core outlived that line: it was no crash. Look for the next one.
            m_panicked = false;
            m_tail.clear();
            m_partial.clear();
            m_panicAt.invalidate();
        }
        if (m_panicked) {
            if (m_tail.size() < CrashFolder::kMaxPayloadBytes) m_tail += chunk.left(CrashFolder::kMaxPayloadBytes - m_tail.size());
            return;
        }
        m_partial += chunk;
        qsizetype from = 0;
        for (qsizetype end = m_partial.indexOf('\n'); end >= 0; end = m_partial.indexOf('\n', from)) {
            if (crashesIsPanicLine(m_partial.mid(from, end - from))) {
                m_panicked = true;
                m_panicAt.start();
                m_tail = m_partial.mid(from).left(CrashFolder::kMaxPayloadBytes);
                m_partial.clear();
                return;
            }
            from = end + 1;
        }
        m_partial.remove(0, from);
        if (m_partial.size() > kCrashesLineCap) m_partial.clear();
    }

    bool CoreCrashTail::exited(quint64 gen, int exitCode) {
        if (gen != m_gen) return false;
        if (!m_panicked && !m_partial.isEmpty() && crashesIsPanicLine(m_partial)) {
            m_panicked = true;
            m_panicAt.start();
            m_tail = m_partial;
        }
        // Only a failed exit soon after the panic line is the panic's crash: a clean stop, or a core that kept running
        // long after the line, saves nothing (and nothing it logged later).
        const bool panicked = m_panicked && exitCode != 0 && m_panicAt.isValid() && m_panicAt.elapsed() <= kCrashesPanicExitWindowMs;
        const QByteArray tail = m_tail;
        const qint64 uptimeS = m_running.isValid() ? m_running.elapsed() / 1000 : 0;
        reset(0);
        const QString dir = crashesDir();
        if (!panicked || dir.isEmpty()) return false;
        const CrashFolder folder(dir);
        QString id;
        const bool written = folder.writeCoreCrash(tail, exitCode, uptimeS, QDateTime::currentMSecsSinceEpoch(), &id);
        if (written) LOG_INFO(QStringLiteral("core crash saved for telemetry: core-crash-%1.txt").arg(id));
        else LOG_WARN("core crash not saved for telemetry: the crash folder is full or not writable");
        crashesUpdateRoom(folder);
        return written;
    }
} // namespace Crown::Telemetry::Crashes
