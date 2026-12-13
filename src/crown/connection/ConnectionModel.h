#pragma once

#include <functional>
#include <memory>
#include <optional>

#include <QElapsedTimer>
#include <QObject>
#include <QString>

#include "include/engine/EngineTypes.h"
#include "src/crown/connection/ServerHealth.h"

class QTimer;

namespace Configs {
    class Profile;
}

namespace Crown {

    // The connection as the simple interface shows it (#36): the phase of the connect button, the connection time, the
    // speed and the problem of the home screen. It sits on Throne's engine (Engine::host()->connection(), stats(),
    // tests(), supervisor()) and changes none of its behaviour. The tray (#42), the servers (#40) and the traffic modes
    // (#41) use it too. Main thread only.
    class ConnectionModel : public QObject {
        Q_OBJECT

    public:
        enum class Phase {
            Off,            // «VPN выключен»
            Connecting,     // «Подключение…»: the button cancels
            Protected,      // «Защищено», with the connection time and the speed
            Reconnecting,   // «Переподключение…»: a restart Crown began (a new server or traffic mode)
            Disconnecting,  // «Отключение…»: a stop asked for here is still running
        };

        enum class Problem {
            None,
            ServerNotResponding,  // connected, but the URL tests of the running server (an auto selector's pick) fail, or
                                  // the running auto selector reports that none of its servers answers
            ConnectionLost,       // the core stopped by itself while connected
            StartFailed,          // the last start failed; problemText() is its error
        };

        // Created on the first call; Engine::host() must exist by then.
        static ConnectionModel *instance();

        Phase phase() const { return m_phase; }
        // In these phases the button stops (or cancels); in Off it connects; in Disconnecting it waits.
        bool buttonStops() const;

        Problem problem() const;
        // While true the home screen shows the problem banner, so the subscription messages (#44) stay hidden and the
        // tray (#42) shows its «problem» icon.
        bool hasProblem() const { return problem() != Problem::None; }
        // Protected, and the running auto selector reports that none of its servers answers (hidden banner or not): the
        // home screen shows no ping of its pick then. targetChanged when it changes.
        bool autoExhausted() const { return m_autoExhausted; }
        // ServerNotResponding: the server's name (for an auto selector its pick's; empty while it has none). StartFailed:
        // the error.
        QString problemText() const;

        // Since the connection became protected; 0 outside Protected and Reconnecting.
        qint64 connectedMs() const;

        // Bytes per second through the running core; false until the first sample of a run.
        bool hasRates() const { return m_hasRates; }
        double downRate() const { return m_down; }
        double upRate() const { return m_up; }

        // Any profile at all; without one the button leads to «Добавить».
        bool hasServers() const { return m_hasServers; }
        // The running profile, else the one connectNow() would start: the choice of «Серверы» (Servers::ServerChoice,
        // #40) once its selector exists, else the engine's resolveLastProfile() (resume target, last, remember_id), else
        // the first profile. connectNow() makes the chosen selector first.
        std::shared_ptr<Configs::Profile> targetProfile() const;

        // The connect button: connects in Off, stops or cancels in Connecting, Protected and Reconnecting.
        void toggle();
        void connectNow();
        void disconnectNow();
        // Starts profileId in place of the running one and shows «Переподключение…» until it runs.
        void reconnect(int profileId);
        // A restart Crown asks the engine for through a call that takes a start serial (#41: ConnectionManager::chooseRoute
        // with a new routing profile): «Переподключение…» until it runs, as reconnect(). `restart` gets the serial and
        // returns whether the engine started anything; false (the VPN is off) leaves the phase as it was.
        bool reconnectThrough(const std::function<bool(quint64 serial)> &restart);
        // The server of the simple interface (#91: «Починка» switches it and puts it back; #40 takes this over): in place
        // of the running one through reconnect(); while off (or turning off), the target of the next connect, and the
        // resume target when one is set.
        void selectServer(int profileId);
        // «Скрыть»: hides «Сервер … перестал отвечать» until a check succeeds again, or clears a start error.
        void dismissProblem();
        // The server checks run only while the home screen is on screen. An auto selector's own report that none of its
        // servers answers counts without them, so the tray shows it with the window hidden too; while it counts, the checks
        // run with the window hidden as well, so the first answer ends it.
        void setHomeVisible(bool visible);

