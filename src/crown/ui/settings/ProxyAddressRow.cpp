#include "src/crown/ui/settings/ProxyAddressRow.h"

#include <QClipboard>
#include <QGuiApplication>
#include <QHBoxLayout>
#include <QLabel>

#include "include/engine/EngineEvents.h"
#include "include/engine/EngineHost.h"
#include "include/engine/connection/ConnectionManager.h"
#include "include/global/Configs.hpp"
#include "src/crown/connection/LocalProxy.h"
#include "src/crown/ui/widgets/Buttons.h"
#include "src/crown/ui/widgets/Overlays.h"

namespace Crown::Ui {

    ProxyAddressRow::ProxyAddressRow(QWidget *parent)
        : SettingsRow(tr("Proxy address"), {}, parent),
          m_address(MakeText({}, TextRole::Mono)),
          m_copy(new TextButton(tr("Copy"))) {
        auto *trailing = new QWidget(this);
        auto *layout = new QHBoxLayout(trailing);
        layout->setContentsMargins(0, 0, 0, 0);
        layout->setSpacing(8);
        m_address->setParent(trailing);
        m_address->setWordWrap(false);
        m_address->setTextInteractionFlags(Qt::TextSelectableByMouse);
        m_copy->setParent(trailing);
        m_copy->setAccessibleName(tr("Copy the proxy address"));
        layout->addWidget(m_address, 0, Qt::AlignVCenter);
        layout->addWidget(m_copy, 0, Qt::AlignVCenter);
        setTrailing(trailing);

        connect(m_copy, &TextButton::clicked, this, &ProxyAddressRow::copy);
        connect(Engine::EngineEvents::instance(), &Engine::EngineEvents::settingsChanged, this, [this](const QStringList &keys) {
            static const QStringList watched{QStringLiteral("inbound_address"), QStringLiteral("inbound_socks_port"),
                                             QStringLiteral("disable_mixed_inbound"), QStringLiteral("random_inbound_port")};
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
        if (settings->disable_mixed_inbound) return {};
        return LocalProxy::Endpoint(settings->inbound_address, settings->inbound_socks_port);
    }

    void ProxyAddressRow::refresh() {
        const QString address = CurrentAddress();
        m_address->setText(address);
        m_address->setVisible(!address.isEmpty());
        m_copy->setVisible(!address.isEmpty());
        setSubtitle(address.isEmpty() ? tr("The local proxy is turned off in the classic interface's settings")
                                      : tr("HTTP and SOCKS5. Enter it in the settings of the program you need"));
    }

    void ProxyAddressRow::copy() {
        const QString address = CurrentAddress();
        if (address.isEmpty()) return;
        QGuiApplication::clipboard()->setText(address);
        Snackbar::Show(this, tr("Address %1 copied").arg(address));
    }

}
