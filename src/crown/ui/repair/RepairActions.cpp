#include "src/crown/ui/repair/RepairActions.h"

#include <QDesktopServices>
#include <QDir>
#include <QOperatingSystemVersion>
#include <QProcess>
#include <QStandardPaths>
#include <QStringList>
#include <QUrl>

#include "src/crown/ui/CrownUi.h"
#include "src/crown/ui/SimpleWindow.h"
#include "src/crown/ui/settings/ConnectionMethod.h"
#include "src/crown/ui/widgets/Overlays.h"

namespace {

    using CrownRepairAction = Crown::Ui::RepairActions::Action;

    // What opens a section of the system settings: a URL, or a program with its arguments.
    struct CrownRepairTarget {
        QString url;
        QString program;
        QStringList arguments;

        bool valid() const { return !url.isEmpty() || !program.isEmpty(); }
    };

#if defined(Q_OS_LINUX)
    // The settings app of the desktop, by what is installed: GNOME's panels, KDE's modules, NetworkManager's editor.
    CrownRepairTarget crownRepairLinuxTarget(CrownRepairAction action) {
        const auto find = [](const QString &name) { return QStandardPaths::findExecutable(name); };
        const QString gnome = find(QStringLiteral("gnome-control-center"));
        QString kde = find(QStringLiteral("systemsettings"));
        if (kde.isEmpty()) kde = find(QStringLiteral("systemsettings5"));
        const bool preferKde = qEnvironmentVariable("XDG_CURRENT_DESKTOP").contains(QStringLiteral("KDE"), Qt::CaseInsensitive);
        const auto pick = [&](const QString &gnomePanel, const QString &kdeModule) -> CrownRepairTarget {
            if (!kde.isEmpty() && !kdeModule.isEmpty() && (preferKde || gnome.isEmpty() || gnomePanel.isEmpty())) {
                return {.program = kde, .arguments = {kdeModule}};
            }
            if (!gnome.isEmpty() && !gnomePanel.isEmpty()) return {.program = gnome, .arguments = {gnomePanel}};
            return {};
        };
        switch (action) {
            case CrownRepairAction::DateSettings: return pick(QStringLiteral("datetime"), QStringLiteral("kcm_clock"));
            case CrownRepairAction::ProxySettings: return pick(QStringLiteral("network"), QStringLiteral("kcm_proxy"));
            case CrownRepairAction::NetworkSettings:
            case CrownRepairAction::VpnSettings: {
                if (auto target = pick(QStringLiteral("network"), QStringLiteral("kcm_networkmanagement")); target.valid()) return target;
                if (const QString editor = find(QStringLiteral("nm-connection-editor")); !editor.isEmpty()) return {.program = editor};
                return {};
            }
            case CrownRepairAction::Firewall: {
                for (const auto &name : {QStringLiteral("firewall-config"), QStringLiteral("gufw")}) {
                    if (const QString path = find(name); !path.isEmpty()) return {.program = path};
                }
                return {};
            }
            default: return {};
        }
    }
#endif

    // The section of the system settings an action opens; invalid when this system has none.
    CrownRepairTarget crownRepairTarget(CrownRepairAction action) {
#if defined(Q_OS_WIN)
        switch (action) {
            case CrownRepairAction::DateSettings: return {.url = QStringLiteral("ms-settings:dateandtime")};
            case CrownRepairAction::NetworkSettings: return {.url = QStringLiteral("ms-settings:network-status")};
            case CrownRepairAction::VpnSettings: return {.url = QStringLiteral("ms-settings:network-vpn")};
            case CrownRepairAction::ProxySettings: return {.url = QStringLiteral("ms-settings:network-proxy")};
            // The classic panel: its «Дополнительные параметры» lead to the rules; wf.msc itself needs an administrator.
            // By its full path: a bare name is looked up in Crown's own folder first.
            case CrownRepairAction::Firewall:
                return {.program = QDir(qEnvironmentVariable("SystemRoot", QStringLiteral("C:\\Windows"))).filePath(QStringLiteral("System32/control.exe")),
                        .arguments = {QStringLiteral("firewall.cpl")}};
            default: return {};
        }
#elif defined(Q_OS_MACOS)
        // System Settings (macOS 13+) took new identifiers; System Preferences before it keeps the panes'.
        const bool settings = QOperatingSystemVersion::current() >= QOperatingSystemVersion::MacOSVentura;
        const auto pane = [](const char *id) { return CrownRepairTarget{.url = QStringLiteral("x-apple.systempreferences:") + QLatin1String(id)}; };
        switch (action) {
            case CrownRepairAction::DateSettings:
                return pane(settings ? "com.apple.Date-Time-Settings.extension" : "com.apple.preference.datetime");
            case CrownRepairAction::NetworkSettings:
            case CrownRepairAction::ProxySettings:
                return pane(settings ? "com.apple.Network-Settings.extension" : "com.apple.preference.network");
            case CrownRepairAction::VpnSettings:
                return pane(settings ? "com.apple.NetworkExtensionSettingsUI.NESettingsUIExtension" : "com.apple.preference.network");
            case CrownRepairAction::Firewall:
                return pane(settings ? "com.apple.Network-Settings.extension?Firewall" : "com.apple.preference.security?Firewall");
            default: return {};
        }
#elif defined(Q_OS_LINUX)
        return crownRepairLinuxTarget(action);
#else
        Q_UNUSED(action)
        return {};
#endif
    }

}

