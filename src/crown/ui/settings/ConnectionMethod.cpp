#include "src/crown/ui/settings/ConnectionMethod.h"

#include <QCoreApplication>
#include <QPointer>
#include <QTimer>

#include "include/engine/EngineHost.h"
#include "include/engine/connection/ConnectionManager.h"
#include "include/engine/supervisor/CoreSupervisor.h"
#include "include/global/Configs.hpp"
#include "include/global/Utils.hpp"
#include "include/sys/CoreElevation.hpp"
#include "include/sys/HostPresence.hpp"
#include "src/crown/CrownSettings.h"
#include "src/crown/ui/CrownUi.h"
#include "src/crown/ui/SimpleWindow.h"
#include "src/crown/ui/widgets/Overlays.h"

namespace {

    // After a grant the core restarts elevated; past this the grant did not take, and the waiting connect is dropped. Longer
    // than two starts in a row: the supervisor gives a slow one up and starts the core again.
    constexpr int kCrownMethodGrantWaitMs = 90000;
    // Linux and macOS ask for the password in their own window or terminal.
    constexpr int kCrownMethodPasswordWaitMs = 120000;

    struct CrownMethodState {
        bool installed = false;
        // TUN is chosen but not applied: the core lacks the right. Applied once a core reports it (a grant, an update).
        bool tunWanted = false;
        // The rights of the last core report: only a gain applies TUN again, so a TUN that fails for another reason
        // (the core's capabilities on Linux) is not retried on every status change.
        bool wasPrivileged = false;
        // Runs once TUN is applied after a permission the user gave, or once the core reports the rights it has.
        std::function<void()> afterTun;
        // Runs while such a permission is awaited; its timeout is the failure.
        QTimer *permissionTimeout = nullptr;
        bool syncQueued = false;
        // TUN was chosen while connected with neither mode («Только прокси»): until the question or the wait for the right
        // ends, a restart of that connection runs with neither again, as it runs with the system proxy it kept.
        bool keptNeither = false;
    };

    CrownMethodState &crownMethodState() {
        static CrownMethodState state;
        return state;
    }

    Engine::ConnectionManager *crownMethodConnection() {
        return Engine::host()->connection();
    }

    bool crownMethodRunning() {
        const auto state = crownMethodConnection()->connectionState();
        return state != Engine::ConnectionState::Idle || crownMethodConnection()->runningSnapshot() != nullptr;
    }

    // TUN is on, but the core that runs now came up without the rights for it: every start would end in «Access is denied».
    bool crownMethodRightsLost() {
        const auto &settings = Configs::dataManager->settingsRepo;
        return settings->spmode_vpn && !settings->disable_privilege_req && Configs::KnownAdmin() == false;
    }

    QWidget *crownMethodWindow(QWidget *inWindow) {
        QWidget *window = inWindow != nullptr ? inWindow->window() : Crown::Ui::Window();
        // A question at launch in the tray, or from Throne's tray: the dialog needs the window on screen.
        if (window != nullptr && !window->isVisible()) ActivateWindow(window);
        return window;
    }

    void crownMethodSnack(const QString &text) {
        if (auto *window = Crown::Ui::Window()) Crown::Ui::Snackbar::Show(window, text);
    }

    void crownMethodStopWaiting() {
        auto &s = crownMethodState();
        s.afterTun = {};
        s.keptNeither = false;
        if (s.permissionTimeout != nullptr) s.permissionTimeout->stop();
    }

    void crownMethodRunAfterTun() {
        const auto then = std::exchange(crownMethodState().afterTun, {});
        crownMethodStopWaiting();
        if (then) then();
    }

    void crownMethodQueueSync();

