#include "src/crown/ui/CrownUi.h"

#ifdef CROWN_REPAIR_OS_PROBE
#include <cstdlib>
#endif

#include <QAction>
#include <QCoreApplication>
#include <QDialog>
#include <QMenu>
#include <QMessageBox>
#include <QPointer>
#include <QProgressDialog>
#include <QTimer>
#include <QTranslator>

#include "include/engine/EngineHost.h"
#include "include/engine/app/ExitController.h"
#include "include/global/Configs.hpp"
#include "include/ui/app/dialog_update.h"
#include "include/ui/mainwindow.h"
#include "include/ui/profile/dialog_vpn_auth.h"
#include "include/ui/widget/TrayIcon.hpp"
#include "src/crown/CheckConfig.h"
#include "src/crown/routing/RoutingSettings.h"
#include "src/crown/autoselector/OwnSelector.h"
#include "src/crown/autoselector/WarmCutoff.h"
#include "src/crown/repair/ClientRepairFixes.h"
#include "src/crown/servers/Countries.h"
#ifdef CROWN_REPAIR_OS_PROBE
#include "src/crown/repair/os/OsProbe.h"
#endif
#include "src/crown/servers/ServerChoice.h"
#include "src/crown/subscriptions/SubscriptionDefaults.h"
#include "src/crown/telemetry/TelemetrySnapshot.h"
#include "src/crown/modes/AutoMode.h"
#include "src/crown/telemetry/RemoteChanges.h"
#include "src/crown/telemetry/TelemetryClient.h"
#include "src/crown/ui/SimpleWindow.h"
#include "src/crown/ui/advanced/ClassicScreens.h"
#include "src/crown/ui/telemetry/RemoteHistory.h"
#include "src/crown/ui/tray/CrownTray.h"
#include "src/crown/ui/update/UpdateUi.h"

namespace {

    struct CrownUiState {
        QPointer<Crown::Ui::SimpleWindow> simple;
        QPointer<Crown::Ui::CrownTray> tray;
        QPointer<MainWindow> classic;
        bool classicActive = false;
        QTranslator *translator = nullptr;
    };

    CrownUiState &crownUiState() {
        static CrownUiState state;
        return state;
    }

    // Leaving the classic interface cancels the windows the user opened from its menus (settings, editors, the command
    // palette), which would otherwise stay over the simple window and hold Throne's one-dialog slot. Windows the engine
    // raises in either interface stay: its message and progress boxes, the VPN sign-in and the update offer.
    void crownCloseClassicWindows(MainWindow *classic) {
        for (auto *dialog : classic->findChildren<QDialog *>(QString(), Qt::FindDirectChildrenOnly)) {
            if (!dialog->isVisible()) continue;
            if (qobject_cast<QMessageBox *>(dialog) != nullptr || qobject_cast<QProgressDialog *>(dialog) != nullptr ||
                qobject_cast<DialogVpnAuth *>(dialog) != nullptr || qobject_cast<DialogUpdate *>(dialog) != nullptr)
                continue;
            dialog->reject();
        }
    }

    TrayIcon *crownClassicTray() {
        auto *classic = crownUiState().classic.data();
        return classic != nullptr ? classic->findChild<TrayIcon *>(QString(), Qt::FindDirectChildrenOnly) : nullptr;
    }

}

namespace Crown::Ui {

    void Install(MainWindow *classic) {
#ifdef CROWN_REPAIR_OS_PROBE
        // The VM test driver of the OS checks of «Починка» (#90), only in a test build: runs instead of the app, before
        // the engine starts.
        if (Crown::Repair::Os::RunProbeFromEnvironment()) std::_Exit(0);
#endif
        // Before Engine::host()->init and so before the first Start: what an interrupted «Починка» left goes back (#91).
        Crown::Repair::ClientRepairFixes::RecoverAtStart();
        Crown::Repair::ClientRepairFixes::DebugApplyFromEnvironment();
        Crown::AutoSelector::InstallManaged();
        Crown::AutoSelector::InstallOwnSelector();
        // #32: the «Конфигурация проверок» follows the core, and the managed «Авто» are ensured once the engine runs.
        Crown::CheckConfig::InstallSync();
        // #163: the list of «Сервисы маршрутизации» follows the core too; «Умный» is built from it.
        Crown::Routing::RoutingSettings::InstallSync();
        Crown::Servers::ServerChoice::instance()->scheduleEnsure();
        auto &s = crownUiState();
        s.classic = classic;
        s.classicActive = false;
        s.simple = new SimpleWindow;
        s.tray = new CrownTray(qApp);
        QObject::connect(s.tray, &CrownTray::dockIconClicked, classic, [classic] { ShowActive(classic); });
        // As MainWindow hides itself and its tray: the window would otherwise stay on screen, frozen, through shutdown.
        QObject::connect(Engine::host()->exitController(), &Engine::ExitController::coreShutDown, s.simple, [] {
            if (auto *simple = crownUiState().simple.data()) HideWindow(simple);
            ClassicScreens::CloseAll();
            if (auto *tray = crownUiState().tray.data()) tray->setVisible(false);
        });
        ApplyTrays();
        if (!Configs::dataManager->settingsRepo->flag_tray) ActivateWindow(s.simple);
        UpdateUi::Install();
        Telemetry::TelemetrySnapshot::Install();
        // #105: remote changes are applied from here on; their notification goes to the tray.
        RemoteHistory::Install();
        Crown::Telemetry::RemoteChanges::instance()->install();
        // Once the engine is up (Engine::host()->init runs after Install): the subscription defaults of #43, once per profile.
        QTimer::singleShot(0, qApp, [] { Crown::Subscriptions::Defaults::ApplyOnce(); });
        Crown::Telemetry::TelemetryClient::instance()->install(s.simple);
        // #33: «Авто» through the core: the mode and the session go to the core, its state is polled. The whitelist rules
        // run through the core's copy of «Авто», whose pick is then the server shown.
        QObject::connect(Crown::AutoMode::instance(), &Crown::AutoMode::stateChanged, Crown::Servers::ServerChoice::instance(),
                         &Crown::Servers::ServerChoice::refreshRunningPick);
    }

