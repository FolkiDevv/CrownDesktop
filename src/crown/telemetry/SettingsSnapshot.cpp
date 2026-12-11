#include "src/crown/telemetry/SettingsSnapshot.h"

#include <algorithm>
#include <map>
#include <set>
#include <type_traits>
#include <variant>

#include <QCryptographicHash>
#include <QHostAddress>
#include <QJsonArray>
#include <QJsonDocument>
#include <QRegularExpression>
#include <QUrl>

#include "include/database/SettingsSchema.h"

namespace Crown::Telemetry::SettingsSnapshot {
    namespace {
        // Unity builds batch this file with others: every helper name here is unique across the tree.
        QJsonObject snapSet(bool set) { return QJsonObject{{QStringLiteral("set"), set}}; }

        bool snapIsSet(const QJsonValue &value) {
            if (value.isNull() || value.isUndefined()) return false;
            if (value.isString()) return !value.toString().trimmed().isEmpty();
            if (value.isArray()) return !value.toArray().isEmpty();
            if (value.isObject()) return !value.toObject().isEmpty();
            return true;
        }

        int snapCount(const QJsonValue &value) {
            if (value.isArray()) return static_cast<int>(value.toArray().size());
            if (!value.isString()) return 0;
            int count = 0;
            for (const auto &line : value.toString().split(u'\n')) {
                if (!line.trimmed().isEmpty()) ++count;
            }
            return count;
        }

        const QString kSnapLong = QStringLiteral("<long>");

        // A sent value, bounded: settings meant to be sent are short enums, numbers and ids, so a longer text shows only
        // {"set": true}, and a list at most kMaxList such entries.
        QJsonValue snapSent(const QJsonValue &value) {
            if (value.isUndefined() || value.isNull()) return QJsonValue::Null;
            if (value.isBool() || value.isDouble()) return value;
            if (value.isArray()) {
                QJsonArray out;
                const auto array = value.toArray();
                for (qsizetype i = 0; i < std::min<qsizetype>(array.size(), kMaxList); ++i) {
                    const auto item = array.at(i);
                    const QString text = item.isString() ? item.toString() : QString::fromUtf8(QJsonDocument(QJsonArray{item}).toJson(QJsonDocument::Compact));
                    out.append(text.size() <= kMaxText ? QJsonValue(text) : QJsonValue(kSnapLong));
                }
                return out;
            }
            if (value.isString() && value.toString().size() <= kMaxText) return value;
            return snapSet(true);
        }

        bool snapIsIpv6(const QString &host) {
            static const QRegularExpression chars(QStringLiteral("^[0-9a-fA-F:.]+$"));
            if (!host.contains(u':') || !chars.match(host).hasMatch()) return false;
            QHostAddress address;
            return address.setAddress(host) && address.protocol() == QAbstractSocket::IPv6Protocol;
        }

        bool snapMayHoldComma(const QString &server) {
            const auto mark = server.indexOf(QStringLiteral("://"));
            const QString rest = mark >= 0 ? server.mid(mark + 3) : server;
            return std::any_of(rest.cbegin(), rest.cend(), [](QChar c) { return c == u'/' || c == u'?' || c == u'#' || c == u'\\'; });
        }

        // The servers of a DNS list (Crown's dnsServers). The core splits on every comma, and so does this for a piece
        // that is a whole server by itself (no user info, a numeric port). A piece that is not (a password or a query cut
        // at its comma) is glued back; after a URL with a path, query, fragment or user info, also a bare host name,
        // unless it is a plain IP address or local/localhost. So a comma inside a URL never shows a fragment of it as a
        // host.
        QStringList snapDnsServers(const QString &text) {
            // User info anywhere: the whole value is one URL, and a piece of a user name or password never starts a server.
            if (text.contains(u'@') || text.contains(QStringLiteral("%40"), Qt::CaseInsensitive)) {
                const QString trimmed = text.trimmed();
                return trimmed.isEmpty() ? QStringList{} : QStringList{trimmed};
            }
            static const QRegularExpression server(
                QStringLiteral("^([a-zA-Z][a-zA-Z0-9+.-]{0,15}://)?(\\[[0-9a-fA-F:.]+\\]|[A-Za-z0-9.-]+)(:\\d{1,5})?(/[^@]*)?$"));
            static const QRegularExpression plainIp(QStringLiteral("^(\\d{1,3}(\\.\\d{1,3}){3}|\\[[0-9a-fA-F:.]+\\])(:\\d{1,5})?$"));
            QStringList servers;
            for (const auto &piece : text.split(u',')) {
                const QString trimmed = piece.trimmed();
                const bool bareIpv6 = snapIsIpv6(trimmed);
                bool starts = servers.isEmpty();
                if (!starts && (server.match(trimmed).hasMatch() || bareIpv6)) {
                    const QString &last = servers.last();
                    starts = !snapMayHoldComma(last) || trimmed.contains(QStringLiteral("://")) || bareIpv6 ||
                             plainIp.match(trimmed).hasMatch() || trimmed.compare(QStringLiteral("local"), Qt::CaseInsensitive) == 0 ||
                             trimmed.compare(QStringLiteral("localhost"), Qt::CaseInsensitive) == 0;
                }
                if (starts) servers.append(trimmed);
                else servers.last() += u',' + piece;
            }
            servers.removeAll(QString());
            return servers;
        }

