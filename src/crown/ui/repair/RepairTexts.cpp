#include "src/crown/ui/repair/RepairTexts.h"

namespace Crown::Ui {

    QString RepairTexts::StepTitle(const QString &step) {
        if (step == QLatin1String("internet")) return tr("Internet without VPN");
        if (step == QLatin1String("whitelists")) return tr("Whitelists in the network");
        if (step == QLatin1String("clock")) return tr("Time on the computer");
        if (step == QLatin1String("other_vpn")) return tr("Other VPNs and proxy clients");
        if (step == QLatin1String("service")) return tr("TUN service");
        if (step == QLatin1String("proxy_port")) return tr("System proxy and port");
        if (step == QLatin1String("firewall")) return tr("Firewall");
        if (step == QLatin1String("dns_direct")) return tr("Direct DNS");
        if (step == QLatin1String("subscription")) return tr("Subscription");
        if (step == QLatin1String("servers")) return tr("Server availability");
        if (step == QLatin1String("dns_vpn")) return tr("DNS through VPN");
        if (step == QLatin1String("sites_vpn")) return tr("Sites through VPN");
        if (step == QLatin1String("ru_direct")) return tr("Russian sites directly");
        return step;
    }

    QString RepairTexts::SkipText(const QString &reason) {
        if (reason == QLatin1String("no_internet")) return tr("Not checked: no internet");
        if (reason == QLatin1String("no_working_server")) return tr("Not checked: no working server");
        if (reason == QLatin1String("other_vpn")) return tr("Not checked: another VPN is active");
        if (reason == QLatin1String("vpn_off")) return tr("Not checked: VPN is off. Turn it on and run «Repair» again");
        if (reason == QLatin1String("vpn_start_failed")) return tr("Not checked: VPN did not turn on");
        if (reason == QLatin1String("no_subscription")) return tr("Not checked: no subscription added");
        if (reason == QLatin1String("unsupported_dns")) return tr("Not checked: the check does not support this kind of DNS server");
        if (reason == QLatin1String("no_time_source")) return tr("Not checked: could not get the exact time");
        if (reason == QLatin1String("tests_busy")) return tr("Not checked: another check is running");
        if (reason == QLatin1String("timed_out")) return tr("Not checked: the check took too long");
        if (reason == QLatin1String("stopped")) return tr("Not checked: stopped");
        if (reason == QLatin1String("not_applicable")) return tr("Not checked: not needed for the chosen connection method");
        if (reason == QLatin1String("unsupported_os")) return tr("Not checked: not available on this system");
        if (reason == QLatin1String("service_down")) return tr("Not checked: the Crown TUN service is not running");
        if (reason == QLatin1String("port_busy")) return tr("Not checked: another program took Crown's port");
        // "error" and any reason this version does not know.
        return tr("Not checked: the check failed");
    }

