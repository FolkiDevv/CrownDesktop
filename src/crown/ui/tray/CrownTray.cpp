#include "src/crown/ui/tray/CrownTray.h"

#include <optional>

#include <QAction>
#include <QFont>
#include <QHash>
#include <QMenu>
#include <QPainter>
#include <QPixmap>
#include <QTimer>

#ifdef Q_OS_MAC
#include "include/ui/widget/TrayIcon.hpp"
#else
#include <QSystemTrayIcon>
#endif

#include "include/database/DatabaseManager.h"
#include "include/database/ProfilesRepo.h"
#include "include/database/SettingsRepo.h"
#include "include/database/entities/Profile.h"
#include "include/engine/EngineEvents.h"
#include "include/global/Utils.hpp"
#include "src/crown/CrownSettings.h"
#include "src/crown/connection/ConnectionModel.h"
#include "src/crown/modes/AutoMode.h"
#include "src/crown/servers/Countries.h"
#include "src/crown/servers/CountryFromName.h"
#include "src/crown/servers/ServerChoice.h"
#include "src/crown/servers/ServerRounds.h"
#include "src/crown/ui/CrownUi.h"
#include "src/crown/ui/SimpleWindow.h"
#include "src/crown/ui/import/Importer.h"
#include "src/crown/ui/settings/ConnectionMethod.h"
#include "src/crown/ui/tray/TaskbarTheme.h"
#include "src/crown/ui/widgets/Overlays.h"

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

    // '&' doubled, so a name shows it rather than taking it as a mnemonic.
    QString crownTrayEscape(const QString &text) {
        return QString(text).replace(QLatin1Char('&'), QStringLiteral("&&"));
    }

    // An item that opens a submenu, with the current choice: «Сервер · Авто». Qt draws no shortcut column for such an item.
    QString crownTraySubmenuItem(const QString &name, const QString &value) {
        return crownTrayEscape(crownTrayServerName(name)) + QStringLiteral(" · ") + crownTrayEscape(crownTrayServerName(value));
    }

    // A submenu row with a value on its right (the shortcut column): «Германия    42 мс». The name is cleaned, so no tab
    // of its own moves part of it into that column. The native macOS menu reads the text after a tab as a key sequence,
    // so there the value follows « · ».
    QString crownTrayItem(const QString &name, const QString &value) {
        QString text = crownTrayEscape(crownTrayServerName(name));
        if (value.isEmpty()) return text;
#ifdef Q_OS_MACOS
        return text + QStringLiteral(" · ") + crownTrayEscape(crownTrayServerName(value));
#else
        return text + QLatin1Char('\t') + crownTrayEscape(crownTrayServerName(value));
#endif
    }

    void crownTrayOpenWindow(bool addSection, bool home = false) {
        auto *window = Crown::Ui::Window();
        if (window == nullptr) return;
        if (addSection) window->showSection(Crown::Ui::SimpleWindow::Section::Add);
        else if (home) window->showSection(Crown::Ui::SimpleWindow::Section::Home);
        ActivateWindow(window);
    }

    // Where a running «Авто» is now: the country of its server, or the server's name; empty while unknown.
    QString crownTrayAutoPick() {
        auto *choice = Crown::Servers::ServerChoice::instance();
        const auto pick = choice->runningPick();
        if (pick == nullptr || pick->outbound == nullptr) return {};
        const auto country = Crown::Servers::CountryFromName::Resolve(pick->outbound->name, pick->test_country);
        return country.isEmpty() ? choice->displayName(pick) : Crown::Servers::Countries::Name(country);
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
          m_connect(new QAction(m_menu)),
          m_serverMenu(new QMenu(m_menu)),
          m_modeMenu(new QMenu(m_menu)),
          m_zoneTitle(new QAction(m_menu)),
          m_zoneAuto(new QAction(m_menu)),
          m_zoneSmart(new QAction(m_menu)),
          m_zoneRepeat(new QTimer(this)),
          m_taskbar(new TaskbarTheme(this)),
          m_blink(new QTimer(this)) {
        // No parent widget: a tray menu must not be a child of a hidden window. It lives as long as the app, like Throne's
        // trayMenu (mainwindow_menus.cpp): deleting a QMenu after QApplication is gone is unsafe.

        m_status->setEnabled(false);
        QFont bold = m_status->font();
        bold.setBold(true);
        m_status->setFont(bold);
        m_menu->addAction(m_status);
        connect(m_connect, &QAction::triggered, this, &CrownTray::onConnectAction);
        m_menu->addAction(m_connect);
        // #33: the hint outside the whitelist zone with its two actions, while the core warns. A notification of the
        // desktop has no buttons of its own; they are here and on the home screen's card.
        m_zoneSeparator = m_menu->addSeparator();
        m_zoneTitle->setText(tr("You are outside the whitelist zone"));
        m_zoneTitle->setEnabled(false);
        m_zoneAuto->setText(tr("Turn on «Auto»"));
        m_zoneSmart->setText(tr("Turn on «Smart»"));
        connect(m_zoneAuto, &QAction::triggered, this, [this] { leaveWhitelists(true); });
        connect(m_zoneSmart, &QAction::triggered, this, [this] { leaveWhitelists(false); });
        m_menu->addAction(m_zoneTitle);
        m_menu->addAction(m_zoneAuto);
        m_menu->addAction(m_zoneSmart);
        m_menu->addSeparator();
        m_menu->addMenu(m_serverMenu);
        m_menu->addMenu(m_modeMenu);
        m_menu->addSeparator();
        m_menu->addAction(tr("Add from the clipboard"), this, &CrownTray::pasteClipboard);
        m_menu->addAction(tr("Open Crown"), this, [] { crownTrayOpenWindow(false); });
        m_menu->addSeparator();
        m_menu->addAction(tr("Exit"), this, [] { QuitApp(); });
        m_icon->setContextMenu(m_menu);

        // The submenus show what is known when they open: the latest pings, the routing the classic interface may have
        // switched meanwhile (it does not report that).
        connect(m_menu, &QMenu::aboutToShow, this, [this] {
            TrafficModes::instance()->refresh();
            refreshSubmenuItems();
        });
        connect(m_serverMenu, &QMenu::aboutToShow, this, &CrownTray::fillServerMenu);
        connect(m_modeMenu, &QMenu::aboutToShow, this, &CrownTray::fillModeMenu);

#ifdef Q_OS_MAC
        connect(m_icon, &TrayIcon::dockIconClicked, this, &CrownTray::dockIconClicked);
#endif
#ifndef Q_OS_MAC
        // The left click opens and activates the window, never hides it; the right click opens the menu by itself.
        // On macOS every click opens the menu.
        connect(m_icon, &QSystemTrayIcon::activated, this, [](QSystemTrayIcon::ActivationReason reason) {
            if (reason == QSystemTrayIcon::Trigger) crownTrayOpenWindow(false);
        });
        connect(m_icon, &QSystemTrayIcon::messageClicked, this, [this] {
            if (m_onMessageClicked) m_onMessageClicked();
        });
#endif

        auto *model = ConnectionModel::instance();
        connect(model, &ConnectionModel::phaseChanged, this, &CrownTray::refresh);
        connect(model, &ConnectionModel::problemChanged, this, &CrownTray::refresh);
        connect(model, &ConnectionModel::targetChanged, this, &CrownTray::refresh);
        auto *servers = Servers::ServerChoice::instance();
        connect(servers, &Servers::ServerChoice::changed, this, &CrownTray::refresh);
        connect(servers, &Servers::ServerChoice::runningPickChanged, this, &CrownTray::refresh);
        connect(TrafficModes::instance(), &TrafficModes::changed, this, &CrownTray::refresh);
        connect(AutoMode::instance(), &AutoMode::stateChanged, this, &CrownTray::refresh);
        connect(AutoMode::instance(), &AutoMode::stateChanged, this, &CrownTray::onZoneWarning);
        // #169: the icon's colour follows the method as the home screen's plate does: Throne's modes (a settings commit, or
        // the engine's statusChanged as the model's targetChanged) and the choice, which a dismissed TUN question puts back
        // without touching the modes.
        connect(Engine::EngineEvents::instance(), &Engine::EngineEvents::settingsChanged, this, &CrownTray::refresh);
        connect(CrownSettings::instance(), &CrownSettings::changed, this, [this](const QString &key) {
            if (key == ConnectionMethod::Key) refresh();
        });
        // Again every 15 minutes, with its sound, while the warning holds (traffic-modes «Повтор и снятие подсказки…»).
        m_zoneRepeat->setInterval(kZoneRepeatMs);
        connect(m_zoneRepeat, &QTimer::timeout, this, &CrownTray::notifyZoneWarning);

        // #169: the «off» crown is dark on a light Windows taskbar, switched as the theme changes.
        connect(m_taskbar, &TaskbarTheme::changed, this, &CrownTray::applyLook);
        m_blink->setInterval(kBlinkMs);
        connect(m_blink, &QTimer::timeout, this, [this] {
            m_blinkDim = !m_blinkDim;
            m_icon->setIcon(iconFor(m_look, m_blinkDim));
        });
        refresh();
        onZoneWarning();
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
        showNotification(tr("Crown is running in the tray"),
                         tr("Closing the window does not turn the VPN off. Open Crown with its tray icon; "
                            "you can quit from its menu."));
    }

    void CrownTray::showNotification(const QString &title, const QString &text, const std::function<void()> &onClick) {
#ifndef Q_OS_MAC
        // One notification at a time: the click belongs to the last one shown.
        m_onMessageClicked = onClick;
        m_icon->showMessage(title, text, QIcon(QStringLiteral(":/Throne/Crown.png")));
#else
        Q_UNUSED(title)
        Q_UNUSED(text)
        Q_UNUSED(onClick)
#endif
    }

    QString CrownTray::statusText() const {
        auto *model = ConnectionModel::instance();
        switch (model->phase()) {
            case ConnectionModel::Phase::Off: return tr("VPN is off");
            case ConnectionModel::Phase::Connecting: return tr("Connecting…");
            case ConnectionModel::Phase::Protected: {
                const QString name = crownTrayServerName(serverText());
                return name.isEmpty() ? tr("Protected") : tr("Protected · %1").arg(name);
            }
            case ConnectionModel::Phase::Reconnecting: return tr("Reconnecting…");
            case ConnectionModel::Phase::Disconnecting: return tr("Disconnecting…");
        }
        return {};
    }

    QString CrownTray::serverText() {
        const auto target = ConnectionModel::instance()->targetProfile();
        if (target == nullptr) return {};
        auto *choice = Servers::ServerChoice::instance();
        // The managed «Авто» (either of the two, #32) is named by the server it runs now, as the home card does.
        if (choice->isAutoSelector(target->id)) {
            const QString pick = crownTrayAutoPick();
            if (!pick.isEmpty()) return tr("Auto · %1").arg(pick);
        }
        return choice->displayName(target);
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
        m_state = state;
        const auto &settings = Configs::dataManager->settingsRepo;
        m_method = TrayLook::Applied(settings->spmode_vpn, settings->spmode_system_proxy, ConnectionMethod::Current());
        applyLook();

        const QString status = statusText();
        m_status->setText(crownTrayEscape(status));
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
        const bool zone = AutoMode::instance()->zoneWarning() != AutoMode::ZoneWarning::None;
        m_zoneSeparator->setVisible(zone);
        m_zoneTitle->setVisible(zone);
        m_zoneAuto->setVisible(zone);
        m_zoneSmart->setVisible(zone);
        // As the card's buttons: a mode is chosen only while connected, not during a reconnect.
        m_zoneAuto->setEnabled(phase == ConnectionModel::Phase::Protected);
        m_zoneSmart->setEnabled(phase == ConnectionModel::Phase::Protected);
        refreshSubmenuItems();
    }

    void CrownTray::refreshSubmenuItems() {
        // «Сервер» names the choice of «Серверы» itself, not what runs: «Авто», a country, a server. Without servers there
        // is nothing to choose: «—», disabled.
        const bool servers = ConnectionModel::instance()->hasServers();
        QString chosen = QStringLiteral("—");
        if (servers) {
            auto *choice = Servers::ServerChoice::instance();
            const auto current = choice->current();
            switch (current.kind) {
                case Servers::Choice::Kind::Auto: chosen = tr("Auto"); break;
                case Servers::Choice::Kind::Country: chosen = Servers::Countries::Name(current.code); break;
                case Servers::Choice::Kind::Server:
                    chosen = choice->displayName(Configs::dataManager->profilesRepo->GetProfile(current.serverId));
                    break;
            }
        }
        auto *serverItem = m_serverMenu->menuAction();
        serverItem->setText(crownTraySubmenuItem(tr("Server"), chosen));
        serverItem->setEnabled(servers);

        m_modeMenu->menuAction()->setText(crownTraySubmenuItem(tr("Traffic mode"), modeText()));
    }

    QString CrownTray::modeText() {
        const auto mode = TrafficModes::instance()->current();
        const auto phase = ConnectionModel::instance()->phase();
        // «Авто» says what its check found while connected (#33), as the home's mode card.
        if (mode != TrafficModes::Mode::Auto || phase == ConnectionModel::Phase::Off || phase == ConnectionModel::Phase::Disconnecting) {
            return TrafficModes::title(mode);
        }
        switch (AutoMode::instance()->finding()) {
            case AutoMode::Finding::Whitelist: return tr("Auto · whitelists");
            case AutoMode::Finding::Normal:
            case AutoMode::Finding::NoInternet: return tr("Auto · smart mode");
            case AutoMode::Finding::Checking:
            case AutoMode::Finding::None: return tr("Auto · checking the network");
        }
        return TrafficModes::title(mode);
    }

    void CrownTray::onZoneWarning() {
        auto *autoMode = AutoMode::instance();
        const auto warning = autoMode->zoneWarning();
        if (warning == AutoMode::ZoneWarning::None) {
            // A reconnect or an unanswered poll says nothing: the same warning after it is not a new one.
            const auto phase = ConnectionModel::instance()->phase();
            if (phase != ConnectionModel::Phase::Off && (phase != ConnectionModel::Phase::Protected || !autoMode->hasState())) return;
            // Taken away with the change of settings, of the network, whitelists found or the disconnect.
            m_zoneRepeat->stop();
            m_zoneShown = {};
            return;
        }
        // A new warning (another configuration or another network) is shown at once, the same one every 15 minutes.
        const auto key = QStringLiteral("%1:%2").arg(static_cast<int>(warning)).arg(autoMode->zoneNetwork());
        if (key == m_zoneShown) return;
        m_zoneShown = key;
        notifyZoneWarning();
        m_zoneRepeat->start();
    }

    void CrownTray::notifyZoneWarning() {
        const auto warning = AutoMode::instance()->zoneWarning();
        // Not now (a reconnect): the next repeat tells it, onZoneWarning stops the repeats when it ends.
        if (warning == AutoMode::ZoneWarning::None) return;
        const QString text = warning == AutoMode::ZoneWarning::Mode
                                 ? tr("This network opens any sites, and the «Whitelists» mode is on. Click to turn on «Auto» or «Smart».")
                                 : tr("This network opens any sites, and a server for whitelists is chosen. Click to turn on «Auto» or «Smart».");
        showNotification(tr("You are outside the whitelist zone"), text, [] { crownTrayOpenWindow(false, true); });
    }

    void CrownTray::leaveWhitelists(bool autoMode) {
        QString error;
        if (!AutoMode::instance()->leaveWhitelists(autoMode, &error)) showError(error);
    }

    void CrownTray::fillServerMenu() {
        m_serverMenu->clear();
        const auto pingText = [](const std::optional<int> &latency) -> QString {
            if (!latency.has_value()) return {};
            if (*latency > 0) return tr("%1 ms").arg(*latency);
            if (*latency == Servers::LatencyFreshness::kConnectOnly) return tr("Connects");
            if (Configs::Profile::IsUnavailable(*latency)) return tr("No answer");
            return {};
        };
        const auto header = [this](const QString &text) {
            auto *action = m_serverMenu->addAction(text);
            action->setEnabled(false);
        };

        const auto options = Servers::ServerChoice::instance()->options();
        auto previous = Servers::ServerChoice::Option::Section::Auto;
        for (const auto &option : options) {
            using Section = Servers::ServerChoice::Option::Section;
            QString value;
            switch (option.section) {
                case Section::Auto:
                    // Connected through «Авто»: where it went.
                    if (option.selected && ConnectionModel::instance()->phase() == ConnectionModel::Phase::Protected) {
                        value = crownTrayAutoPick();
                    }
                    break;
                case Section::Country:
                case Section::Mine:
                case Section::Whitelist: value = pingText(option.latency); break;
            }
            if (option.section != previous) {
                if (previous == Section::Auto) m_serverMenu->addSeparator();
                if (option.section == Section::Mine) header(tr("My servers"));
                if (option.section == Section::Whitelist) header(tr("For whitelists"));
                previous = option.section;
            }
            // Two subscriptions may both have a country: the subscription tells them apart.
            const QString title = option.section == Section::Country && !option.subtitle.isEmpty()
                                      ? QStringLiteral("%1 · %2").arg(option.title, option.subtitle)
                                      : option.title;
            auto *action = m_serverMenu->addAction(crownTrayItem(title, value));
            action->setCheckable(true);
            action->setChecked(option.selected);
            const auto choice = option.choice;
            connect(action, &QAction::triggered, this, [this, choice] { chooseServer(choice); });
        }
    }

    void CrownTray::fillModeMenu() {
        m_modeMenu->clear();
        auto *modes = TrafficModes::instance();
        const auto current = modes->current();
        for (const auto &option : modes->options()) {
            auto *action = m_modeMenu->addAction(crownTrayEscape(option.title));
            action->setCheckable(true);
            action->setChecked(option.mode == current);
            const auto mode = option.mode;
            connect(action, &QAction::triggered, this, [this, mode] { chooseMode(mode); });
        }
    }

    void CrownTray::chooseServer(const Servers::Choice &choice) {
        // As in «Серверы»: with the VPN on, a new choice reconnects; off, the next connection uses it.
        QString error;
        if (!Servers::ServerChoice::instance()->choose(choice, &error)) showError(error);
    }

    void CrownTray::chooseMode(TrafficModes::Mode mode) {
        QString error;
        if (!TrafficModes::instance()->select(mode, &error)) showError(error);
    }

    void CrownTray::pasteClipboard() {
        auto *window = Window();
        if (window == nullptr) return;
        ActivateWindow(window);
        // The click came from outside the window: what the clipboard holds is confirmed in it before anything is added.
        Importer::Of(window)->pasteClipboardConfirmed();
    }

    void CrownTray::showError(const QString &text) {
        auto *window = Window();
        if (window == nullptr || text.isEmpty()) return;
        ActivateWindow(window);
        Snackbar::Show(window, text);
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

    void CrownTray::applyLook() {
        const auto look = TrayLook::For(m_state, m_method, TrayLook::Current(), m_taskbar->light());
        // Linux's tray backend sends every icon on, the same one too: only a new look is set.
        if (m_lookSet && look == m_look) return;
        m_look = look;
        m_lookSet = true;
        m_blinkDim = false;
        m_icon->setIcon(iconFor(look, false));
        if (look.blink) m_blink->start();
        else m_blink->stop();
    }

    QIcon CrownTray::iconFor(const TrayLook::Look &look, bool dim) {
        const QString key = look.name + (dim ? QStringLiteral("/dim") : QString()) + (look.mask ? QStringLiteral("/mask") : QString());
        if (const auto it = m_icons.constFind(key); it != m_icons.cend()) return it.value();

        // Every size rendered for the trays: Qt picks the one the tray asks for (16 px at 100 %, 24 px at 150 %, …).
        QIcon icon;
        for (const int size : TrayLook::Sizes()) {
            const QPixmap crown(TrayLook::Resource(look.name, size));
            if (!dim) {
                icon.addPixmap(crown);
                continue;
            }
            QPixmap faint(crown.size());
            faint.fill(Qt::transparent);
            QPainter painter(&faint);
            painter.setOpacity(0.3);
            painter.drawPixmap(0, 0, crown);
            painter.end();
            icon.addPixmap(faint);
        }
        icon.setIsMask(look.mask);
        m_icons.insert(key, icon);
        return icon;
    }

}
