#pragma once

#include <QList>
#include <QObject>
#include <QString>

namespace Crown {

    // The «Режим трафика» of the simple interface (#41): «Умный» and «Белые списки» as routing profiles Crown manages
    // (ManagedRoutes), «Авто» (#33) on the routing profile of «Умный», and «Свои правила» when the routing in effect is
    // not one of them. The home card, the settings row and the tray (#45) read and change it here. A clean profile starts
    // in «Авто». Main thread only.
    class TrafficModes : public QObject {
        Q_OBJECT

    public:
        enum class Mode {
            Auto,       // «Авто»: «Умный» in an ordinary network, the whitelist rules where the core finds whitelists (AutoMode)
            Smart,      // «Умный»: Russian domains and IPs direct, the rest through the VPN
            Whitelist,  // «Белые списки»: everything through the VPN but the local and private networks
            Custom,     // «Свои правила»: a routing profile of the classic interface, or the server group's own one
        };

        struct Option {
            Mode mode;
            QString title;
            QString description;
        };

        // Created on the first call; Engine::host() must exist by then. On a clean profile it applies «Авто» right away
        // (an existing setup of the classic interface stays «Свои правила»), and at each start it updates «Умный»'s
        // content at most once a day (SmartRoute).
        static TrafficModes *instance();

        // The modes the user can choose, in the order of the mockup's MODES.
        QList<Option> options() const;
        // The mode in effect, «Свои правила» included; changed() when it changes.
        Mode current() const { return m_current; }
        // What the home card and the settings row say about a mode.
        static QString title(Mode mode);
        static QString description(Mode mode);

        // Puts a mode into effect (Auto, Smart or Whitelist): brings its routing profile back if it was deleted or edited
        // in the classic interface, drops the server group's own routing profile and makes the mode's profile the current
        // one (ConnectionManager::chooseRoute). With the VPN on that is a reconnection, «Переподключение…» on the button;
        // «Авто» ↔ «Умный» share the routing profile and switch in the core, without one (AutoMode). Refused while a
        // connection is being set up or stopped. replaceWhitelistServer (the hint outside the whitelist zone): a plain
        // server for whitelists that runs gives way to the choice «Авто» in the same reconnection. False with *error when
        // the mode could not be applied.
        bool select(Mode mode, QString *error = nullptr, bool replaceWhitelistServer = false);

        // Reads the routing in effect again: the classic interface does not report every switch of the routing profile.
        void refresh();

        // The managed routing profiles, -1 while missing. «Авто» (#33) runs on «Умный», «Авто · белые списки» (#32) on the
        // whitelist profile.
        static int SmartRouteId();
        static int WhitelistRouteId();
        // Create or restore them (ManagedRoutes::Ensure); -1 with *error on failure.
        static int EnsureSmartRoute(QString *error = nullptr);
        static int EnsureWhitelistRoute(QString *error = nullptr);

        // The routing profile in effect for the server Crown would run, against the managed ones; autoChosen: the stored
        // mode is «Авто», which runs on the routing profile of «Умный». Pure, for tests.
        static Mode Resolve(int effectiveRouteId, int smartRouteId, int whitelistRouteId, bool autoChosen = false);

        // CrownSettings keys: the mode last chosen ("auto" / "smart" / "whitelist"; "custom" when the first start found
        // routing of the classic interface and kept it; absent until then) and the ids of the managed routing profiles.
        static const QString ModeKey;
        static const QString SmartRouteKey;
        static const QString WhitelistRouteKey;

    signals:
        void changed();

    private:
        explicit TrafficModes(QObject *parent = nullptr);
        void start();
        // A clean profile gets «Авто»; routing set up in the classic interface before stays «Свои правила».
        void applyFirstMode();
        // A start or stop in flight: select() waits for it.
        static bool Busy();
        // Throne's fresh routing: its one default routing profile, no group with its own.
        static bool Untouched();
        void onSmartLinkChanged(const QString &previousLink);

        Mode m_current = Mode::Smart;
    };

}