        QJsonObject snapAddressObject(const QString &part) {
            const auto parts = AddressParts(part);
            if (!parts) return snapSet(true);
            QJsonObject out;
            if (!parts->first.isEmpty()) out[QStringLiteral("scheme")] = parts->first;
            out[QStringLiteral("host")] = parts->second;
            return out;
        }

        const QStringList kSnapHwidOptions = {QStringLiteral("hwid"), QStringLiteral("hwid_os"), QStringLiteral("hwid_os_version"),
                                              QStringLiteral("hwid_model")};

        // A group's options without hwid*: switches and numbers as they are, the country filter and protocol ids when
        // they look like that, any other text (user agent, name filters) only {"set": true}.
        QJsonObject snapGroupOptions(const QJsonObject &stored) {
            static const QRegularExpression countryFilter(QStringLiteral("^!?[A-Z]{2}(,!?[A-Z]{2}){0,49}$"));
            static const QRegularExpression typeId(QStringLiteral("^[a-z0-9_-]{1,32}$"));
            QJsonObject out;
            for (auto it = stored.constBegin(); it != stored.constEnd(); ++it) {
                if (kSnapHwidOptions.contains(it.key())) continue;
                const auto value = it.value();
                const QString key = it.key().left(kMaxKeyChars);
                if (value.isBool() || value.isDouble()) {
                    out[key] = value;
                } else if (it.key() == QLatin1String("country_filter") && value.isString() && countryFilter.match(value.toString()).hasMatch()) {
                    out[key] = value;
                } else if (it.key() == QLatin1String("type_exclude") && value.isArray()) {
                    QJsonArray ids;
                    const auto array = value.toArray();
                    for (qsizetype i = 0; i < std::min<qsizetype>(array.size(), kMaxList); ++i) {
                        const QString id = array.at(i).toString();
                        if (typeId.match(id).hasMatch()) ids.append(id);
                    }
                    out[key] = ids;
                } else {
                    out[key] = snapSet(true);
                }
            }
            return out;
        }

        QJsonObject snapGroup(const Group &group) {
            return QJsonObject{
                {QStringLiteral("sub"), group.sub},
                {QStringLiteral("archive"), group.archive},
                {QStringLiteral("skip_auto_update"), group.skipAutoUpdate},
                {QStringLiteral("auto_clear_unavailable"), group.autoClearUnavailable},
                {QStringLiteral("front_proxy"), group.frontProxy},
                {QStringLiteral("landing_proxy"), group.landingProxy},
                {QStringLiteral("own_route"), group.ownRoute},
                {QStringLiteral("import_sub_route"), group.importSubRoute},
                {QStringLiteral("options"), snapGroupOptions(group.options)},
            };
        }

        const QStringList kSnapRouteActions = {QStringLiteral("route-options"), QStringLiteral("reject"), QStringLiteral("hijack-dns"),
                                               QStringLiteral("sniff"), QStringLiteral("resolve")};
        const QStringList kSnapOutbounds = {QStringLiteral("proxy"), QStringLiteral("direct"), QStringLiteral("block"),
                                            QStringLiteral("warp_bypass"), QStringLiteral("server")};

        void snapBump(QJsonObject &counts, const QString &key) { counts[key] = counts.value(key).toInt() + 1; }

