#include "src/crown/repair/os/ServiceCheck.h"

#include <QCoreApplication>

#include "src/crown/repair/os/OsPlatform.h"

#ifdef Q_OS_WIN
#include "include/sys/CoreElevation.hpp"
#endif

namespace Crown::Repair::Os {

    namespace {
#ifdef Q_OS_LINUX
        // dist/linux/throne.service, which the deb and rpm packages install disabled.
        QString repairServiceUnit() {
            return QStringLiteral("throne.service");
        }
#endif

        ServiceAction repairServiceFailed(const QString &error) {
            return ServiceAction{false, false, error};
        }

        ServiceAction repairServiceNotInstalled() {
            return repairServiceFailed(QCoreApplication::translate("Crown::Repair::Os",
                                                                   "The TUN service is not installed. Reinstall Crown, or connect "
                                                                   "through the system proxy."));
        }

#ifdef Q_OS_WIN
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
#endif
    } // namespace

    CheckResult CheckService(bool tun, bool corePrivileged) {
        if (!tun || corePrivileged) return DecideService(tun, corePrivileged, true, {});
#if defined(Q_OS_WIN)
        return DecideService(tun, corePrivileged, true, repairServiceProbe());
#elif defined(Q_OS_LINUX)
        const ServiceProbe probe = Platform::SystemdUnit(repairServiceUnit());
        // Not enabled: TUN asks for the rights at connect (pkexec), as on macOS.
        return DecideService(tun, corePrivileged, probe.state != ServiceState::Missing, probe);
#else
        return DecideService(tun, corePrivileged, false, {});
#endif
    }

    ServiceAction StartTunService() {
#if defined(Q_OS_WIN)
        const ServiceProbe probe = repairServiceProbe();
        switch (probe.state) {
            case ServiceState::Running:
                return ServiceAction{true, false, {}};
            case ServiceState::Missing:
                return repairServiceNotInstalled();
            case ServiceState::Unknown:
                return repairServiceFailed(QCoreApplication::translate("Crown::Repair::Os",
                                                                       "Crown could not read the state of the TUN service: %1.")
                                               .arg(probe.note));
            case ServiceState::Stopped:
                break;
        }
        return repairServiceSetEnabled(true);
#elif defined(Q_OS_LINUX)
        const QString unit = repairServiceUnit();
        const ServiceProbe probe = Platform::SystemdUnit(unit);
        if (probe.state == ServiceState::Running) return ServiceAction{true, false, {}};
        if (probe.state == ServiceState::Missing) return repairServiceNotInstalled();
        if (const QString error = Platform::SystemctlRun(QStringLiteral("start"), unit); !error.isEmpty()) {
            return repairServiceFailed(QCoreApplication::translate("Crown::Repair::Os", "The system did not let Crown start %1: %2")
                                           .arg(unit, error));
        }
        return ServiceAction{true, true, {}};
#else
        return repairServiceNotInstalled();
#endif
    }

    ServiceAction StopTunService() {
#if defined(Q_OS_WIN)
        return repairServiceSetEnabled(false);
#elif defined(Q_OS_LINUX)
        const QString unit = repairServiceUnit();
        if (const QString error = Platform::SystemctlRun(QStringLiteral("stop"), unit); !error.isEmpty()) {
            return repairServiceFailed(QCoreApplication::translate("Crown::Repair::Os", "The system did not let Crown stop %1: %2")
                                           .arg(unit, error));
        }
        return ServiceAction{true, true, {}};
#else
        return repairServiceNotInstalled();
#endif
    }

} // namespace Crown::Repair::Os
