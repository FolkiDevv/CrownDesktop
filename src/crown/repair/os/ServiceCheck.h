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
// - Linux and macOS: no service yet (ADR 0005); TUN asks for the rights at connect. The packages' throne.service is a
//   separate headless Throne: while it runs, it owns TUN and the desktop's TUN is refused (HostPresence::OtherHeadless), so
//   it is never started from here.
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

    // Starts the installed, stopped service as this user, without UAC: enables the Windows task. Already running: ok,
    // unchanged. No right to do it (an unelevated user, as a rule: an administrator registered the task) or no service on
    // this OS: !ok with why.
    // Not StartService: <windows.h> turns that name into StartServiceW in every file that includes it.
    ServiceAction StartTunService();

    // The rollback of StartTunService(), only after it returned changed: the service was stopped before «Починка».
    ServiceAction StopTunService();

} // namespace Crown::Repair::Os
