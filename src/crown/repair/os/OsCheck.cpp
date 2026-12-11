#include "src/crown/repair/os/OsCheck.h"

namespace Crown::Repair::Os {

    namespace {
        CheckResult repairOsResult(const char *status, const char *finding = "", const char *skip = "", const QString &note = {}) {
            return CheckResult{QString::fromLatin1(status), QString::fromLatin1(finding), QString::fromLatin1(skip), note};
        }
    }

    CheckResult DecideService(bool tun, bool corePrivileged, bool serviceSupported, const ServiceProbe &probe) {
        if (!tun) return repairOsResult(Key::Skipped, "", Key::NotApplicable);
        // The core has the rights already: TUN connects without the service, as in ConnectionMethod::ServiceAvailable.
        if (corePrivileged) return repairOsResult(Key::Ok, "", "", QStringLiteral("core_privileged"));
        if (!serviceSupported) return repairOsResult(Key::Skipped, "", Key::UnsupportedOs, probe.note);
        switch (probe.state) {
            case ServiceState::Missing:
                return repairOsResult(Key::Fail, Key::ServiceMissing, "", probe.note);
            case ServiceState::Stopped:
                return repairOsResult(Key::Fail, Key::ServiceStopped, "", probe.note);
            case ServiceState::Running:
                return repairOsResult(Key::Ok, "", "", probe.note);
            case ServiceState::Unknown:
                break;
        }
        return repairOsResult(Key::Warn, "", "", probe.note);
    }

    CheckResult DecideFirewall(bool supported, const QStringList &blockingRules, const QString &error) {
        if (!supported) return repairOsResult(Key::Skipped, "", Key::UnsupportedOs);
        if (!blockingRules.isEmpty()) return repairOsResult(Key::Fail, Key::FirewallBlock, "", blockingRules.join(QStringLiteral("; ")));
        if (!error.isEmpty()) return repairOsResult(Key::Warn, "", "", error);
        return repairOsResult(Key::Ok);
    }

} // namespace Crown::Repair::Os
