#pragma once

#include <functional>
#include <memory>

#include <QStringList>

#include "src/crown/repair/RepairFix.h"
#include "src/crown/repair/RepairJournal.h"

// The automatic fixes of «Починка» that change settings of the client (S/repair/DeviceRepairFixes.kt of Crown for
// Android, connection-repair "Безопасные автоматические исправления"): only Crown's own settings, each read before it is
// changed so it can be put back. Which fix a finding calls for (fixesFor) is the run's (#94); here are the fixes, their
// rollback, settle, and the rollback of an interrupted run at the start of the client.
//
// A running VPN takes each change up at once (a restart of the profile through the connection model, waited for): a fix
// whose VPN does not connect again is no fix and is put back. Main thread only, like Throne's settings.
namespace Crown::Repair {

    class ClientRepairFixes : public Settler, public std::enable_shared_from_this<ClientRepairFixes> {
    public:
        // One per run of «Починка».
        static std::shared_ptr<ClientRepairFixes> create();

        // The keys of the settings the fixes write (FixChange::setting and the journal file).
        static const QString DirectDnsKey;   // Throne's direct_dns
        static const QString RemoteDnsKey;   // remote_dns
        static const QString MtuKey;         // vpn_mtu
        static const QString ServerKey;      // the server of the simple interface, by profile id
        static const QString PortKey;        // inbound_socks_port

        // «DNS напрямую» does not answer → the direct DNS becomes the first whitelisted DNS server of the check
        // configuration. nullptr when there is none or it is in place already.
        std::shared_ptr<RepairFix> directDns(const QStringList &whitelistDns);
        // The same with the configuration bundled with the client (CheckConfig::WhitelistDns).
        std::shared_ptr<RepairFix> directDns();

        // «DNS через VPN» does not answer → the remote DNS becomes another well-known one. nullptr while the VPN is off
        // or the routing profile in effect brings its own DNS (the global setting does not reach the VPN then).
        std::shared_ptr<RepairFix> remoteDns();

        // «Сайты через VPN» do not open → the TUN's MTU becomes 1280. Only with the TUN connection method (the system
        // proxy has no tunnel) and an MTU above it.
        std::shared_ptr<RepairFix> lowerMtu();

        // «Доступность серверов»: the current server does not answer → chosenId, which did. Its recheck is testServer of
        // that server alone (the run's light URL test: answers or not). nullptr when chosenId is the current one.
        using TestServer = std::function<void(int profileId, const std::function<void(bool answers)> &done)>;
        std::shared_ptr<RepairFix> switchServer(int chosenId, TestServer testServer);

        // «Подписка» or «Доступность серверов» → every subscription is updated now (GroupService::UpdateAll), once per
        // run. Provider content: not reversible. nullptr when there is no subscription or it ran in this run already.
        std::shared_ptr<RepairFix> subscriptionUpdate();

        // «Системный прокси и порт»: the local port is busy → a free one (PickFreePort).
        std::shared_ptr<RepairFix> portChanged();
        // The same to the port after, which the run picked off the main thread (Os::PickFreePort of #90).
        std::shared_ptr<RepairFix> portChanged(int after);

        // After values were put back: with wait, until the restart they owe was made and the connection is «Защищено»
        // again (at most 120 s); without wait (the stop) the restart is started and nothing is waited for. A connection
        // that is off reads the values at its next start. done runs once, on the main thread.
        void settle(bool wait, const std::function<void()> &done) override;

        // At most this long for «Защищено» after a restart (connection-repair, the time limit of a fix).
        static constexpr int kSettleMs = 120000;
        // connection-repair: «снижение MTU до 1280».
        static constexpr int kSafeMtu = 1280;
        // Well-known DNS-over-HTTPS servers by address (no lookup needed); the first one that differs is tried.
        static const QStringList RemoteDnsAlternatives;

        // ---- the app

        // Throne's and Crown's settings by the keys above.
        static SettingAccess Settings();
        // The journal file of the data directory, one per process.
        static std::shared_ptr<JournalFile> File();
        // At the start of the client, before the first Start: puts back what an interrupted run left (RecoverInterrupted).
        static void RecoverAtStart();
        // A test hook for the live check of the journal (#91) until the run of «Починка» (#94) exists: with
        // CROWN_REPAIR_DEBUG_APPLY=vpn_dns_alternative (or direct_dns_whitelisted, mtu_lowered) in the environment, the
        // client records and applies that fix once at its start, without its preconditions, and never rolls it back
        // itself — as a run killed after the fix. The next start without the variable puts the value back. Only in a build
        // configured with -DCROWN_REPAIR_TEST_HOOK=ON; elsewhere it does nothing.
        static void DebugApplyFromEnvironment();
        // A free local TCP port; 0 when none could be had. A stand-in until the primitive of #90.
        static int PickFreePort();

    private:
        ClientRepairFixes() = default;

        friend class ClientSettingFix;

        // A value was put back: the running connection owes a restart (restart) or only a wait for «Защищено» (the
        // server, whose write restarts by itself).
        void owe(bool restart);
        // Lets the connection take a change up and waits until it is «Защищено» again; true when it is (or is off).
        void takeUp(const QString &why, bool restart, const std::function<void(bool ok)> &done);

        bool m_owedRestart = false;
        bool m_owedWait = false;
        // The subscriptions were updated in this run already.
        bool m_subscriptionsUpdated = false;
    };

} // namespace Crown::Repair
