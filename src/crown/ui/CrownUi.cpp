#include "src/crown/ui/CrownUi.h"

#include <QAction>
#include <QCoreApplication>
#include <QMenu>
#include <QPointer>
#include <QTranslator>

#include "include/global/Configs.hpp"
#include "include/ui/mainwindow.h"
#include "src/crown/ui/SimpleWindow.h"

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

}

namespace Crown::Ui {

    void Install(MainWindow *classic) {
        auto &s = crownUiState();
        s.classic = classic;
        s.classicActive = false;
        s.simple = new SimpleWindow;
        if (!Configs::dataManager->settingsRepo->flag_tray) ActivateWindow(s.simple);
    }

    bool ClassicActive() {
        return crownUiState().classicActive;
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

    void OpenClassic() {
        auto &s = crownUiState();
        if (s.classic == nullptr) return;
        s.classicActive = true;
        if (s.simple != nullptr) HideWindow(s.simple);
        ActivateWindow(s.classic);
    }

    void OpenSimple() {
        auto &s = crownUiState();
        if (s.simple == nullptr) return;
        s.classicActive = false;
        if (s.classic != nullptr) HideWindow(s.classic);
        ActivateWindow(s.simple);
    }

    void QuitApp() {
        if (auto *classic = crownUiState().classic.data()) classic->on_menu_exit_triggered();
    }

}
