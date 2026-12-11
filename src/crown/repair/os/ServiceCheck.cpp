#include "src/crown/repair/os/ServiceCheck.h"

#include <QCoreApplication>

#ifdef Q_OS_WIN
#include "include/sys/CoreElevation.hpp"
#include "src/crown/repair/os/OsPlatform.h"
#endif

namespace Crown::Repair::Os {

    namespace {
        ServiceAction repairServiceFailed(const QString &error) {
            return ServiceAction{false, false, error};
        }

#ifdef Q_OS_WIN
        ServiceAction repairServiceNotInstalled() {
            return repairServiceFailed(QCoreApplication::translate("Crown::Repair::Os",
                                                                   "The TUN service is not installed. Reinstall Crown, or connect "
                                                                   "through the system proxy."));
        }

        // The task's state, or why there is none: the grant decides whether the task belongs to this Crown at all.
        ServiceProbe repairServiceProbe() {
            Sys::CoreElevation::Invalidate();
            switch (Sys::CoreElevation::CurrentStatus()) {
                case Sys::CoreElevation::Status::Unsupported:
                case Sys::CoreElevation::Status::NotGranted:
                    return {ServiceState::Missing, QStringLiteral("not_granted")};
                case Sys::CoreElevation::Status::Stale:
                    return {ServiceState::Missing, QStringLiteral("grant_stale")};
                case Sys::CoreElevation::Status::Granted:
                    break;
            }
            ServiceProbe probe = Platform::ScheduledTask(Sys::CoreElevation::TaskName());
            // The task is there and enabled, yet the core it started had no rights: starting it again cannot help.
            if (probe.state == ServiceState::Running && Sys::CoreElevation::GrantIneffective()) {
                probe = {ServiceState::Missing, QStringLiteral("grant_ineffective")};
            }
            return probe;
        }

        ServiceAction repairServiceSetEnabled(bool enabled) {
            const QString task = Sys::CoreElevation::TaskName();
            const QString error = Platform::SetScheduledTaskEnabled(task, enabled);
            if (error.isEmpty()) return ServiceAction{true, true, {}};
            if (error == QLatin1String("task_missing")) return repairServiceNotInstalled();
            if (error == QLatin1String("access_denied")) {
                return repairServiceFailed(QCoreApplication::translate("Crown::Repair::Os",
                                                                       "Windows did not let this account change the TUN service. "
                                                                       "Ask an administrator of this computer to enable the "
                                                                       "«%1» task in Task Scheduler.")
                                               .arg(task));
            }
            return repairServiceFailed(QCoreApplication::translate("Crown::Repair::Os", "Crown could not change the TUN service: %1.")
                                           .arg(error));
        }
#else
        ServiceAction repairServiceUnsupported() {
            return repairServiceFailed(QCoreApplication::translate("Crown::Repair::Os",
                                                                   "This system has no TUN service: TUN asks for administrator "
                                                                   "rights when it connects."));
        }
#endif
    } // namespace

    CheckResult CheckService(bool tun, bool corePrivileged) {
#ifdef Q_OS_WIN
        if (!tun || corePrivileged) return DecideService(tun, corePrivileged, true, {});
        return DecideService(tun, corePrivileged, true, repairServiceProbe());
#else
        return DecideService(tun, corePrivileged, false, {});
#endif
    }

    ServiceAction StartTunService() {
#ifdef Q_OS_WIN
        const ServiceProbe probe = repairServiceProbe();
        switch (probe.state) {
            case ServiceState::Running:
                return ServiceAction{true, false, {}};
            case ServiceState::Missing:
                if (probe.note == QLatin1String("grant_ineffective")) {
                    return repairServiceFailed(QCoreApplication::translate("Crown::Repair::Os",
                                                                           "The TUN service is installed, but the VPN core still "
                                                                           "did not get administrator rights through it. The log "
                                                                           "shows why."));
                }
                return repairServiceNotInstalled();
            case ServiceState::Unknown:
                return repairServiceFailed(QCoreApplication::translate("Crown::Repair::Os",
                                                                       "Crown could not read the state of the TUN service: %1.")
                                               .arg(probe.note));
            case ServiceState::Stopped:
                break;
        }
        return repairServiceSetEnabled(true);
#else
        return repairServiceUnsupported();
#endif
    }

    ServiceAction StopTunService() {
#ifdef Q_OS_WIN
        return repairServiceSetEnabled(false);
#else
        return repairServiceUnsupported();
#endif
    }

} // namespace Crown::Repair::Os
