#include "src/crown/ui/tray/CrownTray.h"

#include <QAction>
#include <QFont>
#include <QMenu>

#ifdef Q_OS_MAC
#include "include/ui/widget/TrayIcon.hpp"
#else
#include <QSystemTrayIcon>
#endif

#include "include/database/entities/Profile.h"
#include "include/global/Utils.hpp"
#include "src/crown/CrownSettings.h"
#include "src/crown/connection/ConnectionModel.h"
#include "src/crown/ui/CrownUi.h"
#include "src/crown/ui/SimpleWindow.h"
#include "src/crown/ui/settings/ConnectionMethod.h"

namespace {

    // Throne's tray menu cuts long names too: the shell may draw the menu, so by characters; '&' doubled.
    QString crownTrayName(QString name) {
        constexpr int maxChars = 40;
        if (name.size() > maxChars) name = name.left(maxChars - 1) + QChar(0x2026);
        return name.replace(QLatin1Char('&'), QStringLiteral("&&"));
    }

    void crownTrayOpenWindow(bool addSection) {
        auto *window = Crown::Ui::Window();
        if (window == nullptr) return;
        if (addSection) window->showSection(Crown::Ui::SimpleWindow::Section::Add);
        ActivateWindow(window);
    }

}

namespace Crown::Ui {

    const QString CrownTray::HintShownKey = QStringLiteral("tray_hint_shown");

    CrownTray::CrownTray(QObject *parent)
        : QObject(parent),
#ifdef Q_OS_MAC
          m_icon(new TrayIcon(this)),
#else
          m_icon(new QSystemTrayIcon(this)),
#endif
          m_menu(new QMenu),
          m_status(new QAction(m_menu)),
          m_connect(new QAction(m_menu)) {
        // The menu has no parent widget (a tray menu must not be a child of a hidden window); it goes with the tray.
        connect(this, &QObject::destroyed, m_menu, &QObject::deleteLater);

        m_status->setEnabled(false);
        QFont bold = m_status->font();
        bold.setBold(true);
        m_status->setFont(bold);
        m_menu->addAction(m_status);
        connect(m_connect, &QAction::triggered, this, &CrownTray::onConnectAction);
        m_menu->addAction(m_connect);
        m_menu->addSeparator();
        // The «Сервер» and «Режим трафика» submenus and «Добавить из буфера обмена» (#45) go here.
        m_menu->addAction(tr("Open Crown"), this, [] { crownTrayOpenWindow(false); });
        m_menu->addSeparator();
        m_menu->addAction(tr("Exit"), this, [] { QuitApp(); });
        m_icon->setContextMenu(m_menu);

#ifdef Q_OS_MAC
        connect(m_icon, &TrayIcon::dockIconClicked, this, &CrownTray::dockIconClicked);
#endif
#ifndef Q_OS_MAC
        // The left click opens and activates the window, never hides it; the right click opens the menu by itself.
        // On macOS every click opens the menu.
        connect(m_icon, &QSystemTrayIcon::activated, this, [](QSystemTrayIcon::ActivationReason reason) {
            if (reason == QSystemTrayIcon::Trigger) crownTrayOpenWindow(false);
        });
#endif

        auto *model = ConnectionModel::instance();
        connect(model, &ConnectionModel::phaseChanged, this, &CrownTray::refresh);
        connect(model, &ConnectionModel::problemChanged, this, &CrownTray::refresh);
        connect(model, &ConnectionModel::targetChanged, this, &CrownTray::refresh);
        refresh();
    }

    void CrownTray::setVisible(bool visible) {
        m_icon->setVisible(visible);
    }

    bool CrownTray::isVisible() const {
        return m_icon->isVisible();
    }

    void CrownTray::windowClosedToTray() {
        auto *settings = CrownSettings::instance();
        if (settings->boolValue(HintShownKey, false)) return;
        settings->setValue(HintShownKey, true);
#ifndef Q_OS_MAC
        m_icon->showMessage(tr("Crown is running in the tray"),
                            tr("Closing the window does not turn the VPN off. Open Crown with its tray icon; "
                               "you can quit from its menu."),
                            QIcon(QStringLiteral(":/Throne/Crown.png")));
#endif
    }

    QString CrownTray::statusText() const {
        auto *model = ConnectionModel::instance();
        switch (model->phase()) {
            case ConnectionModel::Phase::Off: return tr("VPN is off");
            case ConnectionModel::Phase::Connecting: return tr("Connecting…");
            case ConnectionModel::Phase::Protected: {
                const auto target = model->targetProfile();
                return target != nullptr ? tr("Protected · %1").arg(target->name) : tr("Protected");
            }
            case ConnectionModel::Phase::Reconnecting: return tr("Reconnecting…");
            case ConnectionModel::Phase::Disconnecting: return tr("Disconnecting…");
        }
        return {};
    }

    void CrownTray::refresh() {
        auto *model = ConnectionModel::instance();
        const auto phase = model->phase();
        const auto problem = model->problem();

        // The problem icon for the home screen's banners about a dropped connection; a failed start is just «off».
        State state = State::Off;
        if (problem == ConnectionModel::Problem::ServerNotResponding || problem == ConnectionModel::Problem::ConnectionLost) {
            state = State::Problem;
        } else {
            switch (phase) {
                case ConnectionModel::Phase::Off: state = State::Off; break;
                case ConnectionModel::Phase::Protected: state = State::Protected; break;
                case ConnectionModel::Phase::Connecting:
                case ConnectionModel::Phase::Reconnecting:
                case ConnectionModel::Phase::Disconnecting: state = State::Connecting; break;
            }
        }
        if (!m_stateSet || state != m_state) {
            m_state = state;
            m_stateSet = true;
            m_icon->setIcon(iconFor(state));
        }

        const QString status = statusText();
        m_status->setText(crownTrayName(status));
        m_icon->setToolTip(status);

        switch (phase) {
            case ConnectionModel::Phase::Off:
                m_connect->setText(model->hasServers() ? tr("Connect") : tr("Add server…"));
                break;
            case ConnectionModel::Phase::Connecting: m_connect->setText(tr("Cancel connection")); break;
            case ConnectionModel::Phase::Protected:
            case ConnectionModel::Phase::Reconnecting:
            case ConnectionModel::Phase::Disconnecting: m_connect->setText(tr("Disconnect")); break;
        }
        m_connect->setEnabled(phase != ConnectionModel::Phase::Disconnecting);
    }

    void CrownTray::onConnectAction() {
        auto *model = ConnectionModel::instance();
        if (model->phase() != ConnectionModel::Phase::Off) {
            model->toggle();
            return;
        }
        // As the home screen's button: without servers it leads to «Добавить».
        if (!model->hasServers()) {
            crownTrayOpenWindow(true);
            return;
        }
        // With TUN chosen and no rights yet, the permission question opens the window first.
        ConnectionMethod::BeforeConnect(nullptr, [] { ConnectionModel::instance()->connectNow(); });
    }

    QIcon CrownTray::iconFor(State state) {
        switch (state) {
            case State::Off: return QIcon(QStringLiteral(":/Throne/Off.png"));
            case State::Connecting: return QIcon(QStringLiteral(":/Throne/Connecting.png"));
            case State::Protected: return QIcon(QStringLiteral(":/Throne/Tun.png"));
            case State::Problem: return QIcon(QStringLiteral(":/crown/tray/Problem.png"));
        }
        return {};
    }

}
