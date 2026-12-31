#include "src/crown/ui/settings/ProxySettings.h"

#include <QEvent>
#include <QHBoxLayout>

#include "include/engine/EngineEvents.h"
#include "include/engine/EngineHost.h"
#include "include/engine/connection/ConnectionManager.h"
#include "include/engine/services/SettingsService.h"
#include "include/global/Configs.hpp"
#include "include/ui/utils/SensitiveClipboard.h"
#include "src/crown/CrownSettings.h"
#include "src/crown/ui/pages/SettingsPage.h"
#include "src/crown/ui/settings/ConnectionMethod.h"
#include "src/crown/ui/settings/ProxyAddressRow.h"
#include "src/crown/ui/widgets/Overlays.h"
#include "src/crown/ui/widgets/Switch.h"

namespace Crown::Ui {
    using LocalProxy::Change;

    static bool proxyBusy() {
        const auto state = Engine::host()->connection()->connectionState();
        return state == Engine::ConnectionState::Connecting || state == Engine::ConnectionState::Stopping;
    }

    ProxySettings::ProxySettings(SettingsPage *page) : QObject(page) {
        using Slot = SettingsPage::Slot;
        m_proxy = new SettingsRow(tr("Use local proxy"));
        m_enabled = m_proxy->addSwitch(false);
        page->addRow(Slot::LocalProxy, m_proxy);
        connect(m_enabled, &Switch::toggled, this, [this](bool on) { apply(on ? Change::Enable : Change::Disable); });

        m_auth = new SettingsRow(tr("Require a password for the local proxy"),
                                 tr("Only apps with the login and password can use the proxy."));
        m_required = m_auth->addSwitch(true);
        page->addRow(Slot::AdvancedScreens, m_auth);
        connect(m_required, &Switch::toggled, this, [this](bool on) {
            if (on) return apply(Change::RequirePassword);
            m_required->setChecked(true);
            confirm(Change::RemovePassword);
        });

        m_warning = new SettingsRow(tr("Proxy without a password"),
                                    tr("Any app on this computer can use the VPN and see its exit address."));
        auto *protect = new TextButton(tr("Enable password"), TextButton::Style::Tonal);
        m_warning->setTrailing(protect);
        connect(protect, &TextButton::clicked, this, [this] { apply(Change::RequirePassword); });
        page->addRow(Slot::LocalProxy, m_warning);
        page->addRow(Slot::LocalProxy, new ProxyAddressRow(page));

        const auto copyButton = [this](bool password) {
            auto *copy = new TextButton(tr("Copy"));
            copy->setAccessibleName(password ? tr("Copy password") : tr("Copy login"));
            connect(copy, &TextButton::clicked, this, [this, password] {
                const auto &s = *Configs::dataManager->settingsRepo;
                if (!s.hasProxyCredentials()) return;
                SensitiveClipboard::Copy(password ? s.inbound_pass : s.inbound_user);
                Snackbar::Show(m_proxy, password ? tr("Password copied") : tr("Login copied"));
            });
            return copy;
        };
        m_login = new SettingsRow(tr("Login"));
        m_login->setSubtitleRole(TextRole::Mono);
        m_login->setTrailing(copyButton(false));
        page->addRow(Slot::LocalProxy, m_login);

        m_password = new SettingsRow(tr("Password"));
        m_password->setSubtitleRole(TextRole::Mono);
        auto *buttons = new QWidget;
        auto *layout = new QHBoxLayout(buttons);
        layout->setContentsMargins(0, 0, 0, 0);
        m_reveal = new TextButton(tr("Show"));
        connect(m_reveal, &TextButton::clicked, this, [this] { showPassword(!m_revealed); });
        layout->addWidget(m_reveal);
        layout->addWidget(copyButton(true));
        m_password->setTrailing(buttons);
        page->addRow(Slot::LocalProxy, m_password);
        m_password->installEventFilter(this);

        m_rotate = new SettingsRow(tr("New password"), tr("Update the password in apps that use this proxy."));
        m_rotate->setChevron(true);
        connect(m_rotate, &SettingsRow::clicked, this, [this] { confirm(Change::RotatePassword); });
        page->addRow(Slot::LocalProxy, m_rotate);

        auto *connection = Engine::host()->connection();
        connect(connection, &Engine::ConnectionManager::connectionStateChanged, this, &ProxySettings::refresh);
        connect(connection, &Engine::ConnectionManager::statusChanged, this, &ProxySettings::refresh);
        connect(CrownSettings::instance(), &CrownSettings::changed, this, [this](const QString &key) {
            if (key == ConnectionMethod::Key) refresh();
        });
        connect(Engine::EngineEvents::instance(), &Engine::EngineEvents::settingsChanged, this, [this](const QStringList &keys) {
            if (keys.contains(QStringLiteral("inbound_pass"))) showPassword(false);
            refresh();
        });
        refresh();
    }

