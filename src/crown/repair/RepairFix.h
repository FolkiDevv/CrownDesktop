#pragma once

#include <functional>
#include <optional>

#include <QString>

// One reversible automatic fix of «Починка» (connection-repair "Безопасные автоматические исправления"), as
// S/repair/RepairFixes.kt of Crown for Android: a setting of Crown changed to a value that may help, checked again, and
// put back when the check still fails ("Откат неудачного исправления") or when the user stops «Починка».
//
// Pure: no Throne type here, so the self-test (RepairJournalSelftest.cpp) builds without the app.
namespace Crown::Repair {

    // The keys of the steps and fixes, as the contract of the «Починка» API (#84, core/crown/api/crown.proto) names
    // them. Only those the journal and the fixes of the client use.
    namespace Steps {
        inline const QString DnsDirect = QStringLiteral("dns_direct");
        inline const QString Subscription = QStringLiteral("subscription");
        inline const QString Servers = QStringLiteral("servers");
        inline const QString ProxyPort = QStringLiteral("proxy_port");
        inline const QString DnsVpn = QStringLiteral("dns_vpn");
        inline const QString SitesVpn = QStringLiteral("sites_vpn");
    } // namespace Steps

    namespace Fixes {
        inline const QString SwitchedServer = QStringLiteral("switched_server");
        inline const QString DirectDnsWhitelisted = QStringLiteral("direct_dns_whitelisted");
        inline const QString VpnDnsAlternative = QStringLiteral("vpn_dns_alternative");
        inline const QString SubscriptionUpdated = QStringLiteral("subscription_updated");
        inline const QString MtuLowered = QStringLiteral("mtu_lowered");
        inline const QString PortChanged = QStringLiteral("port_changed");
    } // namespace Fixes

    // A setting an automatic fix changed: its name and the values before and after, as the report shows them (DNS
    // servers, MTU and the port as they are, a server by its id, never its address).
    struct FixChange {
        QString setting;
        QString before;
        QString after;
    };

    // The outcome of a light recheck (RepairFix::recheck): whether the check passes now and, when not, its finding.
    struct RecheckResult {
        bool ok = false;
        QString finding;
    };

    // Kotlin's RepairFix. The value to put back is read when the fix is made (before apply), so restore works even after
    // an apply that did not finish (stopped or timed out half way). Main thread, like the settings it writes.
    class RepairFix {
    public:
        virtual ~RepairFix() = default;

        virtual QString kind() const = 0;

        // The setting the fix changes, with its value before and after (the report, and the journal file); none when it
        // changes no setting.
        virtual std::optional<FixChange> change() const { return std::nullopt; }

        using ApplyDone = std::function<void(bool ok, const QString &error)>;

        // Makes the change and lets the running VPN take it up (a restart, waited for); done runs once, on the main
        // thread, with false when the VPN did not connect again.
        virtual void apply(const ApplyDone &done) = 0;

        // Puts the value read before apply back. Quick and never waiting: a running VPN takes the restored values up in
        // ClientRepairFixes::settle, once for everything restored together. False (with why in error) when the value
        // could not be written: the journal keeps the change for a retry.
        virtual bool restore(QString *error) = 0;

        // Whether the fix has a check lighter than the whole step again; without one the step runs again.
        virtual bool hasRecheck() const { return false; }
        virtual void recheck(const std::function<void(const RecheckResult &)> &done) { done({}); }

        // Whether the setting still holds the value this fix wrote. A rollback puts the old value back only then (compare
        // and set): when something else changed the setting since (a later run, the user) the change is superseded and
        // the newer value is kept. True for a fix that writes nothing a later change could supersede.
        virtual bool stillApplied() const { return true; }

        // Whether restore reverses the fix's effect. False for provider content that stays after a rollback (an updated
        // subscription): a stop then does not report the fix as undone.
        virtual bool reversible() const { return true; }
    };

} // namespace Crown::Repair