    void ApplyTrays() {
        auto &s = crownUiState();
        const bool shown = !Configs::dataManager->settingsRepo->disable_tray &&
                           !Configs::dataManager->settingsRepo->prepare_exit;
        const bool simple = SimpleActive();
        // Hide first, so the notification area never holds two icons at once.
        auto *classicTray = crownClassicTray();
        if (s.tray != nullptr && !(shown && simple)) s.tray->setVisible(false);
        if (classicTray != nullptr && !(shown && !simple)) classicTray->setVisible(false);
        if (s.tray != nullptr && shown && simple) s.tray->setVisible(true);
        if (classicTray != nullptr && shown && !simple) classicTray->setVisible(true);
    }

    bool HandleTrayClick() {
        auto &s = crownUiState();
        if (s.simple == nullptr || s.classicActive) return false;
        s.simple->toggleFromTray();
        return true;
    }

    void ShowActive(QWidget *classic) {
        auto &s = crownUiState();
        if (s.simple != nullptr && !s.classicActive) ActivateWindow(s.simple);
        else ActivateWindow(classic);
    }

    bool ActiveHidden(const QWidget *classic) {
        auto &s = crownUiState();
        if (s.simple != nullptr && !s.classicActive) return s.simple->isHidden();
        return classic->isHidden();
    }

    void AddReturnAction(QMenu *programMenu) {
        auto *action = new QAction(QCoreApplication::translate("Crown::Ui::Interfaces", "New interface"), programMenu);
        QObject::connect(action, &QAction::triggered, programMenu, [] { OpenSimple(); });
        QAction *first = programMenu->actions().value(0);
        programMenu->insertAction(first, action);
        programMenu->insertSeparator(first);
    }

    void LoadTranslator(const QString &locale) {
        // The country names follow the language of Crown's own texts.
        Crown::Servers::Countries::SetLanguage(locale);
        auto &s = crownUiState();
        if (s.translator != nullptr) {
            QCoreApplication::removeTranslator(s.translator);
            delete s.translator;
            s.translator = nullptr;
        }
        if (locale.isEmpty()) return;
        auto *translator = new QTranslator;
        if (translator->load(QStringLiteral(":/crown/i18n/crown_%1.qm").arg(locale))) {
            QCoreApplication::installTranslator(translator);
            s.translator = translator;
        } else {
            delete translator;
        }
    }

    SimpleWindow *Window() {
        return crownUiState().simple;
    }

    bool SimpleActive() {
        const auto &s = crownUiState();
        return s.simple != nullptr && !s.classicActive;
    }

    void OpenClassic() {
        auto &s = crownUiState();
        if (s.classic == nullptr) return;
        s.classicActive = true;
        if (s.simple != nullptr) HideWindow(s.simple);
        // The advanced mode's screens belong to the simple window; left open they would hold Throne's dialog slot.
        // After hiding it, so a closing screen does not bring the simple window back up.
        ClassicScreens::CloseAll();
        ApplyTrays();
        ActivateWindow(s.classic);
    }

    void OpenSimple() {
        auto &s = crownUiState();
        if (s.simple == nullptr) return;
        s.classicActive = false;
        if (s.classic != nullptr) {
            crownCloseClassicWindows(s.classic);
            HideWindow(s.classic);
        }
        ApplyTrays();
        ActivateWindow(s.simple);
    }

    void QuitApp() {
        // Queued: the tray menu closes before the teardown starts.
        Engine::host()->exitController()->requestExit(Engine::ExitReason::None, false);
    }

    bool TrayVisible() {
        if (SimpleActive()) {
            const auto *tray = crownUiState().tray.data();
            return tray != nullptr && tray->isVisible();
        }
        const auto *tray = crownClassicTray();
        return tray != nullptr && tray->isVisible();
    }

    CrownTray *Tray() {
        return crownUiState().tray;
    }

    void ShowNotification(const QString &title, const QString &text, const std::function<void()> &onClick) {
        auto *tray = crownUiState().tray.data();
        if (tray != nullptr && tray->isVisible()) {
            tray->showNotification(title, text, onClick);
            return;
        }
#ifndef Q_OS_MAC
        // The classic interface's icon (ApplyTrays hides Crown's while it is active): its QSystemTrayIcon child.
        const auto *classic = crownClassicTray();
        auto *icon = classic != nullptr && classic->isVisible() ? classic->findChild<QSystemTrayIcon *>() : nullptr;
        if (icon == nullptr) return;
        // One notification at a time: the click belongs to the last one shown.
        static QMetaObject::Connection clicked;
        QObject::disconnect(clicked);
        if (onClick) clicked = QObject::connect(icon, &QSystemTrayIcon::messageClicked, icon, onClick);
        icon->showMessage(title, text, QIcon(QStringLiteral(":/Throne/Crown.png")));
#endif
    }

}
