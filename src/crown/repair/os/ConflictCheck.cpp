#include "ConflictCheck.h"
#include "OsPlatform.h"

#include "include/sys/HostPresence.hpp"
#include "include/sys/HostTun.hpp"

#include <QCoreApplication>
#include <QDesktopServices>
#include <QFileInfo>
#include <QProcess>
#include <QSet>
#include <QStandardPaths>
#include <QUrl>

namespace Crown::Repair::Os {
    namespace {
        constexpr int kConflictCheckBudgetMs = 9000;

        // The executable's name without ".exe", lower-cased: "throne" for Throne.exe and Throne alike.
        QString conflictCheckClientKey(QString name) {
            name = QFileInfo(name).fileName().toLower();
            if (name.endsWith(QLatin1String(".exe"))) name.chop(4);
            return name;
        }
    } // namespace

    QList<TunAdapter> ForeignTunAdapters(bool ownTunActive) {
        const QDeadlineTimer deadline(kConflictCheckBudgetMs);
        QList<TunAdapter> adapters;
        for (const auto &route : Platform::DefaultRouteTunnels(deadline)) {
            if (ownTunActive) {
                // A crash leaves "throne-tun N" adapters behind on Windows; only an Up one carries routes.
                if (route.name.startsWith(QLatin1String(Sys::HostTun::kTunName), Qt::CaseInsensitive)) continue;
#ifdef Q_OS_MACOS
                if (route.name.startsWith(QLatin1String("utun"))) continue;
#endif
            }
            adapters << TunAdapter{route.name, route.description};
        }
        return adapters;
    }

    QList<ClientProcess> OtherClients() {
        const QDeadlineTimer deadline(kConflictCheckBudgetMs);
        const auto ownPid = QCoreApplication::applicationPid();
        QSet<QString> names{QStringLiteral("throne"), QStringLiteral("nekoray"), QStringLiteral("nekobox"), QStringLiteral("crown")};
        names << conflictCheckClientKey(QCoreApplication::applicationFilePath());

        // Crown's own TUN service (ADR 0005) is this install's headless instance: not another client.
        qint64 ownService = 0;
        const auto headless = Sys::HostPresence::OtherHeadless();
        if (headless.has_value() && Sys::HostPresence::SameInstall(*headless, QCoreApplication::applicationDirPath())) ownService = headless->pid;

        QList<ClientProcess> clients;
        QSet<qint64> seen;
        for (const auto &process : Platform::Processes(deadline)) {
            if (process.pid == ownPid || process.pid == ownService || seen.contains(process.pid)) continue;
            if (!names.contains(conflictCheckClientKey(process.name))) continue;
            seen << process.pid;
            clients << ClientProcess{process.name, process.pid};
        }
        if (headless.has_value() && headless->pid != ownService && !seen.contains(headless->pid)) {
            clients << ClientProcess{QStringLiteral("Throne (headless, %1)").arg(headless->installDir), headless->pid};
        }
        return clients;
    }

    CheckResult CheckOtherVpn(bool ownTunActive) {
        CheckResult result;
        QStringList notes;
        if (const auto adapters = ForeignTunAdapters(ownTunActive); !adapters.isEmpty()) {
            result.findings << QLatin1String(Key::OtherTun);
            QStringList names;
            for (const auto &adapter : adapters) {
                names << (adapter.description.isEmpty() || adapter.description == adapter.name
                              ? adapter.name
                              : QStringLiteral("%1 (%2)").arg(adapter.name, adapter.description));
            }
            notes << QStringLiteral("another VPN adapter carries the default route: ") + names.join(", ");
        }
        if (const auto clients = OtherClients(); !clients.isEmpty()) {
            result.findings << QLatin1String(Key::OtherClient);
            QStringList names;
            for (const auto &client : clients) names << QStringLiteral("%1 (pid %2)").arg(client.name).arg(client.pid);
            notes << QStringLiteral("another proxy client runs: ") + names.join(", ");
        }
        if (!result.findings.isEmpty()) result.status = QLatin1String(Key::Fail);
        result.note = notes.join("; ");
        return result;
    }

    bool OpenNetworkSettings() {
#if defined(Q_OS_WIN)
        return QDesktopServices::openUrl(QUrl(QStringLiteral("ms-settings:network-vpn")));
#elif defined(Q_OS_MACOS)
        if (QDesktopServices::openUrl(QUrl(QStringLiteral("x-apple.systempreferences:com.apple.Network-Settings.extension")))) return true;
        return QProcess::startDetached(QStringLiteral("/usr/bin/open"), {QStringLiteral("/System/Library/PreferencePanes/Network.prefPane")});
#else
        const QList<QStringList> tools = {
            {QStringLiteral("gnome-control-center"), QStringLiteral("network")},
            {QStringLiteral("systemsettings"), QStringLiteral("kcm_networkmanagement")},
            {QStringLiteral("systemsettings5"), QStringLiteral("kcm_networkmanagement")},
            {QStringLiteral("nm-connection-editor")},
        };
        for (const auto &tool : tools) {
            const auto program = QStandardPaths::findExecutable(tool.first());
            if (!program.isEmpty() && QProcess::startDetached(program, tool.mid(1))) return true;
        }
        return false;
#endif
    }
} // namespace Crown::Repair::Os