        // `m:ss`, from an hour on `h:mm:ss`.
        static QString formatDuration(qint64 ms);
        // «1,2 МБ/с», «180 КБ/с».
        static QString formatRate(double bytesPerSecond);

        // The server checks, as in Crown for Android (HomeViewModel): the first one 2 s after the home screen shows a
        // protected connection, then every 30 s, every 10 s after a failure; the banner after 2 failures in a row. An auto
        // selector is checked through its pick (ServerHealth::CheckedId): the engine does not URL-test a selector.
        static constexpr int kFirstCheckMs = 2000;
        static constexpr int kCheckIntervalMs = 30000;
        static constexpr int kCheckRetryMs = 10000;
        static constexpr int kFailuresForBanner = ServerHealth::kFailuresForBanner;
        // A core exit this soon after the connection dropped by itself still counts as its cause.
        static constexpr int kLossWindowMs = 5000;

    signals:
        void phaseChanged();
        void problemChanged();
        void ratesChanged();
        // targetProfile() or its values (name, ping) may have changed; hasServers() too.
        void targetChanged();

    private:
        explicit ConnectionModel(QObject *parent = nullptr);

        void onState(Engine::ConnectionState state);
        void start(int profileId);
        void onStartFinished(quint64 serial, Engine::StartOutcome outcome, const QString &error);
        void onCoreExited();
        void setPhase(Phase phase);
        void refreshServers();
        void updateChecks();
        void runCheck();
        void onCheckDone(quint64 gen, int profileId, std::optional<int> latency);
        // What the auto selector monitor reports now.
        static ServerHealth::SelectorState selectorState();
        // The profile the checks test; null while there is none (a selector without a pick).
        std::shared_ptr<Configs::Profile> checkedProfile() const;
        // While protected: whether the running auto selector is exhausted (the monitor polled, or the phase changed).
        void refreshAutoExhausted();
        void clearRates();
        static QString startErrorText(Engine::StartOutcome outcome, const QString &error);

        Phase m_phase = Phase::Off;
        Engine::ConnectionState m_state = Engine::ConnectionState::Idle;
        // A stop asked for here; cleared once the engine is idle.
        bool m_userStopping = false;
        // reconnect() ran and its profile does not run yet.
        bool m_reconnecting = false;
        // The serial of the start asked for here until its startFinished; the engine may hold it while idle.
        quint64 m_pendingSerial = 0;
        // The profile being started, so the screen names it before it runs.
        int m_startingId = -1;
        // selectServer() while off: the target of the next connect, until a start.
        int m_selectedId = -1;
        QElapsedTimer m_since;
        // When the connection last dropped without a stop asked for here.
        QElapsedTimer m_droppedAt;

        bool m_lost = false;
        QString m_startError;
        int m_failures = 0;
        bool m_serverProblemHidden = false;
        // While protected: the running auto selector reports that none of its servers answers (#192), and no check of
        // its pick answered since (m_exhaustedGate).
        bool m_autoExhausted = false;
        ServerHealth::ExhaustedGate m_exhaustedGate;
        // The pick the banner named while m_autoExhausted; -1 for none.
        int m_exhaustedPickId = -1;
        QString m_serverName;

        bool m_homeVisible = false;
        bool m_checksRunning = false;
        quint64 m_checkGen = 0;
        QTimer *m_checkTimer;

        bool m_hasRates = false;
        double m_down = 0;
        double m_up = 0;

        bool m_hasServers = false;
    };

}