    QString RepairTexts::FindingText(const QString &finding) {
        if (finding == QLatin1String("no_network")) return tr("No network: the cable is unplugged, Wi‑Fi is off or not connected");
        if (finding == QLatin1String("nothing_answers")) return tr("There is a network, but no site answers");
        if (finding == QLatin1String("whitelists_found")) return tr("Only allowed sites open in this network (whitelists)");
        if (finding == QLatin1String("no_whitelists")) return tr("No whitelists: the network lets any site through");
        if (finding == QLatin1String("clock_off")) return tr("The clock is off by more than a minute. With the wrong time VPN may not connect");
        if (finding == QLatin1String("other_vpn") || finding == QLatin1String("other_tun"))
            return tr("Another program's VPN adapter is active: it may take the traffic past Crown");
        if (finding == QLatin1String("other_client")) return tr("Another VPN program is running (Throne or a second Crown)");
        if (finding == QLatin1String("foreign_proxy")) return tr("Another program set the system proxy: browsers go through it, not through Crown");
        if (finding == QLatin1String("stale_proxy")) return tr("The system proxy points to a program that is no longer running: sites do not open");
        if (finding == QLatin1String("service_missing")) return tr("The Crown TUN service is not installed or does not work");
        if (finding == QLatin1String("service_stopped")) return tr("The Crown TUN service is stopped");
        if (finding == QLatin1String("port_busy")) return tr("Another program took Crown's local port");
        if (finding == QLatin1String("firewall_block")) return tr("A firewall rule blocks Crown");
        if (finding == QLatin1String("dns_no_answer")) return tr("The DNS server for server addresses does not answer");
        if (finding == QLatin1String("subscription_expired")) return tr("The subscription has expired");
        if (finding == QLatin1String("traffic_exhausted")) return tr("The subscription traffic is used up");
        if (finding == QLatin1String("subscription_empty")) return tr("The subscription has no servers");
        if (finding == QLatin1String("subscription_ends_soon")) return tr("The subscription ends soon");
        if (finding == QLatin1String("traffic_low")) return tr("The subscription traffic is almost used up");
        if (finding == QLatin1String("no_servers")) return tr("No servers added");
        if (finding == QLatin1String("no_server_answers")) return tr("No server answers");
        if (finding == QLatin1String("current_server_down")) return tr("The current server does not answer");
        if (finding == QLatin1String("vpn_dns_no_answer")) return tr("DNS through VPN does not answer");
        if (finding == QLatin1String("vpn_sites_down")) return tr("Sites do not open through VPN");
        if (finding == QLatin1String("ru_sites_down")) return tr("Russian sites do not open directly");
        return {};
    }

    QString RepairTexts::FixText(const QString &fix) {
        if (fix == QLatin1String("switched_server")) return tr("Fixed: switched to a server that answers");
        if (fix == QLatin1String("direct_dns_whitelisted")) return tr("Fixed: direct DNS replaced with a DNS from the whitelist");
        if (fix == QLatin1String("vpn_dns_alternative")) return tr("Fixed: DNS through VPN replaced with another one");
        if (fix == QLatin1String("subscription_updated")) return tr("Fixed: the subscription is updated");
        if (fix == QLatin1String("mtu_lowered")) return tr("Fixed: VPN MTU lowered to 1280");
        if (fix == QLatin1String("service_started")) return tr("Fixed: the Crown TUN service is started");
        if (fix == QLatin1String("stale_proxy_cleared")) return tr("Fixed: the stale system proxy is turned off");
        if (fix == QLatin1String("port_changed")) return tr("Fixed: Crown's port changed to a free one");
        return tr("Fixed");
    }

    QString RepairTexts::Duration(qint64 seconds) {
        const qint64 minutes = (seconds + 30) / 60;
        const qint64 hours = minutes / 60;
        const qint64 days = hours / 24;
        if (days >= 2) return tr("%n day(s)", nullptr, static_cast<int>(days));
        if (hours >= 2) return tr("%n hour(s)", nullptr, static_cast<int>(hours));
        return tr("%n minute(s)", nullptr, static_cast<int>(minutes));
    }

