#include "src/crown/ui/settings/ProxyAddressRow.h"

#include <QClipboard>
#include <QGuiApplication>
#include <QLabel>
#include <QMimeData>
#include <QPointer>

#include "include/engine/EngineEvents.h"
#include "include/engine/EngineHost.h"
#include "include/engine/connection/ConnectionManager.h"
#include "include/global/Configs.hpp"
#include "src/crown/CrownSettings.h"
#include "src/crown/connection/LocalProxy.h"
#include "src/crown/ui/settings/ConnectionMethod.h"
#include "src/crown/ui/widgets/Buttons.h"
#include "src/crown/ui/widgets/FlowLayout.h"
#include "src/crown/ui/widgets/Overlays.h"

namespace {

    enum class CrownProxyCopy { Http, Socks5, Address };

}

namespace Crown::Ui {

    ProxyAddressRow::ProxyAddressRow(QWidget *parent)
        : SettingsRow(tr("Proxy address"), {}, parent),
          m_address(MakeText({}, TextRole::Mono)),
          m_copy(new TextButton(tr("Copy"))) {
        auto *trailing = new QWidget(this);
        // In a narrow window «Копировать» goes under the address instead of past the edge.
        auto *layout = new FlowLayout(trailing, 8);
        layout->setPlacement(FlowLayout::Placement::Right);
        m_address->setParent(trailing);
        m_address->setWordWrap(false);
        m_address->setTextInteractionFlags(Qt::TextSelectableByMouse);
        m_copy->setParent(trailing);
        m_copy->setAccessibleName(tr("Copy a link to the proxy"));
        layout->addWidget(m_address);
        layout->addWidget(m_copy);
        setTrailing(trailing);

        connect(m_copy, &TextButton::clicked, this, [this] { ShowCopyMenu(m_copy); });
        connect(CrownSettings::instance(), &CrownSettings::changed, this, [this](const QString &key) {
            if (key == ConnectionMethod::Key) refresh();
        });
        connect(Engine::EngineEvents::instance(), &Engine::EngineEvents::settingsChanged, this, [this](const QStringList &keys) {
            static const QStringList watched{QStringLiteral("inbound_address"), QStringLiteral("inbound_socks_port"),
                                             QStringLiteral("disable_mixed_inbound"), QStringLiteral("random_inbound_port"),
                                             QStringLiteral("inbound_auth"), QStringLiteral("inbound_user"), QStringLiteral("inbound_pass")};
            for (const auto &key : keys) {
                if (watched.contains(key)) {
                    refresh();
                    return;
                }
            }
        });
        // The random port a launch picks is announced by statusChanged only.
        connect(Engine::host()->connection(), &Engine::ConnectionManager::statusChanged, this, &ProxyAddressRow::refresh);
        refresh();
    }

    QString ProxyAddressRow::CurrentAddress() {
        const auto &settings = Configs::dataManager->settingsRepo;
        // Classic can start proxy-only while Simple still remembers TUN. Only preview the saved method while idle.
        if (settings->disable_mixed_inbound || settings->runningWithoutMixed) return {};
        if (!Engine::host()->connection()->runningSnapshot() &&
            !settings->mixedInboundFor(ConnectionMethod::Effective() == ConnectionMethod::Method::Tun, settings->spmode_system_proxy)) return {};
        return LocalProxy::Endpoint(settings->inbound_address, settings->inbound_socks_port);
    }

    QString ProxyAddressRow::DisabledReason() {
        const auto &settings = Configs::dataManager->settingsRepo;
        if (settings->disable_mixed_inbound)
            return tr("The local proxy is turned off in the classic interface's settings");
        if (settings->runningWithoutMixed && settings->mixedInboundFor(settings->spmode_vpn, settings->spmode_system_proxy))
            return tr("Reconnect to start the local proxy.");
        return tr("To use the local proxy with TUN, enable authorization in the classic interface. Crown generates a login and password if the fields are empty.");
    }

    bool ProxyAddressRow::OpenToNetwork() {
        return LocalProxy::OpenToNetwork(Configs::dataManager->settingsRepo->inbound_address);
    }

    void ProxyAddressRow::ShowCopyMenu(QWidget *anchor, const QList<PopupMenu::Item> &extra) {
        if (CurrentAddress().isEmpty()) return;
        // The settings are read at the click: the menu may stay open across a change, and holds no login or password.
        const QPointer<QWidget> where(anchor);
        const auto copy = [where](CrownProxyCopy what) {
            const auto &settings = Configs::dataManager->settingsRepo;
            const QString address = CurrentAddress();
            if (address.isEmpty()) return;
            const bool auth = settings->inbound_auth;
            QString clip, shown;
            if (what == CrownProxyCopy::Address) {
                clip = address;
                shown = tr("Address %1 copied").arg(address);
            } else {
                const QString scheme = what == CrownProxyCopy::Http ? QStringLiteral("http") : QStringLiteral("socks5");
                const QString plain = LocalProxy::Link(scheme, settings->inbound_address, settings->inbound_socks_port);
                clip = auth ? LocalProxy::Link(scheme, settings->inbound_address, settings->inbound_socks_port, settings->inbound_user,
                                               settings->inbound_pass)
                            : plain;
                // The screen shows the link without the login and password.
                shown = auth ? tr("Link %1 with the login and password copied").arg(plain) : tr("Link %1 copied").arg(plain);
            }
            auto *mime = new QMimeData;
            mime->setText(clip);
#ifdef Q_OS_WIN
            if (auth && what != CrownProxyCopy::Address) {
                // The link carries the port's password: kept out of Windows' clipboard history and cloud clipboard.
                const QByteArray no(4, '\0');
                mime->setData(QStringLiteral("application/x-qt-windows-mime;value=\"CanIncludeInClipboardHistory\""), no);
                mime->setData(QStringLiteral("application/x-qt-windows-mime;value=\"CanUploadToCloudClipboard\""), no);
            }
#endif
            QGuiApplication::clipboard()->setMimeData(mime);
            if (where) Snackbar::Show(where, shown);
        };
        QList<PopupMenu::Item> items;
        items << PopupMenu::Item{tr("HTTP link"), [copy] { copy(CrownProxyCopy::Http); }};
        items << PopupMenu::Item{tr("SOCKS5 link"), [copy] { copy(CrownProxyCopy::Socks5); }};
        items << PopupMenu::Item{tr("Address without a scheme"), [copy] { copy(CrownProxyCopy::Address); }};
        items << extra;
        PopupMenu::Show(anchor, items);
    }

    void ProxyAddressRow::refresh() {
        const QString address = CurrentAddress();
        m_address->setText(address);
        m_address->setVisible(!address.isEmpty());
        m_copy->setVisible(!address.isEmpty());
        if (address.isEmpty()) {
            setSubtitle(DisabledReason());
            return;
        }
        QStringList lines{tr("HTTP and SOCKS5, while the VPN is on. Enter it in the settings of the program you need")};
        if (Configs::dataManager->settingsRepo->inbound_auth) {
            lines << tr("The port asks for a login and password: the copied links carry them, the address alone does not.");
        }
        if (OpenToNetwork()) lines << tr("The port is open to the local network: other devices can connect to it too.");
        setSubtitle(lines.join(QLatin1Char('\n')));
    }

}
