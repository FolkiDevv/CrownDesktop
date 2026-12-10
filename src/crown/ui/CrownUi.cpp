#include "src/crown/ui/CrownUi.h"

#include <QAction>
#include <QCoreApplication>
#include <QDialog>
#include <QMenu>
#include <QMessageBox>
#include <QPointer>
#include <QProgressDialog>
#include <QTranslator>

#include "include/engine/EngineHost.h"
#include "include/engine/app/ExitController.h"
#include "include/global/Configs.hpp"
#include "include/ui/app/dialog_update.h"
#include "include/ui/mainwindow.h"
#include "include/ui/profile/dialog_vpn_auth.h"
#include "include/ui/widget/TrayIcon.hpp"
#include "src/crown/ui/SimpleWindow.h"
#include "src/crown/ui/advanced/ClassicScreens.h"

namespace {

    struct CrownUiState {
        QPointer<Crown::Ui::SimpleWindow> simple;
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

}

namespace Crown::Ui {

    void Install(MainWindow *classic) {
        auto &s = crownUiState();
        s.classic = classic;
        s.classicActive = false;
        s.simple = new SimpleWindow;
        // As MainWindow hides itself and the tray: the window would otherwise stay on screen, frozen, through shutdown.
        QObject::connect(Engine::host()->exitController(), &Engine::ExitController::coreShutDown, s.simple, [] {
            if (auto *simple = crownUiState().simple.data()) HideWindow(simple);
            ClassicScreens::CloseAll();
        });
        if (!Configs::dataManager->settingsRepo->flag_tray) ActivateWindow(s.simple);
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
        ActivateWindow(s.simple);
    }

    void QuitApp() {
        if (auto *classic = crownUiState().classic.data()) classic->on_menu_exit_triggered();
    }

    bool TrayVisible() {
        auto *classic = crownUiState().classic.data();
        if (classic == nullptr) return false;
        const auto *tray = classic->findChild<TrayIcon *>(QString(), Qt::FindDirectChildrenOnly);
        return tray != nullptr && tray->isVisible();
    }

    bool SimpleActive() {
        const auto &s = crownUiState();
        return s.simple != nullptr && !s.classicActive;
    }

}
