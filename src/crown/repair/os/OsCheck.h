#pragma once

#include <QJsonObject>
#include <QString>
#include <QStringList>

// The OS steps of «Починка» that the client runs itself (the core answers `client` for them): their result and the pure
// decisions behind it. Keys are the repair API's vocabulary (#84, core/crown/api/crown.proto); the run (#94) copies them into
// RepairStepResult. Nothing here touches the OS: the probes live in OsPlatform, the glue in ServiceCheck, FirewallCheck,
// ConflictCheck and ProxyPortCheck.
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
        inline constexpr char OtherTun[] = "other_tun";
        inline constexpr char OtherClient[] = "other_client";
        inline constexpr char ForeignProxy[] = "foreign_proxy";
        inline constexpr char StaleProxy[] = "stale_proxy";
        inline constexpr char PortBusy[] = "port_busy";
        // Fixes.
        inline constexpr char ServiceStarted[] = "service_started";
        inline constexpr char StaleProxyCleared[] = "stale_proxy_cleared";
        inline constexpr char PortChanged[] = "port_changed";
    }

    // The connection methods of the contract's `connection_method` input.
    namespace Method {
        inline constexpr char Tun[] = "tun";
        inline constexpr char SystemProxy[] = "system_proxy";
        // «Только прокси» (#165): neither TUN nor the system proxy.
        inline constexpr char ProxyOnly[] = "proxy_only";
    }

    // One step's outcome. findings are set with Fail or Warn, skip with Skipped; note is for the report (machine words, rule
    // names, the English text as RepairReport.kt).
    struct CheckResult {
        QString status = QString::fromLatin1(Key::Ok);
        QStringList findings;
        QString skip;
        QString note;

        bool has(const char *finding) const { return findings.contains(QLatin1String(finding)); }

        QJsonObject toJson() const;
    };

    // What the OS says about the TUN service: the Windows scheduled task of the core elevation grant.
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
    // serviceSupported: this OS has a TUN service (Windows; on Linux and macOS TUN asks for the rights at connect).
    CheckResult DecideService(bool tun, bool corePrivileged, bool serviceSupported, const ServiceProbe &probe);

    // The «Брандмауэр» step. supported: Windows. blockingRules: names of enabled outbound block rules for Crown or its core in
    // an active firewall profile. error: the policy could not be read.
    CheckResult DecideFirewall(bool supported, const QStringList &blockingRules, const QString &error);

} // namespace Crown::Repair::Os
