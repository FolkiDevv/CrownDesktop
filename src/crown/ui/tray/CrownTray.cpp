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

    // A server name comes from a subscription: one line, without control or direction characters, cut by characters as
    // in Throne's tray menu (the shell may draw the menu), never inside a surrogate pair.
    QString crownTrayServerName(const QString &raw) {
        QString name;
        name.reserve(raw.size());
        for (const QChar c : raw) {
            if (c.category() == QChar::Other_Control) name += QLatin1Char(' ');
            else if (c.category() != QChar::Other_Format) name += c;
        }
        name = name.simplified();
        constexpr qsizetype maxChars = 40;
        if (name.size() > maxChars) {
            qsizetype cut = maxChars - 1;
            if (name.at(cut - 1).isHighSurrogate()) --cut;
            name = name.left(cut) + QChar(0x2026);
        }
        return name;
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
        // No parent widget: a tray menu must not be a child of a hidden window. It lives as long as the app, like Throne's
        // trayMenu (mainwindow_menus.cpp): deleting a QMenu after QApplication is gone is unsafe.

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
                const QString name = target != nullptr ? crownTrayServerName(target->name) : QString();
                return name.isEmpty() ? tr("Protected") : tr("Protected · %1").arg(name);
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
        // '&' doubled, so a name shows it rather than taking it as a mnemonic.
        m_status->setText(QString(status).replace(QLatin1Char('&'), QStringLiteral("&&")));
        // Linux's tray backend sends every call on, unchanged text too (as TrayIcon::setToolTip notes).
        if (status != m_toolTip) {
            m_toolTip = status;
            m_icon->setToolTip(status);
        }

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
