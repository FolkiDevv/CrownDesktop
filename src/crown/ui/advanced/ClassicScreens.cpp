#include "src/crown/ui/advanced/ClassicScreens.h"

#include <QCoreApplication>
#include <QDialog>
#include <QGuiApplication>
#include <QScreen>
#include <QTabWidget>
#include <QTimer>
#include <QWindow>

#include "include/global/Utils.hpp"
#include "include/ui/mainWindow/MainWindowInternal.h"
#include "include/ui/mainwindow.h"
#include "include/ui/setting/dialog_basic_settings.h"
#include "include/ui/setting/dialog_integration.h"
#include "include/ui/setting/dialog_manage_routes.h"
#include "include/ui/setting/dialog_vpn_settings.h"
#include "src/crown/ui/CrownUi.h"
#include "src/crown/ui/SimpleWindow.h"
#include "src/crown/ui/advanced/ConnectionsWindow.h"
#include "src/crown/ui/advanced/LogWindow.h"
#include "src/crown/ui/pages/SettingsPage.h"
#include "src/crown/ui/widgets/Overlays.h"
#include "src/crown/ui/widgets/SettingsRow.h"

namespace {

    using CrownScreen = Crown::Ui::ClassicScreens::Screen;

    // The dialog class a screen opens; two screens share DialogManageRoutes and two DialogBasicSettings.
    const char *crownScreenDialogClass(CrownScreen screen) {
        switch (screen) {
            case CrownScreen::Routes:
            case CrownScreen::Dns: return DialogManageRoutes::staticMetaObject.className();
            case CrownScreen::Network: return DialogVPNSettings::staticMetaObject.className();
            case CrownScreen::Core:
            case CrownScreen::AllSettings: return DialogBasicSettings::staticMetaObject.className();
            case CrownScreen::Hotkeys: return DialogIntegration::staticMetaObject.className();
            case CrownScreen::Log:
            case CrownScreen::Connections: break;
        }
        return nullptr;
    }

    // The tab page a screen starts on, by its objectName in the dialog's .ui; null for the dialog's own first tab.
    const char *crownScreenTab(CrownScreen screen) {
        switch (screen) {
            case CrownScreen::Dns: return "tab_dns";
            case CrownScreen::Core: return "tab_core";
            default: return nullptr;
        }
    }

    void crownSelectScreenTab(QDialog *dialog, CrownScreen screen) {
        const char *tab = crownScreenTab(screen);
        if (tab == nullptr) return;
        auto *page = dialog->findChild<QWidget *>(QLatin1String(tab));
        if (page == nullptr) return;
        for (auto *tabs : dialog->findChildren<QTabWidget *>()) {
            const int index = tabs->indexOf(page);
            if (index < 0) continue;
            tabs->setCurrentIndex(index);
            return;
        }
    }

    // Centres window on host, kept within host's screen.
    void crownCenterOn(QWidget *window, const QWidget *host) {
        const QSize size = window->isVisible() || window->testAttribute(Qt::WA_Resized) ? window->size() : window->sizeHint();
        QRect frame(QPoint(), size);
        frame.moveCenter(host->frameGeometry().center());
        if (const auto *screen = host->screen()) {
            const QRect available = screen->availableGeometry();
            frame.moveLeft(qBound(available.left(), frame.left(), qMax(available.left(), available.right() - frame.width())));
            frame.moveTop(qBound(available.top(), frame.top(), qMax(available.top(), available.bottom() - frame.height())));
        }
        window->move(frame.topLeft());
    }

    void crownRaiseWindow(QWidget *window) {
        if (window->isMinimized()) window->showNormal();
        window->raise();
        window->activateWindow();
    }

}

namespace Crown::Ui {

    ClassicScreens::ClassicScreens(QObject *parent) : QObject(parent) {}

    ClassicScreens *ClassicScreens::instance() {
        static auto *screens = new ClassicScreens(QCoreApplication::instance());
        return screens;
    }

    void ClassicScreens::AddRows(SettingsPage *page) {
        const struct {
            Screen screen;
            QString title;
            QString subtitle;
        } rows[] = {
            {Screen::Routes, tr("Routes and rules"), tr("Route profiles and their rules")},
            {Screen::Dns, tr("DNS"), tr("DNS servers, FakeIP, cache")},
            {Screen::Network, tr("Network and TUN"), tr("Stack, MTU, IPv6, system proxy")},
            {Screen::Core, tr("Core"), tr("Logging, statistics, Clash API, NTP")},
            {Screen::Log, tr("Log"), tr("Entries of the app and the core")},
            {Screen::Connections, tr("Connections and charts"), tr("Live traffic and connections")},
            {Screen::Hotkeys, tr("Hotkeys"), tr("Connect and open the window from the keyboard")},
            {Screen::AllSettings, tr("All classic interface settings"), tr("Inbounds, subscriptions and everything else")},
        };
        for (const auto &row : rows) {
            auto *item = new SettingsRow(row.title, row.subtitle, page);
            item->setChevron(true);
            const Screen screen = row.screen;
            connect(item, &SettingsRow::clicked, page, [screen] { Open(screen); });
            page->addRow(SettingsPage::Slot::AdvancedScreens, item);
        }
    }