        // The routing profile by its source: counts and built-in rule-set names only, and its name when given.
        QJsonObject snapRoute(const RouteInfo &route, const std::function<bool(const QString &)> &builtinRuleSet) {
            static const QRegularExpression typeToken(QStringLiteral("^[a-z0-9_]{1,40}$"));
            QJsonObject types, matchers, actions;
            std::set<QString> builtin;
            int otherSets = 0, disabled = 0, remote = 0;
            for (const auto &rule : route.rules) {
                if (rule.disabled) ++disabled;
                if (rule.remote) ++remote;
                snapBump(types, typeToken.match(rule.type).hasMatch() ? rule.type : QStringLiteral("other"));
                // Only the actions sing-box knows: anything else a crafted profile carries is "other".
                const QString action = rule.action.isEmpty() ? QStringLiteral("route") : rule.action;
                const QString outbound = kSnapOutbounds.contains(rule.outbound) ? rule.outbound : QStringLiteral("server");
                if (action == QLatin1String("route") || action == QLatin1String("bypass")) snapBump(actions, action + u':' + outbound);
                else if (kSnapRouteActions.contains(action)) snapBump(actions, action);
                else snapBump(actions, QStringLiteral("other"));
                for (const auto &matcher : rule.matchers) snapBump(matchers, matcher);
                for (const auto &entry : rule.ruleSets) {
                    const QString name = entry.trimmed();
                    if (name.isEmpty()) continue;
                    if (builtinRuleSet && builtinRuleSet(name)) builtin.insert(name);
                    else ++otherSets;
                }
            }
            QJsonArray sets;
            for (const auto &name : builtin) sets.append(name);
            QJsonObject out{
                {QStringLiteral("source"), route.source},
                {QStringLiteral("rules"), static_cast<int>(route.rules.size())},
                {QStringLiteral("types"), types},
                {QStringLiteral("matchers"), matchers},
                {QStringLiteral("actions"), actions},
                {QStringLiteral("disabled"), disabled},
                {QStringLiteral("remote_rules"), remote},
                {QStringLiteral("rule_sets"), sets},
                {QStringLiteral("rule_sets_other"), otherSets},
                {QStringLiteral("default_outbound"), kSnapOutbounds.contains(route.defaultOutbound) ? route.defaultOutbound : QStringLiteral("server")},
                {QStringLiteral("custom_dns"), route.customDns},
                {QStringLiteral("auto_update"), route.autoUpdate},
            };
            const bool named = route.source == QLatin1String("builtin") || route.source == QLatin1String("own");
            if (named && !route.name.isEmpty()) out[QStringLiteral("name")] = route.name.left(200);
            return out;
        }

        QJsonValue snapCrownValue(const QJsonObject &crown, const QString &key, const SnapshotRule &rule) {
            const auto value = crown.value(key);
            if (!value.isUndefined()) return value;
            return rule.crownDefault.isUndefined() ? QJsonValue(QJsonValue::Null) : rule.crownDefault;
        }

        QJsonObject snapSettings(const Input &input) {
            QJsonObject out;
            for (const auto &item : input.throne) {
                const auto *rule = SnapshotLabels::ThroneRuleOf(item.key);
                if (rule == nullptr || rule->label == SnapshotLabel::Skip) continue;
                out[item.key] = Shown(*rule, item.value, item.defaultValue);
            }
            const auto &crown = SnapshotLabels::Crown();
            for (auto it = crown.cbegin(); it != crown.cend(); ++it) {
                if (it->label == SnapshotLabel::Skip) continue;
                const QJsonValue defaultValue = it->crownDefault.isUndefined() ? QJsonValue(QJsonValue::Null) : it->crownDefault;
                out[QString::fromLatin1(SnapshotLabels::kCrownPrefix) + it.key()] = Shown(*it, snapCrownValue(input.crown, it.key(), *it), defaultValue);
            }
            return out;
        }

        int snapUnlabeled(const Input &input) {
            int count = 0;
            for (const auto &item : input.throne) {
                if (SnapshotLabels::ThroneRuleOf(item.key) == nullptr) ++count;
            }
            for (auto it = input.crown.constBegin(); it != input.crown.constEnd(); ++it) {
                if (SnapshotLabels::CrownRuleOf(it.key()) == nullptr) ++count;
            }
            return count;
        }