    void ProxySettings::refresh() {
        const auto &s = *Configs::dataManager->settingsRepo;
        auto *connection = Engine::host()->connection();
        const bool tun = connection->runningSnapshot() ? connection->runningTun() : ConnectionMethod::Effective() == ConnectionMethod::Method::Tun;
        const bool needed = !tun || s.spmode_system_proxy;
        const bool on = s.mixedInboundFor(tun, s.spmode_system_proxy);
        const bool auth = s.hasProxyCredentials();
        const bool busy = proxyBusy();
        m_enabled->setChecked(on);
        m_proxy->setEnabled(!busy && !(needed && on));
        m_proxy->setSubtitle(needed && on ? tr("This connection method needs the proxy. Switch to TUN to turn it off.")
                             : on ? tr("Set the port and local network access in the classic interface.")
                                  : tr("Crown creates a login and password for apps on this computer. The proxy works while connected."));
        m_auth->setVisible(on);
        m_auth->setEnabled(!busy);
        m_required->setChecked(auth);
        m_warning->setVisible(on && !auth);
        m_warning->setEnabled(!busy);
        m_login->setVisible(on && auth);
        m_login->setSubtitle(on && auth ? BreakableText(s.inbound_user) : QString());
        m_password->setVisible(on && auth);
        showPassword(on && auth && m_revealed);
        m_rotate->setVisible(on && auth);
        m_rotate->setEnabled(!busy);
    }

    void ProxySettings::showPassword(bool visible) {
        m_revealed = visible;
        m_password->setSubtitle(visible ? BreakableText(Configs::dataManager->settingsRepo->inbound_pass) : QStringLiteral("••••••••"));
        m_reveal->setText(visible ? tr("Hide") : tr("Show"));
    }

    bool ProxySettings::eventFilter(QObject *watched, QEvent *event) {
        if (watched == m_password && event->type() == QEvent::Hide) showPassword(false);
        return QObject::eventFilter(watched, event);
    }

    void ProxySettings::confirm(Change change) {
        const bool remove = change == Change::RemovePassword;
        auto *dialog = new InWindowDialog(m_proxy);
        dialog->setTitle(remove ? tr("Remove the proxy password?") : tr("Create a new password?"));
        dialog->addParagraph(remove ? tr("Any app on this computer will be able to use the VPN and see its exit address. Crown will turn off local network access.")
                                    : tr("Apps using the old password will lose access until you enter the new one."));
        dialog->addButton(tr("Cancel"));
        dialog->addButton(remove ? tr("Remove password") : tr("Create password"), [this, change] { apply(change); });
        dialog->open();
    }

    void ProxySettings::apply(Change change) {
        if (proxyBusy()) return refresh();
        Engine::SettingsService::ApplyResult result;
        const auto error = Engine::SettingsService::Update([change](Configs::SettingsValues &s) { LocalProxy::Edit(s, change); },
                                                          {.interactive = true}, &result);
        if (error) Snackbar::Show(m_proxy, error->message);
        else if (result.restartNeeded) Engine::host()->connection()->applyPendingRestart();
        refresh();
    }
}
