#pragma once

#ifndef Q_MOC_RUN
#include <core/crown/api/crown.pb.h>
#endif

#include <optional>
#include <vector>

#include <QList>
#include <QString>
#include <QStringList>

namespace Logging {
    struct BufferedLine;
}

// What the client gives the «Починка» report (#95, RepairReportExport.kt of FolkiDevv/Crown): the run's results, the
// client's log of the last minutes, the sing-box config of the last Start, the device, and everything the core must hide
// in the archive (the profiles, the subscription links). The core (CrownRepairExport, #93) cleans and packs it; nothing
// here leaves the computer.
namespace Crown::Repair::Report {

    // How far back the log goes.
    constexpr qint64 kLogWindowSecs = 10 * 60;

    // What the run gives the report.
    struct Run {
        // In the order of the plan, as the core knows them (the CrownRepairCheck answers and the client's own steps).
        std::vector<crown::RepairStepResult> results;
        // None for a run stopped before its end.
        std::optional<crown::RepairVerdict> verdict;
        // When the run ended, epoch ms; 0: now.
        qint64 endedAtMs = 0;
        // The screen played a demonstration: no real results, and the report says so.
        bool demonstration = false;
    };

    // What the report says about the connection, read on the main thread.
    struct ClientState {
        // ConnectionMethod::Key's value: "tun", "proxy" or "proxy_only".
        QString method;
        // "smart", "whitelist" or "custom".
        QString mode;
        // "off", "connecting", "protected", "reconnecting", "disconnecting".
        QString vpn;
        // The kind of the network: "ethernet", "wifi", "cellular", "bluetooth", "unknown"; ", metered" when it is.
        QString network;
    };

    // The most configs kept: the last one and the earlier ones within the log window (RepairExportRequest
    // earlier_configs: a server of one of them, deleted since, may still be named in the log).
    constexpr qsizetype kMaxStartConfigs = 16;

    // The sing-box config of a Start the core accepted (StartCoordinator); any thread.
    void NoteStartConfig(const QString &config);
    // Empty before the first Start since Crown started.
    QString LastStartConfig();
    // The configs of the Starts before the last one that were in effect within the last kLogWindowSecs before nowSecs,
    // each once, none equal to the last one.
    QStringList EarlierStartConfigs(qint64 nowSecs);
    // Epoch seconds the log of the report starts at, at the latest: 0, or the Start after a config kMaxStartConfigs
    // pushed out while it was still in effect within the window (its servers would be in the log unhidden).
    qint64 LogFromSecs();

    // The lines of the last kLogWindowSecs before nowSecs and not before fromSecs, oldest first, one per line.
    QString LogTail(const QList<Logging::BufferedLine> &lines, qint64 nowSecs, qint64 fromSecs = 0);

    // The request of CrownRepairExport. Blocking (the profiles, the core's --version): not on the main thread.
    crown::RepairExportRequest BuildRequest(const Run &run, const ClientState &state);

    // The name to offer for the archive the core named: only a file name, never a path ("..", "/" and "\" are dropped),
    // only letters, digits, ".", "-" and "_", ending in ".zip". A name with nothing left is "crown-repair.zip".
    QString SafeFileName(const QString &coreName);

}
