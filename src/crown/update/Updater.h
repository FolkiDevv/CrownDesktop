#pragma once

#include <optional>
#include "src/crown/update/Prefetch.h"
#include <memory>

#include <QObject>
#include <QString>

class QTimer;

// Crown's updates (FolkiDevv/CrownDesktop#9): the core finds the release (core/crown/update, CrownCheckUpdate), this
// downloads the platform's file, compares its SHA-256 with the release's version file and installs it. On Windows that is
// the installer run silently: it closes Crown, installs and starts Crown again (script/windows_installer.iss). On Linux
// and macOS (FolkiDevv/CrownDesktop#80) an unprivileged copy of the core puts the verified archive over the installation
// (core/crown/update Install) and Crown restarts into it; an installation this user cannot write gets the archive in the
// downloads folder instead, to unpack by hand.
//
// Settings: Throne's allow_beta_update is the preview channel, shared with the classic interface. Until the user
// changes it, it follows the build: on for a preview build, off for a stable one (as FolkiDevv/Crown#18), so testers
// of a preview keep getting previews and nobody else does. The background check is CrownSettings' AutoCheckKey, on by
// default.
namespace Crown::Update {

    // The update a check found.
    struct Offer {
        // Without the v: 1.0.0-pre.4 or 1.0.0.
        QString version;
        bool preview = false;
        // The release's changes, Markdown.
        QString notes;
        QString pageUrl;
        QString file;
        QString fileUrl;
        // Lowercase hex, from the release's version file (FolkiDevv/CrownDesktop#110).
        QString sha256;
        // 0 when unknown.
        qint64 size = 0;
    };

    // One per process, main thread only.
    class Updater : public QObject {
        Q_OBJECT

    public:
        enum class State { Idle, Checking, Downloading, Installing };

        // CrownSettings: the background check runs (bool, true when absent).
        static constexpr auto AutoCheckKey = "update_check_auto";
        static constexpr auto WifiKey = "update_wifi_download";

        static Updater *instance();

        // The platform key of the release files: windows-x64, linux-x64, macos-arm64; empty where Crown has no release.
        static QString Platform();
        // NKR_VERSION; empty in a development build.
        static QString CurrentVersion();
        // This build checks for updates: it has a version, and its platform has a release file.
        static bool Supported();
        // A preview build (1.0.0-pre.N); a development build counts as one.
        static bool PreviewBuild();
        static bool AllowPreview();
        static bool AutoCheck();
        static bool WifiDownload();
        bool ready() const { return m_ready; }
        bool prefetching() const { return m_background && m_background->automatic(); }

        // Applies the build's preview default and starts the background check: a minute after the start, then every 12
        // hours, while AutoCheck() is on.
        void start();

        // Checks now; manual for the user's «Check for updates». A check already running is not repeated: its result
        // comes as checked() of the manual one if either was manual.
        void check(bool manual);
        // Downloads offer(), compares its SHA-256 with the release's and installs it (InstallsItself) or saves it; an update
        // installed on Linux or macOS restarts Crown. Nothing happens without an offer or while busy.
        void install();

        State state() const { return m_state; }
        // Absent outside the network transfer, -1 while the total is unknown.
        std::optional<int> downloadPercent() const { return m_downloadPercent; }
        // The update the last check found; empty when it found none.
        const std::optional<Offer> &offer() const { return m_offer; }
        // The update installs itself: on Windows always (the installer, silently); on Linux and macOS when this user can
        // write InstallTarget(). Otherwise the verified archive goes to the downloads folder for the user to unpack.
        static bool InstallsItself();
        // Linux: the folder of the Crown executable (the Crown/ folder of the release zip); none for a distribution's
        // package. macOS: the Crown.app bundle. Empty elsewhere.
        static QString InstallTarget();

    signals:
        void stateChanged();
        void downloadProgressChanged();
        // After every check. ok is false on an error (error says why); offer() holds what was found.
        void checked(bool manual, bool ok, const QString &error);
        // Linux, macOS: the verified archive is at path.
        void saved(const QString &path);
        // The download, the checksum or the start of the installation failed; nothing was installed.
        void installFailed(const QString &error);

    private:
        explicit Updater(QObject *parent = nullptr);
        void setState(State state);
        void applyPreviewDefault();
        void scheduleAuto();
        void cancelCheck();
        void finishCheck(bool ok, const QString &error, const std::optional<Offer> &offer, bool ready);
        void pollWifi();
        void transfer(bool background);
        void finishPrefetch(bool deferred, const QString &error);
        void finishDownload(const QString &path, const QString &error, bool installed);
        void failInstall(const QString &error);

        State m_state = State::Idle;
        std::optional<int> m_downloadPercent;
        bool m_manualPending = false;
        QString m_checkId;
        std::atomic_bool m_checkCancelled{false};
        std::atomic_bool m_quitting{false};
        // allow_beta_update changed while a check ran: its answer belongs to the other channel.
        bool m_channelChanged = false;
        std::optional<Offer> m_offer;
        bool m_ready = false;
        bool m_autoOffer = false;
        bool m_polling = false;
        int m_attempts = 0;
        std::shared_ptr<Prefetch> m_background;
        QTimer *m_wifiTimer = nullptr;
        QTimer *m_autoTimer = nullptr;
        bool m_started = false;
        // The value of allow_beta_update the build's default just wrote: its settingsChanged is not the user's choice.
        std::optional<bool> m_appliedPreviewDefault;
    };

}
