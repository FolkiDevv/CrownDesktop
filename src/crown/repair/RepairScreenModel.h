#pragma once

#include <optional>

#include <QList>
#include <QMap>
#include <QPair>
#include <QString>
#include <QStringList>

// What the «Починка» screen shows (src/crown/ui/repair/RepairPage), without proto: the run (#94) fills it from the
// core's answers and its own checks, the demo (RepairDemo) from scripted scenarios. Every key is a string of the repair
// API contract (#84, core/crown/api/crown.proto): steps, statuses, findings, skip reasons, fixes, verdict kinds and
// causes. The screen shows a key it has no text for in a neutral form, never as an error.
namespace Crown::Repair {

    // RepairStepResult.servers: what «Доступность серверов» found.
    struct ServersSummary {
        int total = 0;
        int answering = 0;
        // Servers recognized as servers for whitelists.
        int whitelistTotal = 0;
        int whitelistAnswering = 0;
        // A server was chosen for the checks through the VPN.
        bool chosen = false;
        // The current server answered (for «Авто»: any of its servers did).
        bool currentAnswers = false;
    };

    // One check in the list.
    struct StepRow {
        // "internet", "whitelists", "clock", "other_vpn", "service", "proxy_port", "firewall", "dns_direct",
        // "subscription", "servers", "dns_vpn", "sites_vpn", "ru_direct".
        QString step;
        // "ok", "warn", "fail", "skipped", "fixed"; empty while the check has not finished (waiting or running).
        QString status;
        QStringList findings;
        // With "skipped": why.
        QString skip;
        // With "fixed": what the fix did.
        QString fix;
        // A fix that had helped, put back because the run was stopped; the status is the one before the fix.
        QString undoneFix;
        // RepairValues: "clock_offset_s", "reached", "asked", "days_left", "latency_ms".
        QMap<QString, qint64> values;
        std::optional<ServersSummary> servers;

        bool finished() const { return !status.isEmpty(); }
        bool has(const QString &finding) const { return findings.contains(finding); }
    };

    // The outcome of a finished run.
    struct Verdict {
        // "fixed", "cause_found", "unknown".
        QString kind;
        // With "cause_found": "clock", "no_internet", "other_vpn", "service_down", "port_busy", "firewall",
        // "subscription_ended", "subscription_empty", "no_servers", "whitelists_no_servers", "whitelists_servers_down",
        // "all_servers_down", "current_server_down".
        QString cause;
        // The fixes the run made and kept, in the order of the steps: {step, fix}.
        QList<QPair<QString, QString>> fixes;
        // With "unknown": no check that ran found a problem; some checks did not run.
        bool nothingFound = false;
        bool notChecked = false;
    };

    struct RepairScreenModel {
        // The checks in the order of the plan (CrownRepairPlan).
        QList<StepRow> steps;
        // The check in progress; empty between checks and after the run.
        QString current;
        // A run is going: the checks, then the rollback of a stop.
        bool running = false;
        // The run was stopped and puts back what it changed («Отменяем исправления…»).
        bool undoing = false;
        // The last run was stopped before its end: no verdict.
        bool stopped = false;
        // The verdict of the last finished run.
        std::optional<Verdict> verdict;

        // The desktop plan's order, every check waiting: what the screen shows before the first run.
        static RepairScreenModel Initial();
        static const QStringList &StepOrder();
    };

}