    QStringList RepairTexts::Explanation(const Repair::StepRow &row) {
        if (row.status == QLatin1String("skipped")) return {SkipText(row.skip)};
        const auto &step = row.step;
        const auto value = [&row](const char *key) { return static_cast<int>(row.values.value(QLatin1String(key), 0)); };
        QStringList lines;
        if (step == QLatin1String("internet")) {
            if (row.has(QStringLiteral("no_network"))) lines << FindingText(QStringLiteral("no_network"));
            else if (row.has(QStringLiteral("nothing_answers"))) lines << FindingText(QStringLiteral("nothing_answers"));
            else lines << tr("Internet works: %1 of %2 test addresses answered").arg(value("reached")).arg(value("asked"));
        } else if (step == QLatin1String("whitelists")) {
            lines << FindingText(row.has(QStringLiteral("whitelists_found")) ? QStringLiteral("whitelists_found")
                                                                            : QStringLiteral("no_whitelists"));
        } else if (step == QLatin1String("clock")) {
            if (row.has(QStringLiteral("clock_off"))) {
                const qint64 offset = row.values.value(QStringLiteral("clock_offset_s"), 0);
                lines << (offset > 0 ? tr("The clock is %1 fast. With the wrong time VPN may not connect")
                                     : tr("The clock is %1 slow. With the wrong time VPN may not connect"))
                             .arg(Duration(qAbs(offset)));
            } else {
                lines << tr("The time is right");
            }
        } else if (step == QLatin1String("other_vpn")) {
            for (const auto &finding : row.findings) lines << FindingText(finding);
            if (lines.isEmpty()) lines << tr("Other VPNs and proxy clients do not get in the way");
        } else if (step == QLatin1String("service")) {
            for (const auto &finding : row.findings) lines << FindingText(finding);
            if (lines.isEmpty()) lines << tr("The Crown TUN service is running");
        } else if (step == QLatin1String("proxy_port")) {
            for (const auto &finding : row.findings) lines << FindingText(finding);
            if (lines.isEmpty()) lines << tr("The system proxy and Crown's port are fine");
        } else if (step == QLatin1String("firewall")) {
            for (const auto &finding : row.findings) lines << FindingText(finding);
            if (lines.isEmpty()) lines << tr("The firewall does not block Crown");
        } else if (step == QLatin1String("dns_direct")) {
            lines << (row.has(QStringLiteral("dns_no_answer")) ? FindingText(QStringLiteral("dns_no_answer")) : tr("The DNS server answers"));
        } else if (step == QLatin1String("subscription")) {
            for (const char *key : {"subscription_expired", "traffic_exhausted", "subscription_empty"}) {
                if (row.has(QLatin1String(key))) lines << FindingText(QLatin1String(key));
            }
            if (row.has(QStringLiteral("subscription_ends_soon"))) {
                const int days = value("days_left");
                lines << (days <= 0 ? tr("The subscription ends today") : tr("The subscription ends in %n day(s)", nullptr, days));
            }
            if (row.has(QStringLiteral("traffic_low"))) lines << FindingText(QStringLiteral("traffic_low"));
            if (lines.isEmpty()) lines << tr("The subscription is active");
        } else if (step == QLatin1String("servers")) {
            // By the summary's own numbers: after a subscription update the summary is the recheck's.
            const auto &s = row.servers;
            if (row.has(QStringLiteral("no_servers")) || !s.has_value()) lines << tr("No servers added");
            else if (s->answering == 0) lines << tr("None of %n server(s) answers", nullptr, s->total);
            else if (!s->currentAnswers) lines << tr("The current server does not answer; servers answering: %1 of %2").arg(s->answering).arg(s->total);
            else lines << tr("Servers answering: %1 of %2, the current one too").arg(s->answering).arg(s->total);
            if (s.has_value() && s->whitelistTotal > 0) {
                lines << tr("Servers for whitelists answering: %1 of %2").arg(s->whitelistAnswering).arg(s->whitelistTotal);
            }
        } else if (step == QLatin1String("dns_vpn")) {
            lines << (row.has(QStringLiteral("vpn_dns_no_answer")) ? FindingText(QStringLiteral("vpn_dns_no_answer"))
                                                                   : tr("Site addresses resolve through VPN"));
        } else if (step == QLatin1String("sites_vpn")) {
            lines << (row.has(QStringLiteral("vpn_sites_down")) ? FindingText(QStringLiteral("vpn_sites_down"))
                                                                : tr("Sites open through VPN (%1 ms)").arg(value("latency_ms")));
        } else if (step == QLatin1String("ru_direct")) {
            lines << (row.has(QStringLiteral("ru_sites_down"))
                          ? FindingText(QStringLiteral("ru_sites_down"))
                          : tr("Russian sites open directly: %1 of %2").arg(value("reached")).arg(value("asked")));
        } else {
            // A check this version does not know: its findings, if it knows them.
            for (const auto &finding : row.findings) {
                if (const QString text = FindingText(finding); !text.isEmpty()) lines << text;
            }
        }
        lines.removeAll(QString());
        // "other_vpn" and "other_tun" share a text.
        lines.removeDuplicates();
        if (lines.isEmpty()) lines << (row.status == QLatin1String("ok") ? tr("No problem found") : tr("Problem found"));
        if (row.status == QLatin1String("fixed")) lines << FixText(row.fix);
        if (!row.undoneFix.isEmpty()) lines << tr("Fix undone: the check was stopped");
        return lines;
    }