    void ClassicScreens::Open(Screen screen) {
        if (screen == Screen::Log || screen == Screen::Connections) instance()->openWindow(screen);
        else instance()->openDialog(screen);
    }

    void ClassicScreens::CloseAll() {
        auto *s = instance();
        if (s->m_dialog) s->m_dialog->reject();
        if (s->m_log) s->m_log->close();
        if (s->m_connections) s->m_connections->close();
    }

    QDialog *ClassicScreens::createDialog(Screen screen) {
        switch (screen) {
            case Screen::Routes:
            case Screen::Dns: return new DialogManageRoutes;
            case Screen::Network: return new DialogVPNSettings;
            case Screen::Core:
            case Screen::AllSettings: return new DialogBasicSettings;
            case Screen::Hotkeys: return new DialogIntegration(nullptr, GetMainWindow()->getActionsForShortcut());
            case Screen::Log:
            case Screen::Connections: break;
        }
        return nullptr;
    }

    void ClassicScreens::openDialog(Screen screen) {
        auto *simple = Window();
        if (m_dialog) {
            if (qstrcmp(m_dialog->metaObject()->className(), crownScreenDialogClass(screen)) == 0) {
                crownSelectScreenTab(m_dialog, screen);
            } else if (simple != nullptr) {
                Snackbar::Show(simple, tr("Close \"%1\" first").arg(m_dialog->windowTitle()));
            }
            crownRaiseWindow(m_dialog);
            return;
        }
        auto *classic = GetMainWindow();
        if (classic == nullptr) return;
        // Taken by a dialog of the classic interface, or by its route editor: Throne opens one at a time.
        if (dialog_is_using) {
            if (simple != nullptr) Snackbar::Show(simple, tr("Close the open settings window first"));
            return;
        }
        QDialog *dialog = createDialog(screen);
        if (dialog == nullptr) return;
        // Freed in finished, which every close of a QDialog emits (done() and closeEvent() both go through it).
        classic->setDialogInUse(true);
        m_dialog = dialog;
        connect(dialog, &QDialog::finished, this, [this, dialog] {
            dialog->deleteLater();
            if (m_dialog == dialog) m_dialog = nullptr;
            if (auto *mainWindow = GetMainWindow()) mainWindow->setDialogInUse(false);
            // Back to «Настройки», where the screen was opened from.
            if (auto *window = Window(); window != nullptr && window->isVisible()) crownRaiseWindow(window);
        });
        crownSelectScreenTab(dialog, screen);
        showOver(dialog);
    }

    void ClassicScreens::openWindow(Screen screen) {
        QPointer<QWidget> &slot = screen == Screen::Log ? m_log : m_connections;
        if (slot) {
            crownRaiseWindow(slot);
            return;
        }
        QWidget *window = screen == Screen::Log ? static_cast<QWidget *>(new LogWindow) : new ConnectionsWindow;
        window->setAttribute(Qt::WA_DeleteOnClose);
        slot = window;
        showOver(window);
    }

    void ClassicScreens::showOver(QWidget *window) {
        auto *simple = Window();
        const bool over = simple != nullptr && simple->isVisible();
        if (over) {
            // Owned by the simple window: above it, no taskbar button of its own, minimised with it.
            window->winId();
            if (auto *handle = window->windowHandle(); handle != nullptr && simple->windowHandle() != nullptr)
                handle->setTransientParent(simple->windowHandle());
            crownCenterOn(window, simple);
        }
        window->show();
        crownRaiseWindow(window);
        // Some dialogs move themselves onto the hidden MainWindow from their constructor (DialogVPNSettings' ADJUST_SIZE:
        // runOnThread, a queued call that starts a 0 ms QTimer). The same two steps, queued after it, run after it:
        // timers due together fire in the order they were started.
        if (over) {
            QMetaObject::invokeMethod(window, [window] {
                auto *timer = new QTimer(window);
                timer->setSingleShot(true);
                QObject::connect(timer, &QTimer::timeout, window, [window, timer] {
                    timer->deleteLater();
                    if (auto *host = Window(); host != nullptr && host->isVisible()) crownCenterOn(window, host);
                });
                timer->start(0);
            }, Qt::QueuedConnection);
        }
    }

}
