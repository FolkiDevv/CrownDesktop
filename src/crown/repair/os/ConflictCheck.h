#pragma once

#include "OsCheck.h"

#include <QList>
#include <QString>

// «Починка», step `other_vpn` «Другие VPN и прокси-клиенты» (#90). Another VPN or a second client takes the traffic or the
// ports Crown needs. Nothing here changes them: another app's VPN is the user's, the screen only offers a button to the VPN
// settings (connection-repair: «Чужие VPN, прокси и правила брандмауэра — только кнопкой»). Synchronous, any thread but
// the UI one, each well within 10 s.
namespace Crown::Repair::Os {
    struct TunAdapter {
        QString name;
        QString description;
    };

    struct ClientProcess {
        QString name;
        qint64 pid = 0;
    };

    // Up tunnel interfaces (TUN, TAP, WireGuard; PPP only beside another default route, as PPPoE is the uplink itself)
    // that carry a default route (0/0 or the halves 0/1 + 128/1, any
    // routing table): Windows — adapters of the Wintun/TAP/WireGuard/PPP kind; Linux — tun/tap/wg/ppp devices; macOS —
    // utun/tun/wg/ppp/ipsec interfaces. ownTunActive: Crown's own VPN runs in TUN mode now, so Crown's adapter
    // (Sys::HostTun::kTunName; on macOS every utun, whose name sing-box does not choose) is left out.
    QList<TunAdapter> ForeignTunAdapters(bool ownTunActive);

    // Running Throne, nekoray or nekobox, a second Crown (this executable's name, another pid), and a headless Throne
    // published through Sys::HostPresence.
    QList<ClientProcess> OtherClients();

    // `other_vpn`: fail with other_tun and/or other_client, else ok.
    // The button for it is the screen's (#88): RepairActions::ForStep, «Открыть параметры VPN».
    CheckResult CheckOtherVpn(bool ownTunActive);
} // namespace Crown::Repair::Os