    // Brings Throne's modes in line with the choice. Never prompts: without the right TUN stays wanted, and a running
    // connection keeps the system proxy it had.
    void crownMethodSync() {
        auto &s = crownMethodState();
        auto *connection = crownMethodConnection();
        // A start may already have built its listeners. Re-read the latest choice once it can restart.
        const auto state = connection->connectionState();
        if (state == Engine::ConnectionState::Connecting || state == Engine::ConnectionState::Stopping) {
            QObject::connect(connection, &Engine::ConnectionManager::connectionStateChanged, Crown::Ui::Window(),
                             &crownMethodQueueSync, Qt::SingleShotConnection);
            return;
        }
        const auto &settings = Configs::dataManager->settingsRepo;
        const auto method = Crown::Ui::ConnectionMethod::Current();
        if (method == Crown::Ui::ConnectionMethod::Method::SystemProxy) {
            s.tunWanted = false;
            crownMethodStopWaiting();
            // The proxy first: a running connection is never left with neither.
            if (!settings->spmode_system_proxy) {
                // Turning TUN off below already restarts the profile with a mixed inbound.
                connection->setSystemProxy(true, Engine::ModeChange{.interactive = false, .restart = !settings->spmode_vpn});
            }
            if (settings->spmode_vpn) connection->setTun(false, Engine::ModeChange{.interactive = false});
            return;
        }
        if (method == Crown::Ui::ConnectionMethod::Method::ProxyOnly) {
            // Neither, as chosen: the system's proxy settings and routes are left alone, the mixed inbound stays.
            s.tunWanted = false;
            crownMethodStopWaiting();
            if (settings->spmode_system_proxy) {
                connection->setSystemProxy(false, Engine::ModeChange{.interactive = false, .restart = false});
            }
            if (settings->spmode_vpn) connection->setTun(false, Engine::ModeChange{.interactive = false});
            return;
        }
        if (settings->spmode_vpn) {
            // Without the rights a waiting connect goes on waiting: the core that reports them runs it.
            s.tunWanted = crownMethodRightsLost();
            if (settings->spmode_system_proxy) {
                connection->setSystemProxy(false, Engine::ModeChange{.interactive = false});
            }
            if (!s.tunWanted) crownMethodRunAfterTun();
            return;
        }
        s.tunWanted = true;
        if (!connection->tunPrivileged() || !connection->tunBlockedReason().isEmpty()) {
            // Nothing runs, so the next connect asks (BeforeConnect) instead of quietly using the proxy.
            if (!crownMethodRunning() && settings->spmode_system_proxy) {
                connection->setSystemProxy(false, Engine::ModeChange{.interactive = false, .restart = false});
            }
            return;
        }
        if (settings->spmode_system_proxy) {
            connection->setSystemProxy(false, Engine::ModeChange{.interactive = false, .restart = false});
        }
        connection->setTun(true, Engine::ModeChange{.interactive = false});
        if (settings->spmode_vpn) {
            s.tunWanted = false;
            crownMethodRunAfterTun();
        }
    }

    // Queued: statusChanged arrives from inside setTun and setSystemProxy.
    void crownMethodQueueSync() {
        auto &s = crownMethodState();
        if (s.syncQueued) return;
        s.syncQueued = true;
        QTimer::singleShot(0, Crown::Ui::Window(), [] {
            crownMethodState().syncQueued = false;
            crownMethodSync();
        });
    }

    void crownMethodPermissionFailed(const QString &text);

    void crownMethodUseProxy(const std::function<void()> &connect) {
        // Without the mixed inbound the system proxy stays off, and the connection would run with neither mode.
        if (Configs::dataManager->settingsRepo->disable_mixed_inbound) {
            crownMethodPermissionFailed(QCoreApplication::translate("Crown::Ui::ConnectionMethod",
                                                                    "The system proxy did not turn on: Crown's local proxy is off in the classic interface."));
            return;
        }
        crownMethodStopWaiting();
        Crown::CrownSettings::instance()->setValue(Crown::Ui::ConnectionMethod::Key,
                                                 Crown::Ui::ConnectionMethod::KeyOf(Crown::Ui::ConnectionMethod::Method::SystemProxy));
        crownMethodSync();
        if (connect) connect();
    }

    // TUN was chosen while connected and did not come: the choice goes back to what the connection kept, the system proxy or
    // neither («Только прокси», which must not turn the system proxy on).
    void crownMethodKeepRunningMode() {
        crownMethodStopWaiting();
        if (!crownMethodRunning() || Configs::dataManager->settingsRepo->spmode_vpn) return;
        const auto kept = Configs::dataManager->settingsRepo->spmode_system_proxy ? Crown::Ui::ConnectionMethod::Method::SystemProxy
                                                                                  : Crown::Ui::ConnectionMethod::Method::ProxyOnly;
        Crown::CrownSettings::instance()->setValue(Crown::Ui::ConnectionMethod::Key, Crown::Ui::ConnectionMethod::KeyOf(kept));
        crownMethodSync();
    }

    // The permission did not come: the waiting connect is dropped, and a running connection keeps its mode as the choice
    // too, as closing the dialog does.
    void crownMethodPermissionFailed(const QString &text) {
        crownMethodStopWaiting();
        crownMethodSnack(text);
        crownMethodKeepRunningMode();
    }