namespace Crown::Ui {

    QString RepairActions::Label(Action action) {
        switch (action) {
            case Action::DateSettings: return tr("Open date and time settings");
            case Action::NetworkSettings: return tr("Open network settings");
            case Action::VpnSettings: return tr("Open VPN settings");
            case Action::ProxySettings: return tr("Open proxy settings");
            case Action::InstallService: return tr("Install the service");
            case Action::Firewall: return tr("Open the firewall");
            case Action::Servers: return tr("Open «Servers»");
        }
        return {};
    }

    bool RepairActions::Available(Action action) {
        switch (action) {
            // ConnectionMethod's permission dialog says itself when this account cannot give the right.
            case Action::InstallService:
            case Action::Servers: return true;
            default: return crownRepairTarget(action).valid();
        }
    }

    void RepairActions::Run(Action action, QWidget *inWindow) {
        switch (action) {
            case Action::InstallService: ConnectionMethod::InstallService(inWindow); return;
            case Action::Servers:
                if (auto *window = Window()) window->showSection(SimpleWindow::Section::Servers);
                return;
            default: break;
        }
        const auto target = crownRepairTarget(action);
        bool opened = false;
        if (!target.url.isEmpty()) opened = QDesktopServices::openUrl(QUrl(target.url));
        else if (!target.program.isEmpty()) opened = QProcess::startDetached(target.program, target.arguments);
        if (!opened && inWindow != nullptr) Snackbar::Show(inWindow, tr("Could not open the system settings"));
    }

    QList<RepairActions::Action> RepairActions::ForStep(const Repair::StepRow &row) {
        QList<Action> actions;
        if (row.status != QLatin1String("fail") && row.status != QLatin1String("warn")) return actions;
        const auto &step = row.step;
        if (step == QLatin1String("clock")) actions << Action::DateSettings;
        else if (step == QLatin1String("other_vpn") && (row.has(QStringLiteral("other_tun")) || row.has(QStringLiteral("other_vpn")))) actions << Action::VpnSettings;
        else if (step == QLatin1String("service") && (row.has(QStringLiteral("service_missing")) || row.has(QStringLiteral("service_stopped"))))
            actions << Action::InstallService;
        else if (step == QLatin1String("proxy_port") && (row.has(QStringLiteral("foreign_proxy")) || row.has(QStringLiteral("stale_proxy"))))
            actions << Action::ProxySettings;
        else if (step == QLatin1String("firewall") && row.has(QStringLiteral("firewall_block"))) actions << Action::Firewall;
        actions.removeIf([](Action action) { return !Available(action); });
        return actions;
    }

    QList<RepairActions::Action> RepairActions::ForCause(const Repair::Verdict &verdict, const QList<Repair::StepRow> &steps) {
        QList<Action> actions;
        if (verdict.kind != QLatin1String("cause_found")) return actions;
        const auto &cause = verdict.cause;
        if (cause == QLatin1String("clock")) actions << Action::DateSettings;
        else if (cause == QLatin1String("no_internet")) actions << Action::NetworkSettings;
        else if (cause == QLatin1String("other_vpn")) {
            // Only another VPN adapter has a place in the settings; another VPN program is closed by the user.
            for (const auto &row : steps) {
                if (row.step == QLatin1String("other_vpn") && (row.has(QStringLiteral("other_tun")) || row.has(QStringLiteral("other_vpn")))) actions << Action::VpnSettings;
            }
        } else if (cause == QLatin1String("service_down")) actions << Action::InstallService;
        else if (cause == QLatin1String("firewall")) actions << Action::Firewall;
        else if (cause == QLatin1String("whitelists_no_servers") || cause == QLatin1String("whitelists_servers_down"))
            actions << Action::NetworkSettings;
        else if (cause == QLatin1String("subscription_ended") || cause == QLatin1String("subscription_empty") ||
                 cause == QLatin1String("no_servers") || cause == QLatin1String("all_servers_down") ||
                 cause == QLatin1String("current_server_down"))
            actions << Action::Servers;
        actions.removeIf([](Action action) { return !Available(action); });
        return actions;
    }

}