        QJsonObject snapUi(const Input &input) {
            const auto crown = [&input](const char *key) {
                const QString name = QString::fromLatin1(key);
                return snapSent(snapCrownValue(input.crown, name, *SnapshotLabels::CrownRuleOf(name)));
            };
            QJsonValue language = QJsonValue::Null;
            for (const auto &item : input.throne) {
                if (item.key == QLatin1String("language")) language = snapSent(item.value);
            }
            return QJsonObject{
                {QStringLiteral("advanced"), crown("advanced_mode")},
                // The interface is never remembered: every launch opens the simple one (CrownUi).
                {QStringLiteral("launch"), QStringLiteral("simple")},
                {QStringLiteral("traffic_mode"), crown("traffic_mode")},
                {QStringLiteral("language"), language},
                {QStringLiteral("theme"), crown("theme")},
                {QStringLiteral("service_mode"), crown("connection_method")},
            };
        }

        int snapSize(const QJsonObject &content) { return static_cast<int>(Canonical(content).size()); }
    } // namespace

    QList<ThroneValue> ThroneValues(const Configs::SettingsValues &values) {
        static const Configs::SettingsValues defaults{};
        const auto json = [](const Configs::SettingsValues &from, const Configs::SettingsSchema::Key &key) -> QJsonValue {
            return std::visit(
                [&from, &key](const auto &member) -> QJsonValue {
                    using M = std::decay_t<decltype(member)>;
                    if constexpr (std::is_same_v<M, Configs::SettingsSchema::Custom>) {
                        // The VLESS preference is a number; the shortcut map is skipped by its label.
                        const auto text = QString::fromStdString(member.serialize(from));
                        bool ok = false;
                        const int number = text.toInt(&ok);
                        return ok ? QJsonValue(number) : QJsonValue(text);
                    } else {
                        const auto &value = from.*member;
                        using T = std::decay_t<decltype(value)>;
                        if constexpr (std::is_same_v<T, QStringList>) return QJsonArray::fromStringList(value);
                        else if constexpr (std::is_same_v<T, qint64>) return QJsonValue(static_cast<qint64>(value));
                        else return QJsonValue(value);
                    }
                },
                key.member);
        };
        QList<ThroneValue> out;
        for (const auto &key : Configs::SettingsSchema::Keys()) out.append({key.name, json(values, key), json(defaults, key)});
        return out;
    }

    QByteArray Built::Fields() const {
        QJsonObject fields = content;
        fields[QStringLiteral("hash")] = hash;
        return Canonical(fields);
    }

    QJsonValue Shown(const SnapshotRule &rule, const QJsonValue &value, const QJsonValue &defaultValue) {
        if (rule.label == SnapshotLabel::Send) return snapSent(value);
        if (rule.mask == SnapshotMask::Secret || rule.mask == SnapshotMask::None) return snapSet(snapIsSet(value));
        // Defaults and built-in values go as they are: they say nothing about the person.
        if (value == defaultValue || (value.isString() && rule.builtin.contains(value.toString()))) {
            return value.isUndefined() ? QJsonValue(QJsonValue::Null) : value;
        }
        switch (rule.mask) {
            case SnapshotMask::Address: return Address(value.toString(), false);
            case SnapshotMask::Dns: return Address(value.toString(), true);
            case SnapshotMask::List: {
                auto out = snapSet(snapIsSet(value));
                out[QStringLiteral("count")] = snapCount(value);
                return out;
            }
            case SnapshotMask::Json: return OwnJson(value.toString());
            case SnapshotMask::Text:
            case SnapshotMask::Secret:
            case SnapshotMask::None: break;
        }
        return snapSet(snapIsSet(value));
    }

