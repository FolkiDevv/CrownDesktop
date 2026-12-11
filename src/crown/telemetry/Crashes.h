#pragma once

#include <functional>

#include <QByteArray>
#include <QElapsedTimer>
#include <QString>
#include <QStringList>

namespace API {
    class Client;
}

// Crashes of the client and of the core for telemetry (FolkiDevv/CrownDesktop#102): the GUI and CoreSupervisor write
// crash files into the crash folder (src/crown/telemetry/CrashFolder.h), and once the core knows the device they go to
// it as CrownTelemetryReportCrash (#99 makes crash events of them). The files are written whether telemetry is on or
// not (they help with local debugging too) and are sent only while it is on; at most 10 are kept.
namespace Crown::Telemetry::Crashes {
    // GUI main thread, right after logging started (the crash folder exists): this process's record id, the folder's
    // pruning, the record handler of POSIX signals (Windows: the filter of src/sys/windows/MiniDump.cpp writes it).
    // A test build (CROWN_TELEMETRY_TEST_HOOKS) also reads --crown-test-crash from arguments.
    void Start(const QString &crashDir, const QStringList &arguments);

    // After a successful CrownTelemetrySetDevice of a core process (#103 calls it after each one): with telemetry on
    // (enabled) the crash files go to the core, oldest first, each deleted once the core took it. An answer
    // "telemetry: not ready" or a failed call keeps it and the rest for the next time; a file the core refuses goes.
    // Runs on a worker thread; a call while one runs does nothing. stillCurrent, when given, is asked before each file:
    // false (the core process changed, its successor not yet given the device) keeps that file and the rest.
    void OnDeviceSet(::API::Client *client, bool enabled, std::function<bool()> stillCurrent = {});

    // The stderr of one core process, kept from its first panic line ("panic:", "fatal error:", "Core panicked:"),
    // at most 64 KiB. CoreSupervisor feeds it on the thread of the process.
    class CoreCrashTail {
    public:
        // The process of generation gen is running.
        void started(quint64 gen);
        void feed(quint64 gen, const QByteArray &chunk);
        // Generation gen exited with exitCode (-1 for a crash exit): a failed exit within 10 s of a panic line saves the
        // tail as core-crash-<id>.txt in the crash folder (GUI only: Start sets the folder). Returns whether it did.
        bool exited(quint64 gen, int exitCode);

    private:
        void reset(quint64 gen);

        quint64 m_gen = 0;
        QByteArray m_partial;
        QByteArray m_tail;
        bool m_panicked = false;
        QElapsedTimer m_running;
        QElapsedTimer m_panicAt;
    };
} // namespace Crown::Telemetry::Crashes
