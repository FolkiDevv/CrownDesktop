#include "src/crown/telemetry/RemoteChangeText.h"

#include <algorithm>

#include <QJsonArray>
#include <QJsonObject>
#include <QRegularExpression>

namespace {

    // A server name comes from the change: one line, without control or direction characters, cut short, never inside
    // a surrogate pair (as the tray cuts its names).
    QString crownRemoteTextName(const QString &raw) {
        QString name;
        name.reserve(raw.size());
        for (const QChar c : raw) {
            if (c.category() == QChar::Other_Control) name += QLatin1Char(' ');
            else if (c.category() != QChar::Other_Format) name += c;
        }
        name = name.simplified();
        constexpr qsizetype maxChars = 40;
        if (name.size() > maxChars) {
            qsizetype cut = maxChars - 1;
            if (name.at(cut - 1).isHighSurrogate()) --cut;
            name = name.left(cut) + QChar(0x2026);
        }
        return name;
    }

    // What precedes the path, query or fragment.
    QString crownRemoteTextAuthority(const QString &rest) {
        static const QRegularExpression end(QStringLiteral("[/?#]"));
        const qsizetype at = rest.indexOf(end);
        return at < 0 ? rest : rest.left(at);
    }

    // scheme://host of one address; without a scheme, the host after the last '@', short.
    QString crownRemoteTextDnsOne(const QString &value) {
        const qsizetype sep = value.indexOf(QLatin1String("://"));
        if (sep < 0) {
            const QString authority = crownRemoteTextAuthority(value);
            return authority.mid(authority.lastIndexOf(QLatin1Char('@')) + 1).left(32);
        }
        QString authority = crownRemoteTextAuthority(value.mid(sep + 3));
        authority = authority.mid(authority.lastIndexOf(QLatin1Char('@')) + 1);
        QString host;
        if (authority.startsWith(QLatin1Char('['))) {
            const qsizetype end = authority.indexOf(QLatin1Char(']'));
            host = end < 0 ? authority : authority.left(end + 1);
        } else {
            const qsizetype colon = authority.indexOf(QLatin1Char(':'));
            host = colon < 0 ? authority : authority.left(colon);
        }
        return value.left(sep) + QStringLiteral("://") + host.left(64);
    }

}

namespace Crown::Telemetry {

    QString RemoteChangeText::Title() {
        return tr("Settings changed by the administrator");
    }

    QString RemoteChangeText::Author() {
        return tr("Administrator");
    }

    QString RemoteChangeText::Status(const QString &status) {
        if (status == QLatin1String("applied")) return tr("Applied");
        if (status == QLatin1String("partially_skipped")) return tr("Applied in part");
        if (status == QLatin1String("rejected")) return tr("Rejected");
        return tr("Being applied");
    }

    QString RemoteChangeText::DnsShown(const QString &value) {
        QStringList shown;
        for (const auto &part : value.split(QLatin1Char(','), Qt::SkipEmptyParts)) {
            const QString trimmed = part.trimmed();
            if (!trimmed.isEmpty()) shown << crownRemoteTextDnsOne(trimmed);
        }
        return shown.join(QStringLiteral(", ")).left(160);
    }

    QString RemoteChangeText::Label(const QString &key) {
        if (key == QLatin1String("traffic_mode")) return tr("Traffic mode");
        if (key == QLatin1String("remote_dns")) return tr("Remote DNS");
        if (key == QLatin1String("direct_dns")) return tr("Direct DNS");
        if (key == QLatin1String("mtu")) return tr("MTU");
        if (key == QLatin1String("vpn_ipv6")) return tr("IPv6 in the VPN");
        if (key == QLatin1String("split_tunnel")) return tr("Split tunneling");
        if (key == QLatin1String("sub_auto_update")) return tr("Subscription auto-update");
        return {};
    }