    std::optional<std::pair<QString, QString>> AddressParts(const QString &raw) {
        QString rest = raw.trimmed();
        // Non-ASCII is refused before lowering: U+212A (Kelvin sign) lowers to an ASCII 'k'.
        if (rest.isEmpty() || rest.contains(QStringLiteral("%40"), Qt::CaseInsensitive)) return std::nullopt;
        for (const QChar c : std::as_const(rest)) {
            if (c == u'@' || c.isSpace() || c.unicode() < 0x20 || c.unicode() >= 0x7f) return std::nullopt;
        }
        static const QRegularExpression schemeRe(QStringLiteral("^[a-z][a-z0-9+.-]{0,15}$"));
        static const QRegularExpression portPart(QStringLiteral("^(:\\d{1,5})?$"));
        static const QRegularExpression dnsName(
            QStringLiteral("^(?=.{1,253}$)[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$"));
        QString scheme;
        if (const auto mark = rest.indexOf(QStringLiteral("://")); mark >= 0) {
            scheme = rest.left(mark).toLower();
            if (!schemeRe.match(scheme).hasMatch()) return std::nullopt;
            rest = rest.mid(mark + 3);
        }
        qsizetype end = -1;
        for (qsizetype i = 0; i < rest.size(); ++i) {
            const QChar c = rest.at(i);
            if (c == u'/' || c == u'?' || c == u'#' || c == u'\\') {
                end = i;
                break;
            }
        }
        const QString authority = end >= 0 ? rest.left(end) : rest;
        QString host;
        if (authority.startsWith(u'[')) {
            const auto close = authority.indexOf(u']');
            if (close <= 0 || !portPart.match(authority.mid(close + 1)).hasMatch()) return std::nullopt;
            host = authority.mid(1, close - 1);
        } else if (authority.count(u':') == 1) {
            const auto colon = authority.indexOf(u':');
            if (!portPart.match(authority.mid(colon)).hasMatch()) return std::nullopt;
            host = authority.left(colon);
        } else {
            host = authority;
        }
        host = host.toLower();
        if (host.endsWith(u'.')) host.chop(1);
        // A zone id ('%') fails both.
        const bool plain = host.contains(u':') ? snapIsIpv6(host) : dnsName.match(host).hasMatch();
        // Private DNS services name the account in the host (<id>.dns.nextdns.io): only the service goes.
        static const QStringList accountSuffixes = {QStringLiteral("dns.nextdns.io"), QStringLiteral("d.adguard-dns.com"),
                                                    QStringLiteral("dns.controld.com"), QStringLiteral("cloudflare-gateway.com"),
                                                    QStringLiteral("max.rethinkdns.com")};
        for (const auto &suffix : accountSuffixes) {
            if (host.endsWith(u'.' + suffix)) host = suffix;
        }
        // Services that give each account its own IPv6 address: only the network goes. NextDNS: 2a07:a8c0::/32 and
        // 2a07:a8c1::/32; Cloudflare Zero Trust DNS locations: 2a06:98c1:54::/48.
        if (plain && host.contains(u':')) {
            static const std::pair<QHostAddress, int> accountNets[] = {{QHostAddress(QStringLiteral("2a07:a8c0::")), 31},
                                                                       {QHostAddress(QStringLiteral("2a06:98c1:54::")), 48}};
            const QHostAddress address(host);
            for (const auto &[net, prefix] : accountNets) {
                if (address.isInSubnet(net, prefix)) host = net.toString();
            }
        }
        if (!plain) return std::nullopt;
        return std::make_pair(scheme, host);
    }

    QJsonValue Address(const QString &text, bool list) {
        QStringList parts;
        if (list) parts = snapDnsServers(text);
        else if (!text.trimmed().isEmpty()) parts.append(text.trimmed());
        if (parts.isEmpty()) return snapSet(false);
        QJsonArray shown;
        for (qsizetype i = 0; i < std::min<qsizetype>(parts.size(), kMaxServers); ++i) shown.append(snapAddressObject(parts.at(i)));
        if (shown.size() == 1) return shown.at(0);
        return shown;
    }

    QJsonObject OwnJson(const QString &text) {
        auto out = snapSet(!text.trimmed().isEmpty());
        if (text.trimmed().isEmpty()) return out;
        if (text.size() > kMaxJsonChars) {
            out[QStringLiteral("large")] = true;
            return out;
        }
        QJsonParseError error{};
        const auto document = QJsonDocument::fromJson(text.toUtf8(), &error);
        if (error.error != QJsonParseError::NoError || !document.isObject()) {
            out[QStringLiteral("valid")] = false;
            return out;
        }
        // sing-box keys are snake_case words; anything else (free text a key can carry) is only counted.
        static const QRegularExpression jsonKey(QStringLiteral("^[a-z][a-z0-9_]{0,31}$"));
        std::set<QString> named;
        int other = 0;
        for (const auto &key : document.object().keys()) {
            if (jsonKey.match(key).hasMatch()) named.insert(key);
            else ++other;
        }
        QJsonArray keys;
        for (const auto &key : named) {
            if (keys.size() >= kMaxJsonKeys) break;
            keys.append(key);
        }
        out[QStringLiteral("keys")] = keys;
        if (other > 0) out[QStringLiteral("keys_other")] = other;
        return out;
    }

