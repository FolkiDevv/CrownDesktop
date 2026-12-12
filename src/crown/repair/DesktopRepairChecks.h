#pragma once

#ifndef Q_MOC_RUN
#include <core/crown/api/crown.pb.h>
#endif

#include <memory>
#include <optional>

#include <QStringList>

#include "src/crown/repair/ClientRepairFixes.h"
#include "src/crown/repair/RepairEngine.h"

// The device side of the run of «Починка» on the desktop (#94; S/repair/DeviceRepairChecks.kt and DeviceRepairFixes.kt
// of Crown for Android): each step goes to the core (CrownRepairCheck), which answers the plan's skips and its own
// network checks; a step it hands back (status client) runs here:
//   other_vpn, proxy_port — the OS checks of #90; service, firewall — of #89;
//   subscription — the end and the traffic a subscription's provider reported (subscription-userinfo);
//   servers — Throne's URL test of every server, and the server for the checks through the VPN;
//   sites_vpn — the URL test of the running connection, looked at up to three times.
// For the checks through the VPN a VPN that is off is started on that server (journal: kept only while «Сайты через
// VPN» passes). fixesFor is the desktop's table of automatic fixes. Called on the engine's thread; what needs the main
// thread goes there (RepairThreads).
namespace Crown::Repair {

    class DesktopRepairChecks : public RepairChecks {
    public:
        // journal and stop are the run's; fixes is its ClientRepairFixes (made on the main thread). wlKeywords: the keywords
        // of the servers for whitelists (CrownGetCheckConfig, else the bundled ones). mayStartVpn: a VPN that is off may be
        // started for the checks through it (the user's run); a remote run (#109) leaves them «не проверено: vpn_off».
        DesktopRepairChecks(RepairJournal &journal, std::shared_ptr<StopSignal> stop, std::shared_ptr<ClientRepairFixes> fixes,
                            QStringList wlKeywords, bool mayStartVpn = true);

        StepResult run(const QString &step, const Done &done, const QDeadlineTimer &deadline) override;
        std::optional<QList<std::shared_ptr<RepairFix>>> fixesFor(const QString &step, const StepResult &result, const Done &done) override;
        bool apply(const std::shared_ptr<RepairFix> &fix, const QDeadlineTimer &deadline, QString *error) override;
        std::optional<RecheckResult> recheck(const std::shared_ptr<RepairFix> &fix, const QDeadlineTimer &deadline) override;
        void settle(bool wait, const QDeadlineTimer &deadline) override;

        // A VPN start for the checks through it (Kotlin's VPN_START_MS).
        static constexpr int kVpnStartMs = 75000;
        // How long a test session of another part of the app may keep the engine busy (BUSY_WAIT_MS).
        static constexpr int kBusyWaitMs = 60000;
        // The URL test of the running connection (SITES_WAIT_MS).
        static constexpr int kSitesWaitMs = 40000;
        // secondLook: the pause before a quick failure is looked at again, and what counts as quick.
        static constexpr int kSecondLookMs = 4000;
        static constexpr int kSecondLookQuickMs = 15000;

    private:
        crown::RepairInputs inputs() const;
        StepResult askCore(const QString &step, const Done &done, const crown::RepairInputs &inputs, const QDeadlineTimer &deadline) const;
        StepResult runClient(const QString &step, const Done &done, const QDeadlineTimer &deadline);
        StepResult subscription() const;
        StepResult servers(const Done &done, const QDeadlineTimer &deadline);
        StepResult sitesVpn(const QDeadlineTimer &deadline);
        // nullopt: the VPN is connected (or was started now); else why it is not.
        std::optional<QString> ensureVpn(const QString &step, const Done &done, const QDeadlineTimer &deadline);
        bool waitProtected(int ms, const QDeadlineTimer &deadline) const;
        // The delays of a URL test of ids by Throne's test runner (stored like any test); nullopt when it stayed busy.
        std::optional<QMap<int, int>> urlTest(const QList<int> &ids, const QDeadlineTimer &deadline);

        RepairJournal &m_journal;
        std::shared_ptr<StopSignal> m_stop;
        std::shared_ptr<ClientRepairFixes> m_fixes;
        QStringList m_wlKeywords;
        // Why the VPN could not be had for the checks through it; both checks share the answer.
        std::optional<QString> m_vpnProblem;
        bool m_mayStartVpn = true;
    };

    // Between the engine's results and the contract's messages.
    crown::RepairStepResult ToProto(const StepResult &result);
    StepResult FromProto(const crown::RepairStepResult &result);

    // The service fix (#89) and the stale proxy fix (#90) as journal entries: wrappers over the OS primitives.
    std::shared_ptr<RepairFix> MakeServiceStartFix();
    std::shared_ptr<RepairFix> MakeStaleProxyFix();

} // namespace Crown::Repair