    QString RemoteChangeText::Value(const QString &key, const QJsonValue &value) {
        if (key == QLatin1String("traffic_mode")) {
            const QString mode = value.toString();
            if (mode == QLatin1String("auto")) return tr("Intelligence");
            if (mode == QLatin1String("smart")) return tr("Standard");
            if (mode == QLatin1String("whitelist")) return tr("Whitelists");
            if (mode == QLatin1String("apps")) return tr("Selected apps only");
            if (mode == QLatin1String("custom")) return tr("Own rules");
            return {};
        }
        // Scheme and host only: the path (up to 512 characters, chosen by the operator) is never shown.
        if (key == QLatin1String("remote_dns") || key == QLatin1String("direct_dns")) return DnsShown(value.toString());
        if (key == QLatin1String("vpn_ipv6")) return value.toBool() ? tr("on") : tr("off");
        if (key == QLatin1String("sub_auto_update")) {
            const int minutes = value.toInt();
            return minutes > 0 ? tr("every %1 min").arg(minutes) : tr("off");
        }
        if (key == QLatin1String("mtu")) return QString::number(value.toInt());
        return {};
    }

    QStringList RemoteChangeText::Lines(const QList<RemoteSetting> &settings, const QJsonArray &actions, const QStringList &skipped) {
        QStringList out;
        for (const auto &setting : settings) {
            const QString label = Label(setting.key);
            if (label.isEmpty()) continue;
            // A setting not applied here is told once, by its line below, not shown as if it changed.
            const QString prefix = setting.key + QLatin1Char(':');
            if (std::any_of(skipped.cbegin(), skipped.cend(), [&](const QString &entry) { return entry.startsWith(prefix); })) continue;
            const QString after = Value(setting.key, setting.after);
            if (after.isEmpty()) continue;
            const QString before = setting.before.isNull() || setting.before.isUndefined() ? QString() : Value(setting.key, setting.before);
            if (before.isEmpty()) {
                out << tr("%1: %2").arg(label, after);
            } else {
                out << tr("%1: %2 → %3").arg(label, before, after);
            }
        }
        for (const auto &item : actions) {
            const auto object = item.toObject();
            const QString action = object.value(QLatin1String("action")).toString();
            QString line;
            if (action == QLatin1String("update_subscription")) {
                line = tr("Subscription update");
            } else if (action == QLatin1String("reconnect")) {
                line = tr("Reconnect");
            } else if (action == QLatin1String("select_server")) {
                const auto server = object.value(QLatin1String("server")).toObject();
                const QString name = crownRemoteTextName(server.value(QLatin1String("name")).toString());
                line = server.value(QLatin1String("auto")).toBool() || name.isEmpty() ? tr("Server: automatic choice")
                                                                                       : tr("Server: %1").arg(name);
            } else if (action == QLatin1String("run_repair")) {
                line = tr("Repair");
            } else if (action == QLatin1String("send_log")) {
                line = tr("The administrator asked for the log");
            } else {
                continue;
            }
            if (action == QLatin1String("reconnect") && skipped.contains(action + QLatin1String(":service_off"))) {
                line += QStringLiteral(" — ") + tr("VPN was off");
            } else if (skipped.contains(action + QLatin1String(":service_off"))) {
                line += QStringLiteral(" — ") + tr("VPN is off: applied at the next connection");
            } else if (skipped.contains(action + QLatin1String(":unavailable"))) {
                line += QStringLiteral(" — ") + tr("not done");
            }
            out << line;
        }
        // The settings not applied here, by the client's own words.
        for (const auto &entry : skipped) {
            const qsizetype colon = entry.indexOf(QLatin1Char(':'));
            if (colon < 0) continue;
            const QString key = entry.left(colon);
            const QString reason = entry.mid(colon + 1);
            const QString label = Label(key);
            if (label.isEmpty()) continue;
            if (key == QLatin1String("traffic_mode") && reason == QLatin1String("not_remote")) {
                out << tr("The mode «Selected apps only» is not available on a computer");
            } else if (reason == QLatin1String("not_remote")) {
                out << tr("%1: not available on a computer").arg(label);
            } else {
                out << tr("%1: not applied").arg(label);
            }
        }
        return out;
    }

}