    std::optional<QString> ShortUuid(const QString &url) {
        // The last path segments of a Remnawave subscription URL that name a client format, not the user.
        static const QStringList clientTypes = {QStringLiteral("json"),  QStringLiteral("v2ray-json"), QStringLiteral("xray-json"),
                                                QStringLiteral("mihomo"), QStringLiteral("clash"),     QStringLiteral("stash"),
                                                QStringLiteral("singbox"), QStringLiteral("singbox-legacy"), QStringLiteral("info")};
        static const QRegularExpression shortUuid(QStringLiteral("^[A-Za-z0-9._~-]{1,128}$"));
        const QUrl parsed(url.trimmed(), QUrl::StrictMode);
        if (!parsed.isValid() || (parsed.scheme() != QLatin1String("http") && parsed.scheme() != QLatin1String("https"))) return std::nullopt;
        QStringList segments = parsed.path(QUrl::FullyDecoded).split(u'/', Qt::SkipEmptyParts);
        if (segments.isEmpty()) return std::nullopt;
        const QString last = segments.last();
        const QString candidate = clientTypes.contains(last.toLower()) && segments.size() >= 2 ? segments.at(segments.size() - 2) : last;
        if (!shortUuid.match(candidate).hasMatch()) return std::nullopt;
        return candidate;
    }

    std::optional<QString> SubHash(const QString &url) {
        const auto shortUuid = ShortUuid(url);
        if (!shortUuid) return std::nullopt;
        return Sha256(QStringLiteral("crown-telemetry:%1").arg(*shortUuid).toUtf8());
    }

    QByteArray Canonical(const QJsonObject &object) {
        // QJsonObject keeps its keys sorted, and the compact form has no spaces: the same content gives the same text.
        return QJsonDocument(object).toJson(QJsonDocument::Compact);
    }

    QString Sha256(const QByteArray &bytes) {
        return QString::fromLatin1(QCryptographicHash::hash(bytes, QCryptographicHash::Sha256).toHex());
    }

    std::optional<Built> Build(const Input &input) {
        QJsonObject content;
        content[QStringLiteral("settings")] = snapSettings(input);
        content[QStringLiteral("unlabeled")] = snapUnlabeled(input);
        std::map<QString, QJsonObject> groups;
        for (const auto &group : input.groups) groups.emplace(group.sub, snapGroup(group));
        QJsonArray groupArray;
        for (const auto &[sub, group] : groups) groupArray.append(group);
        content[QStringLiteral("groups")] = groupArray;
        if (input.route) content[QStringLiteral("route")] = snapRoute(*input.route, input.builtinRuleSet);
        switch (input.selected) {
            case SelectedKind::Own:
                content[QStringLiteral("selected_kind")] = QStringLiteral("own");
                content[QStringLiteral("selected_server")] = QJsonObject{{QStringLiteral("name"), input.selectedName.left(200)}};
                break;
            case SelectedKind::Auto: content[QStringLiteral("selected_kind")] = QStringLiteral("auto"); break;
            case SelectedKind::Foreign:
                content[QStringLiteral("selected_kind")] = QStringLiteral("foreign");
                content[QStringLiteral("selected_server")] = QJsonObject{{QStringLiteral("foreign"), true}};
                break;
            case SelectedKind::None: content[QStringLiteral("selected_kind")] = QStringLiteral("none"); break;
        }
        content[QStringLiteral("ui")] = snapUi(input);

        // Too big: the rule-set names go first, then groups from the end.
        if (snapSize(content) > kMaxContentBytes && content.contains(QStringLiteral("route"))) {
            auto route = content.value(QStringLiteral("route")).toObject();
            route[QStringLiteral("rule_sets")] = QJsonArray{};
            content[QStringLiteral("route")] = route;
            content[QStringLiteral("truncated")] = true;
        }
        while (snapSize(content) > kMaxContentBytes && !groupArray.isEmpty()) {
            groupArray.removeLast();
            content[QStringLiteral("groups")] = groupArray;
            content[QStringLiteral("truncated")] = true;
        }
        if (snapSize(content) > kMaxContentBytes) return std::nullopt;
        Built built;
        built.content = content;
        built.canonical = Canonical(content);
        built.hash = Sha256(built.canonical);
        return built;
    }

} // namespace Crown::Telemetry::SettingsSnapshot