    void crownMethodRightsDidNotCome() {
        crownMethodPermissionFailed(QCoreApplication::translate("Crown::Ui::ConnectionMethod",
                                                                "Crown did not get administrator rights. The log shows why."));
    }

    void crownMethodWaitForPrivileges(int waitMs) {
        auto &s = crownMethodState();
        s.tunWanted = true;
        if (s.permissionTimeout == nullptr) {
            s.permissionTimeout = new QTimer(Crown::Ui::Window());
            s.permissionTimeout->setSingleShot(true);
            QObject::connect(s.permissionTimeout, &QTimer::timeout, s.permissionTimeout, [] { crownMethodRightsDidNotCome(); });
        }
        s.permissionTimeout->start(waitMs);
    }

    void crownMethodGrant(const std::function<void()> &connect) {
        auto &s = crownMethodState();
        s.afterTun = connect;
        Crown::CrownSettings::instance()->setValue(Crown::Ui::ConnectionMethod::Key,
                                                 Crown::Ui::ConnectionMethod::KeyOf(Crown::Ui::ConnectionMethod::Method::Tun));
#ifdef Q_OS_WIN
        Sys::CoreElevation::GrantAsync(Crown::Ui::Window(), [](int code) {
            if (code != Sys::CoreElevation::HelperOk) {
                crownMethodPermissionFailed(code == -1 ? QCoreApplication::translate("Crown::Ui::ConnectionMethod",
                                                                                     "Permission was not given. You can connect through the system proxy.")
                                                       : Sys::CoreElevation::ResultText(code));
                return;
            }
            Sys::CoreElevation::Invalidate();
            crownMethodSnack(QCoreApplication::translate("Crown::Ui::ConnectionMethod", "Starting the TUN service…"));
            crownMethodWaitForPrivileges(kCrownMethodGrantWaitMs);
            // The core restarts through the new grant and resumes a running profile; its report applies TUN.
            Engine::host()->supervisor()->killForPrivilegeChange();
        });
#else
        crownMethodWaitForPrivileges(kCrownMethodPasswordWaitMs);
        // Confirmed, so Throne's own way to give the core root runs without asking again (pkexec, the terminal's sudo).
        if (crownMethodConnection()->ensureTunPrivileges(true, true)) crownMethodQueueSync();
#endif
    }

    // «Нужно разрешение администратора один раз». connect runs after either answer; onDismiss when the user closed it.
    void crownMethodAskPermission(QWidget *inWindow, const std::function<void()> &connect, const std::function<void()> &onDismiss) {
        QWidget *window = crownMethodWindow(inWindow);
        if (window == nullptr) return;
        auto *dialog = new Crown::Ui::InWindowDialog(window);
        const auto useProxy = [connect] { crownMethodUseProxy(connect); };
        if (const auto holder = Sys::HostPresence::OtherHeadless()) {
            dialog->setTitle(QCoreApplication::translate("Crown::Ui::ConnectionMethod", "TUN is busy"));
            dialog->addParagraph(QCoreApplication::translate("Crown::Ui::ConnectionMethod",
                                                             "A background Crown (PID %1) already uses TUN on this computer. "
                                                             "Stop it, or connect through the system proxy.")
                                     .arg(holder->pid));
            dialog->addButton(QCoreApplication::translate("Crown::Ui::ConnectionMethod", "Close"), onDismiss);
            dialog->addButton(QCoreApplication::translate("Crown::Ui::ConnectionMethod", "Use the system proxy"), useProxy,
                              Crown::Ui::TextButton::Style::Filled);
            dialog->setDismissAction(onDismiss);
            dialog->open();
            return;
        }
        bool canGrant = true;
        QString title = QCoreApplication::translate("Crown::Ui::ConnectionMethod", "Administrator permission needed once");
        QString allow = QCoreApplication::translate("Crown::Ui::ConnectionMethod", "Allow");
        QString why;
#ifdef Q_OS_WIN
        if (!Sys::CoreElevation::CanGrant()) {
            canGrant = false;
            why = QCoreApplication::translate("Crown::Ui::ConnectionMethod",
                                              "TUN needs administrator rights, and this Windows account cannot give them. Sign in as "
                                              "an administrator, or connect through the system proxy.");
        } else if (Sys::CoreElevation::GrantIneffective()) {
            // One slow or blocked start latches this until the next grant, and that grant also makes the core's copy and
            // its task anew, so it is the way out.
            title = QCoreApplication::translate("Crown::Ui::ConnectionMethod", "The TUN service did not start");
            allow = QCoreApplication::translate("Crown::Ui::ConnectionMethod", "Set up again");
            why = QCoreApplication::translate("Crown::Ui::ConnectionMethod",
                                              "Crown has the permission, but the VPN core started without administrator rights. "
                                              "Set the TUN service up again: Windows will ask to confirm.");
        } else {
            why = QCoreApplication::translate("Crown::Ui::ConnectionMethod",
                                              "To send all of the computer's traffic through the VPN, Crown needs administrator rights "
                                              "once. Windows will ask to confirm; later connections will not ask.");
        }
#else
        why = QCoreApplication::translate("Crown::Ui::ConnectionMethod",
                                          "To send all of the computer's traffic through the VPN, the VPN core needs administrator "
                                          "rights. The system will ask for your password.");
#endif
        dialog->setTitle(title);
        dialog->addParagraph(why);
        dialog->addParagraph(QCoreApplication::translate("Crown::Ui::ConnectionMethod",
                                                         "The system proxy needs no rights, but games and some programs will bypass the VPN."));
        dialog->addButton(QCoreApplication::translate("Crown::Ui::ConnectionMethod", "Use the system proxy"), useProxy);
        if (canGrant) {
            dialog->addButton(allow, [connect] { crownMethodGrant(connect); }, Crown::Ui::TextButton::Style::Filled);
        }
        dialog->setDismissAction(onDismiss);
        dialog->open();
    }