    QString RepairTexts::VerdictHeading(const QString &kind) {
        if (kind == QLatin1String("fixed")) return tr("Fixed it ourselves");
        if (kind == QLatin1String("cause_found")) return tr("Cause found");
        return tr("Could not find the cause");
    }

    QString RepairTexts::CauseTitle(const QString &cause) {
        if (cause == QLatin1String("clock")) return tr("The time on the computer is wrong");
        if (cause == QLatin1String("no_internet")) return tr("The problem is not VPN: the computer has no internet");
        if (cause == QLatin1String("other_vpn")) return tr("Another VPN or VPN program gets in the way");
        if (cause == QLatin1String("service_down")) return tr("The Crown TUN service does not work");
        if (cause == QLatin1String("port_busy")) return tr("Another program took Crown's port");
        if (cause == QLatin1String("firewall")) return tr("The firewall blocks Crown");
        if (cause == QLatin1String("subscription_ended")) return tr("The subscription has ended");
        if (cause == QLatin1String("subscription_empty")) return tr("The subscription has no servers");
        if (cause == QLatin1String("no_servers")) return tr("No servers added");
        if (cause == QLatin1String("whitelists_no_servers")) return tr("The network has whitelists, and the subscription has no servers for them");
        if (cause == QLatin1String("whitelists_servers_down")) return tr("Servers for whitelists do not answer now");
        if (cause == QLatin1String("all_servers_down")) return tr("No server answers");
        if (cause == QLatin1String("current_server_down")) return tr("The current server does not answer");
        return tr("The cause is in the report");
    }

    QString RepairTexts::CauseSteps(const QString &cause) {
        if (cause == QLatin1String("clock")) return tr("Turn on setting the date and time automatically in the system settings.");
        if (cause == QLatin1String("no_internet")) return tr("Check the cable or Wi‑Fi and that the computer is connected to a network.");
        if (cause == QLatin1String("other_vpn"))
            return tr("Turn off the other VPN or close the other VPN program (Throne, a second Crown), then connect again.");
        if (cause == QLatin1String("service_down"))
            return tr("Install the service again, or connect through the system proxy («Settings › Connection method»).");
        if (cause == QLatin1String("port_busy")) return tr("Close the program that took the port (the report names it), then connect again.");
        if (cause == QLatin1String("firewall")) return tr("Allow Crown in the firewall settings or remove the rule that blocks it.");
        if (cause == QLatin1String("subscription_ended")) return tr("Renew the subscription with the VPN service and update it in «Servers».");
        if (cause == QLatin1String("subscription_empty"))
            return tr("Update the subscription in «Servers». If it stays empty, contact the VPN service.");
        if (cause == QLatin1String("no_servers")) return tr("Add the subscription link or the servers the VPN service gave you.");
        if (cause == QLatin1String("whitelists_no_servers"))
            return tr("Ask the VPN service for a server that works with whitelists, or connect to another network.");
        if (cause == QLatin1String("whitelists_servers_down"))
            return tr("Probably the VPN service has a problem. Try later or connect to another network.");
        if (cause == QLatin1String("all_servers_down"))
            return tr("Probably the VPN service has a problem or the servers are blocked in this network. Update the subscription "
                      "or try another network.");
        if (cause == QLatin1String("current_server_down")) return tr("Other servers work: choose one of them or «Auto» in «Servers».");
        return tr("Save the report and send it to your VPN service's support.");
    }

    QString RepairTexts::UnknownText(const Repair::Verdict &verdict) {
        if (!verdict.nothingFound)
            return tr("Some checks failed, but no known cause explains it. If the problem comes back, save the report and send it "
                      "to your VPN service's support.");
        if (verdict.notChecked)
            return tr("The checks that ran found no problem; some checks did not run (the reason is next to them). If the problem "
                      "comes back, save the report and send it to your VPN service's support.");
        return tr("All checks passed. If the problem comes back, save the report and send it to your VPN service's support.");
    }

}
