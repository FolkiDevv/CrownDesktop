#pragma once

#include <QString>
#include <QStringList>

// The OS steps of «Починка» that the client runs itself (the core answers `client` for them): their result and the pure
// decisions behind it. Keys are the repair API's vocabulary (#84, core/crown/api/crown.proto); the run (#94) copies them into
// RepairStepResult. Nothing here touches the OS: the probes live in OsPlatform, the glue in ServiceCheck and FirewallCheck.
namespace Crown::Repair::Os {

    namespace Key {
        // Statuses.
        inline constexpr char Ok[] = "ok";
        inline constexpr char Warn[] = "warn";
        inline constexpr char Fail[] = "fail";
        inline constexpr char Skipped[] = "skipped";
        // Skip reasons.
        inline constexpr char NotApplicable[] = "not_applicable";
        inline constexpr char UnsupportedOs[] = "unsupported_os";
        // Findings.
        inline constexpr char ServiceMissing[] = "service_missing";
        inline constexpr char ServiceStopped[] = "service_stopped";
        inline constexpr char FirewallBlock[] = "firewall_block";
        // Fixes.
        inline constexpr char ServiceStarted[] = "service_started";
    }

    // One step's outcome. finding is set with Fail, skip with Skipped; note is for the report (machine words, rule names).
    struct CheckResult {
        QString status;
        QString finding;
        QString skip;
        QString note;
    };

    // What the OS says about the TUN service: the Windows scheduled task of the core elevation grant, the Linux systemd unit.
    enum class ServiceState {
        Missing,
        Stopped,
        Running,
        // The probe failed (note says how): neither a finding nor a pass.
        Unknown,
    };

    struct ServiceProbe {
        ServiceState state = ServiceState::Unknown;
        QString note;
    };

    // The «Служба TUN» step. tun: the chosen connection method is TUN. corePrivileged: TUN runs without the service (the core
    // already has the rights: an elevated Crown, a setuid or setcap core), as ConnectionMethod::ServiceAvailable says.
    // serviceSupported: this OS has a TUN service in use (not macOS; on Linux, an enabled or running unit); probe.note goes along.
    CheckResult DecideService(bool tun, bool corePrivileged, bool serviceSupported, const ServiceProbe &probe);

    // The «Брандмауэр» step. supported: Windows. blockingRules: names of enabled outbound block rules for Crown or its core in
    // an active firewall profile. error: the policy could not be read.
    CheckResult DecideFirewall(bool supported, const QStringList &blockingRules, const QString &error);

} // namespace Crown::Repair::Os
