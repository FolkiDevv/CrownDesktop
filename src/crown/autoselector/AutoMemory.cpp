#include "src/crown/autoselector/AutoMemory.h"

#include <QByteArray>
#include <QDir>
#include <QTimer>

#include <atomic>
#include <mutex>

#include "include/api/RPC.h"
#include "include/crown/api/CrownApi.h"
#include "include/crown/api/CrownTelemetryApi.h"
#include "include/global/Utils.hpp"
#include "src/crown/CrownSettings.h"
#include "src/crown/autoselector/MemoryFile.h"
#include "src/crown/connection/ConnectionModel.h"

namespace {

    // About how much a client that is killed loses of what the core learned: a query that fails or is late costs more. The
    // core itself notes good work every few minutes only.
    constexpr int kCrownMemoryKeepMs = 15 * 1000;

    struct CrownMemoryState {
        // The switch, for the start path on its worker threads.
        std::atomic<bool> enabled{false};
        // The core took the last Start with the memory.
        std::atomic<bool> running{false};
        // One question to the core at a time: a slower answer never writes an older memory over a newer one.
        std::mutex asking;
        // The file and what is below. Never held over a call to the core: a Start waits for it.
        std::mutex access;
        QString path;
        // The core's revision that the file holds; 0 asks for everything: a restarted core counts anew.
        qint64 revision = 0;
        // Counts the Starts that took the file: an answer from before one is of the core before it.
        int starts = 0;
    };

    CrownMemoryState &crownMemory() {
        // Never destroyed: a thread of keep() may outlive main().
        static auto *state = new CrownMemoryState;
        return *state;
    }

}

namespace Crown::AutoSelector {

    AutoMemory *AutoMemory::instance() {
        // Never destroyed, as the connection model it follows.
        static auto *memory = new AutoMemory;
        return memory;
    }

    bool AutoMemory::Enabled() {
        return CrownSettings::instance()->boolValue(QString::fromLatin1(Key), true);
    }

    bool AutoMemory::Running() {
        return crownMemory().running.load();
    }

    AutoMemory::AutoMemory(QObject *parent) : QObject(parent), m_timer(new QTimer(this)) {
        auto &state = crownMemory();
        {
            std::lock_guard lock(state.access);
            state.path = QDir::current().absoluteFilePath(QString::fromLatin1(StoragePath));
        }
        state.enabled = Enabled();
        connect(CrownSettings::instance(), &CrownSettings::changed, this, [](const QString &key) {
            if (key == QLatin1String(Key)) crownMemory().enabled = Enabled();
        });
        m_timer->setInterval(kCrownMemoryKeepMs);
        connect(m_timer, &QTimer::timeout, this, &AutoMemory::keep);
        connect(ConnectionModel::instance(), &ConnectionModel::phaseChanged, this, &AutoMemory::onPhase);
        onPhase();
    }

    void AutoMemory::PrepareStart(crown::PrepareStartRequest &request) {
        auto &state = crownMemory();
        const bool learning = state.enabled.load();
        state.running = false; // until Started
        request.auto_learning = learning;
        if (!learning) return;
        std::lock_guard lock(state.access);
        state.revision = 0;
        state.starts++;
        if (const auto kept = MemoryFile::Read(state.path); !kept.isEmpty()) request.auto_memory = Crown::API::Telemetry::ToBytes(kept);
    }

    void AutoMemory::Started(const crown::PrepareStartRequest &request) {
        crownMemory().running = request.auto_learning.value_or(false);
    }

    void AutoMemory::onPhase() {
        const bool connected = ConnectionModel::instance()->phase() == ConnectionModel::Phase::Protected;
        if (connected == m_connected) return;
        m_connected = connected;
        if (connected) {
            m_timer->start();
            return;
        }
        m_timer->stop();
        // The core keeps its memory over a Stop: the last seconds of this connection too.
        keep();
    }

    void AutoMemory::keep() {
        if (!Running()) return;
        runOnNewThread([] {
            auto &state = crownMemory();
            std::lock_guard asking(state.asking);
            qint64 revision = 0;
            int starts = 0;
            {
                std::lock_guard lock(state.access);
                revision = state.revision;
                starts = state.starts;
            }
            bool ok = false;
            const auto reply = Crown::API::QueryAutoMemory(::API::defaultClient, &ok, revision);
            // Without an answer the core is stopping or gone; the next connection gives it the file again.
            if (!ok) return;
            std::lock_guard lock(state.access);
            if (state.starts != starts) return;
            QString error;
            if (!MemoryFile::Write(state.path, Crown::API::Telemetry::FromBytes(reply.memory), &error)) {
                MW_show_log(QStringLiteral("[Crown] What «Auto» learned was not written: %1").arg(error));
                return;
            }
            state.revision = reply.revision.value_or(0);
        });
    }

}
