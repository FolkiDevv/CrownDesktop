#pragma once

#include <memory>

#include <QObject>
#include <QString>

#ifndef Q_MOC_RUN
#include <core/crown/api/crown.pb.h>
#endif

class QTimer;

namespace Configs {
    class BuildConfigResult;
    class Profile;
    struct RouteRuleOrigin;
}

namespace Crown {

    // The traffic mode «Авто» through the core (#33, ADR 0003). The core's «Авто» watcher (core/crown/auto) checks the
    // network and switches the running core between the rules of «Умный» and the whitelist rules by its clash mode, with
    // no restart. The client only gives it its inputs and shows what it found:
    // - the session: CrownSetSession(true) when a Start begins, before its config is built, and again right before the
    //   Start (a Stop before it ended the session); false once the connection is off;
    // - the traffic mode the user chose and whether a plain server for whitelists runs (CrownSetTrafficMode), and a check
    //   when the user chooses «Авто» or a configuration for whitelists (CrownCheckNetwork);
    // - the overlay: a config built with the managed «Умный» routing profile carries the whitelist rules
    //   (CrownPrepareStart overlay), whatever the mode, so «Авто» ↔ «Умный» never rebuilds;
    // - the state (CrownQueryAutoState), polled at the pace of the auto-selector monitor: the home's mode card, the
    //   tray and the hint outside the whitelist zone read it here.
    class AutoMode : public QObject {
        Q_OBJECT

    public:
        // Main thread; created by Ui::Install, after the traffic modes.
        static AutoMode *instance();

        // What the client tells the core, kept for the start path on its worker threads.
        struct Inputs {
            // "auto", "smart", "whitelist"; "" for «Свои правила» or before a mode was ever chosen.
            QString mode;
            qint64 revision = 0;
            bool whitelistServerSelected = false;
            // The managed «Умный» routing profile, -1 while missing: a config built with it gets the overlay.
            int smartRouteId = -1;
        };
        // Any thread.
        static Inputs CurrentInputs();

        // Main thread: profile is a plain server for whitelists (traffic-modes «Проверка сети при настройках для белых
        // списков»): not an auto-selector, whose «Авто» follows the network by itself, and named by the core's tier
        // filter of the servers for whitelists (CheckConfig::WhitelistTierPattern, from CrownGetCheckConfig).
        static bool PlainWhitelistServer(const std::shared_ptr<Configs::Profile> &profile);

        // A worker of the start, blocking (never the main thread): the traffic mode and CrownSetSession(true), in the queue of
        // the other calls to the watcher. A core that does not answer only logs.
        static void StartSession(const char *when);
        // Any thread, blocking: the inputs and the overlay for this Start, for StartPrepare. Sends the session and the
        // traffic mode again; fills the overlay fields of request when result was built with the managed «Умный».
        // True when request carries the overlay.
        static bool PrepareStart(crown::PrepareStartRequest &request, const Configs::BuildConfigResult &result);
        // After the core took the overlay: two origins named «Белые списки» at the overlay's place in route.rules, so the
        // route tester names its rules.
        static void NoteOverlay(Configs::BuildConfigResult &result, int routeIndex);

        // The place of the overlay in a built config (pure, for tests): the first rule of the routing profile in
        // route.rules (after the generator's head rules), -1 when the origins do not describe route.rules.
        static int OverlayRouteIndex(const QList<Configs::RouteRuleOrigin> &origins, int routeRules);
        // dns.rules: the generator's mark of the profile's first DNS rule, or after every rule (a custom DNS object);
        // -1 when out of range.
        static int OverlayDnsIndex(int profileDnsRuleIndex, int dnsRules);

        // What the watcher says, for the mode card and the tray.
        enum class Finding {
            None,       // no session, no state, or the core does not answer
            Checking,   // a check runs and nothing was found in this network yet
            Normal,     // an ordinary network: the rules of «Умный»
            Whitelist,  // whitelists found: the whitelist rules run
            NoInternet, // the last check found no internet
        };
        Finding finding() const;

        // The hint outside the whitelist zone (traffic-modes «Подсказка вне зоны белых списков»): what of the
        // configuration is for whitelists while the core warns, None without a warning.
        enum class ZoneWarning { None, Mode, Server };
        ZoneWarning zoneWarning() const;
        // The network the warning is about (a new one is a new warning), 0 for none.
        quint64 zoneNetwork() const;
        // The core answered the last poll of this connection.
        bool hasState() const { return m_hasState; }
        // While the core routes by the whitelist rules through its copy of «Авто» with the servers for whitelists first
        // (core/crown/overlay), the copy's tag: its selected member is the server then. Empty otherwise.
        QString whitelistSelector() const;

        // Main thread: the user chose a traffic mode or a server. The core gets the new inputs now, and a check when the
        // choice is «Авто» (chooseAuto) or a configuration for whitelists. Calls on one turn of the event loop are one.
        void afterChoice(bool chooseAuto);

        // The hint's two actions: mode («Авто» or «Умный») becomes the traffic mode, and a plain server for whitelists
        // gives way to «Авто». False with *error when that could not be applied.
        bool leaveWhitelists(bool autoMode, QString *error = nullptr);

        // The poll steps: fast while a window shows the state or a check or a start runs, slow otherwise (the
        // auto-selector monitor's, autoselector/PollPacer.h).
        static constexpr int kFastPollMs = 2000;
        static constexpr int kSlowPollMs = 10000;

    signals:
        // finding(), zoneWarning() or the state behind them changed.
        void stateChanged();

    private:
        explicit AutoMode(QObject *parent = nullptr);

        // Reads the inputs on the main thread; a change goes to the core (in order, on the serial worker).
        void pushInputs(bool userChoice);
        void flushChoice();
        void poll();
        void schedulePoll(int delayMs);
        // connected: the poll was asked while the connection ran (Protected).
        void applyState(bool ok, const crown::AutoState &state, bool connected);
        void onPhase();

        QTimer *m_pollTimer;
        bool m_polling = false;
        bool m_hasState = false;
        crown::AutoState m_state;
        bool m_choicePending = false;
        bool m_checkPending = false;
        // The connection was on: its end ends the session.
        bool m_wasOn = false;
        // The connection turned Protected and its first answer is still to come.
        bool m_freshConnection = false;
    };

}