    // TUN is chosen and cannot run without a question: neither mode would be on for the connection.
    bool crownMethodNeedsQuestion() {
        if (Crown::Ui::ConnectionMethod::Current() != Crown::Ui::ConnectionMethod::Method::Tun) return false;
        const auto &settings = Configs::dataManager->settingsRepo;
        if (settings->spmode_vpn) return false;
        return !Crown::Ui::ConnectionMethod::ServiceAvailable() || !crownMethodConnection()->tunBlockedReason().isEmpty();
    }

}

namespace Crown::Ui::ConnectionMethod {

    const QString Key = QStringLiteral("connection_method");

    QString KeyOf(Method method) {
        switch (method) {
            case Method::SystemProxy: return QStringLiteral("proxy");
            case Method::ProxyOnly: return QStringLiteral("proxy_only");
            case Method::Tun: break;
        }
        return QStringLiteral("tun");
    }

    Method FromKey(const QString &value) {
        if (value == QLatin1String("proxy")) return Method::SystemProxy;
        if (value == QLatin1String("proxy_only")) return Method::ProxyOnly;
        return Method::Tun;
    }

    Method Current() {
        return FromKey(CrownSettings::instance()->stringValue(Key, KeyOf(Method::Tun)));
    }

    Method Effective() {
        const auto &settings = Configs::dataManager->settingsRepo;
        if (settings->spmode_vpn) return Method::Tun;
        if (settings->spmode_system_proxy) return Method::SystemProxy;
        return Current();
    }

    bool ServiceAvailable() {
        if (crownMethodConnection()->tunPrivileged()) return true;
#ifdef Q_OS_WIN
        return Sys::CoreElevation::CurrentStatus() == Sys::CoreElevation::Status::Granted && !Sys::CoreElevation::GrantIneffective();
#else
        return false;
#endif
    }

