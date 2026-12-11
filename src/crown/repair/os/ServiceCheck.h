#pragma once

#include <QString>

#include "src/crown/repair/os/OsCheck.h"

// «Служба TUN» (step `service`) and the primitives of its fix (`service_started`). Synchronous: call them from a worker
// thread, never the UI thread; each returns within 10 s.
//
// The TUN service is whatever lets the core run TUN without a prompt at connect (ADR 0005), the same thing that
// Crown::Ui::ConnectionMethod::ServiceAvailable asks about:
// - Windows: the core elevation grant (Sys::CoreElevation), a scheduled task the installer registers. Not granted or stale
//   (the core changed since) — missing; the task disabled — stopped.
// - Linux: the systemd unit the packages ship, throne.service, once someone enabled it (the packages leave it disabled).
//   Enabled and inactive or failed — stopped; not enabled — TUN goes through pkexec at connect, there is no service to check.
// - macOS: no service yet (ADR 0005).
// Wherever the core already has the rights (an elevated Crown, a setuid or setcap core), TUN needs no service: ok.
namespace Crown::Repair::Os {

    // tun: the chosen connection method is TUN (ConnectionMethod::Current()). corePrivileged:
    // ConnectionManager::tunPrivileged(). Both are read by the caller on the UI thread.
    CheckResult CheckService(bool tun, bool corePrivileged);

    struct ServiceAction {
        bool ok = false;
        // The service's state changed: only then may the rollback call StopTunService().
        bool changed = false;
        // For the user when !ok, translated.
        QString error;
    };

    // Starts the installed, stopped service as this user, without UAC: enables the Windows task, or
    // `systemctl --no-ask-password start` on Linux. Already running: ok, unchanged. No right to do it: !ok with why.
    // Not StartService: <windows.h> turns that name into StartServiceW in every file that includes it.
    ServiceAction StartTunService();

    // The rollback of StartTunService(), only after it returned changed: the service was stopped before «Починка».
    ServiceAction StopTunService();

} // namespace Crown::Repair::Os
