#pragma once

#include <atomic>
#include <functional>
#include <memory>

#include <QObject>
#include <QSet>

#include "src/crown/servers/ServerRounds.h"

class QTimer;

namespace Crown::Servers {

    // The warm pings of «Серверы» (simple-ui spec «Фоновая проверка серверов»), as Crown for Android's ServersViewModel
    // runs them, over the engine's TestRunner::runUrlTests (results land in Profile::latency / latency_at):
    // - only while the section is on screen (setVisible); hidden for kHideStopMs, its own session stops. A session the
    //   user or an auto-selector started is never stopped, and while one runs no round starts;
    // - a round (RoundPlan::Round, at most 150 servers) when the section shows, at most every kIntervalMs; while it stays
    //   shown, a new one once the last is kRefreshRoundMs old;
    // - within the interval, rows that come into view (rowShown) are tested if the last round left them out; rows shown
    //   within kShownDelayMs go together;
    // - while a session of this section runs, its servers without a result yet show «…» (isTesting).
    // Main thread. The last round is kept in memory only: a restart may run a new one at once.
    class WarmPings : public QObject {
        Q_OBJECT

    public:
        static constexpr qint64 kIntervalMs = 2 * 60 * 1000;
        static constexpr qint64 kRefreshRoundMs = 5 * 60 * 1000;
        // While shown, the list is read again this often, so results grown too old go.
        static constexpr int kRefreshMs = 60 * 1000;
        static constexpr int kHideStopMs = 5000;
        static constexpr int kShownDelayMs = 1000;

        // sections: the list as the screen shows it now.
        explicit WarmPings(std::function<ServerSections()> sections, QObject *parent = nullptr);

        void setVisible(bool visible);
        bool isVisible() const { return m_visible; }

        // A server row came into view (a country opened, the list scrolled).
        void rowShown(int profileId);

        // «Проверить задержку» of one server: the user's own check, not stopped when the section hides. False while
        // another check runs.
        bool testNow(int profileId);

        // «…» instead of the ping.
        bool isTesting(int profileId) const { return m_testing.contains(profileId); }
        bool running() const { return m_session != Session::None; }

    signals:
        // A result came in (live, before the session ends); latency as Profile::latency.
        void resultArrived(int profileId, int latency);
        // The set of «…» rows changed.
        void testingChanged();
        // A session ended or the list should be read again (results grew old).
        void reloadWanted();

    private:
        enum class Session { None, Round, User };

        void startRound();
        bool startSession(Session kind, const QList<int> &ids);
        void onFinished(quint64 gen);
        void stopOwn();
        void tick();

        std::function<ServerSections()> m_sections;
        bool m_visible = false;
        Session m_session = Session::None;
        quint64 m_gen = 0;
        QList<int> m_sessionIds;
        QSet<int> m_results;
        QSet<int> m_testing;
        RoundRecord m_record;
        bool m_recordValid = false;
        bool m_testAgain = false;
        // This section stopped its running session.
        bool m_stopped = false;
        // Set on the test thread when this section's session finished: the runner may already serve another one. The
        // runner frees itself just before it calls back, so a stop in that moment can still reach the next session;
        // closing that needs a hook in the engine.
        std::shared_ptr<std::atomic_bool> m_sessionDone;
        // Rows asked for, and those asked for since the last full round.
        QList<int> m_wanted;
        QSet<int> m_shownAsked;
        QTimer *m_hideTimer;
        QTimer *m_shownTimer;
        QTimer *m_tickTimer;
    };

}