    void Install() {
        auto &s = crownMethodState();
        if (s.installed || Window() == nullptr) return;
        s.installed = true;
        // A clean profile: TUN, as ADR 0005 says; written so the choice is visible in crown.json.
        if (!CrownSettings::instance()->value(Key).isString()) CrownSettings::instance()->setValue(Key, KeyOf(Method::Tun));

        Engine::host()->supervisor()->setTunWanted([] { return SimpleActive() && Current() == Method::Tun; });

        auto *connection = crownMethodConnection();
        // Each core start (a grant, a crash, an update) reports the core's rights, then emits statusChanged.
        const auto onCoreReport = [] {
            auto &state = crownMethodState();
            const bool privileged = crownMethodConnection()->tunPrivileged();
            const bool gained = privileged && !state.wasPrivileged;
            state.wasPrivileged = privileged;
            if (gained && state.tunWanted) crownMethodQueueSync();
            // The core came back from the grant without the rights: no need to wait the timeout out. Queued as the sync is.
            if (!privileged && state.permissionTimeout != nullptr && state.permissionTimeout->isActive() &&
                Sys::CoreElevation::GrantIneffective()) {
                state.permissionTimeout->start(0);
            }
        };
        QObject::connect(connection, &Engine::ConnectionManager::statusChanged, Window(), onCoreReport);
        // The report that only a repeated probe brought comes without statusChanged.
        QObject::connect(Engine::host()->supervisor(), &Engine::CoreSupervisor::privilegeProbeRecovered, Window(), onCoreReport);
        // A start that bypassed BeforeConnect (Throne's tray, a hotkey, connect at launch) with TUN chosen but off. Emitted
        // before the config is built, so a mode set here is the one this start runs with.
        QObject::connect(connection, &Engine::ConnectionManager::startDispatching, Window(), [](quint64 serial, int profileId) {
            const auto &settings = Configs::dataManager->settingsRepo;
            if (!SimpleActive() || Current() != Method::Tun) return;
            // With TUN on only lost rights are asked for, and only when somebody waits for this start: the resume after a
            // crash carries no serial and ends in an error, not in a question over the user's other windows.
            if (settings->spmode_vpn && (serial == 0 || !crownMethodRightsLost())) return;
            auto *manager = crownMethodConnection();
            if (manager->tunPrivileged() && manager->tunBlockedReason().isEmpty()) {
                // TUN was blocked when chosen, or Throne turned it off: this start takes it.
                if (settings->spmode_system_proxy) manager->setSystemProxy(false, Engine::ModeChange{.interactive = false, .restart = false});
                manager->setTun(true, Engine::ModeChange{.interactive = false, .restart = false});
                return;
            }
            // The system proxy Throne kept is a mode, and so is neither while TUN is asked for over «Только прокси»; otherwise
            // the start would run with neither.
            if (settings->spmode_system_proxy || crownMethodState().keptNeither) return;
            QTimer::singleShot(0, Window(), [profileId] {
                crownMethodConnection()->stop(Engine::StopOptions{.manual = true});
                crownMethodAskPermission(nullptr, [profileId] { crownMethodConnection()->start(Engine::StartRequest{profileId}); }, {});
            });
        }, Qt::DirectConnection);
        crownMethodQueueSync();
    }

    void Choose(Method method, QWidget *inWindow) {
        const auto &settings = Configs::dataManager->settingsRepo;
        const bool neither = crownMethodRunning() && !settings->spmode_vpn && !settings->spmode_system_proxy;
        CrownSettings::instance()->setValue(Key, KeyOf(method));
        crownMethodSync();
        const bool asks = method == Method::Tun && crownMethodRunning() && crownMethodNeedsQuestion();
        // Every choice sets it anew, so a flag of an earlier question never outlives the choice.
        crownMethodState().keptNeither = asks && neither;
        if (asks) {
            // Dismissed: the connection keeps the system proxy or neither, so the choice goes back to it.
            crownMethodAskPermission(inWindow, {}, [] { crownMethodKeepRunningMode(); });
        }
    }

    void BeforeConnect(QWidget *inWindow, const std::function<void()> &connect) {
        if (!crownMethodNeedsQuestion()) {
            crownMethodSync();
            if (Current() == Method::Tun && !Configs::dataManager->settingsRepo->spmode_vpn && !crownMethodConnection()->tunPrivileged()) {
                // The TUN service is there, but the core has not reported its rights yet (just launched, or restarting).
                crownMethodState().afterTun = connect;
                crownMethodWaitForPrivileges(kCrownMethodGrantWaitMs);
                // Or it reported none: it was started before the grant (the installer's, say), so it restarts through it.
                if (Configs::KnownAdmin().has_value()) Engine::host()->supervisor()->killForPrivilegeChange();
                return;
            }
            if (connect) connect();
            return;
        }
        crownMethodAskPermission(inWindow, connect, {});
    }

    void InstallService(QWidget *inWindow) {
        // The service has no window of its own, so its start is reported here; the system proxy, the other answer, is not it.
        crownMethodAskPermission(inWindow, [] {
            if (Current() == Method::Tun) {
                crownMethodSnack(QCoreApplication::translate("Crown::Ui::ConnectionMethod", "The TUN service works"));
            }
        }, {});
    }

    bool AskCorePrivileges() {
        if (!SimpleActive()) return false;
        crownMethodAskPermission(nullptr, {}, {});
        return true;
    }

}
