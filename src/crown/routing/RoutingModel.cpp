#include "src/crown/routing/RoutingModel.h"

#include <algorithm>

#include <QCoreApplication>
#include <QRegularExpression>
#include <QSet>
#include <QUrl>

namespace {

    using Crown::Routing::Direction;

    const QString kRoutingDirect = QStringLiteral("direct");
    const QString kRoutingVpn = QStringLiteral("vpn");

    // The service and group ids of core/crown/routing (idPattern).
    bool routingIsId(const QString &id) {
        static const QRegularExpression re(QStringLiteral("^[a-z0-9][a-z0-9_-]{0,31}$"));
        return re.match(id).hasMatch();
    }

    bool routingHasControl(const QString &text) {
        for (const QChar c : text) {
            if (c.category() == QChar::Other_Control || c.category() == QChar::Other_Format) return true;
        }
        return false;
    }

    QStringList routingStrings(const QJsonValue &value) {
        QStringList out;
        for (const auto &item : value.toArray()) {
            if (item.isString() && !item.toString().isEmpty() && !out.contains(item.toString())) out << item.toString();
        }
        return out;
    }

    // The outbound of Throne's share format.
    QString routingOutbound(Direction direction) {
        return direction == Direction::Direct ? QStringLiteral("direct") : QStringLiteral("proxy");
    }

    QString routingRuleName(QSet<QString> &used, const QString &wanted) {
        QString name = wanted;
        for (int n = 2; used.contains(name); ++n) name = QStringLiteral("%1 (%2)").arg(wanted).arg(n);
        used.insert(name);
        return name;
    }

    QJsonObject routingRule(QSet<QString> &used, const QString &name, Direction direction, const QString &attr, const QStringList &values) {
        return QJsonObject{
            {QStringLiteral("type"), QStringLiteral("custom")},
            {QStringLiteral("name"), routingRuleName(used, name)},
            {QStringLiteral("action"), QStringLiteral("route")},
            {QStringLiteral("outbound"), routingOutbound(direction)},
            {attr, QJsonArray::fromStringList(values)},
        };
    }

    // A value the share format writes for a condition that is not set.
    bool routingUnset(const QJsonValue &value) {
        if (value.isUndefined() || value.isNull()) return true;
        if (value.isBool()) return !value.toBool();
        if (value.isString()) return value.toString().isEmpty();
        if (value.isArray()) return value.toArray().isEmpty();
        return false;
    }

} // namespace

namespace Crown::Routing {

    QString DirectionKey(Direction direction) {
        return direction == Direction::Direct ? kRoutingDirect : kRoutingVpn;
    }

    std::optional<Direction> ParseDirection(const QString &key) {
        if (key == kRoutingDirect) return Direction::Direct;
        if (key == kRoutingVpn) return Direction::Vpn;
        return std::nullopt;
    }

    const Service *ServiceList::service(const QString &id) const {
        for (const auto &item : services) {
            if (item.id == id) return &item;
        }
        return nullptr;
    }

    QStringList ServiceList::servicesOf(const QString &groupId) const {
        QStringList out;
        for (const auto &item : services) {
            if (!groupId.isEmpty() && item.group == groupId) out << item.id;
        }
        return out;
    }

    QJsonObject ServiceListToJson(const ServiceList &list) {
        QJsonArray groups;
        for (const auto &group : list.groups) {
            groups << QJsonObject{{QStringLiteral("id"), group.id}, {QStringLiteral("title"), group.title}, {QStringLiteral("subtitle"), group.subtitle}};
        }
        QJsonArray services;
        for (const auto &service : list.services) {
            QJsonArray rules;
            for (const auto &rule : service.rules) {
                QJsonArray sets;
                for (const auto &set : rule.ruleSets) sets << QJsonObject{{QStringLiteral("listName"), set.listName}, {QStringLiteral("url"), set.url}};
                QJsonObject item{{QStringLiteral("ruleSets"), sets}, {QStringLiteral("processNames"), QJsonArray::fromStringList(rule.processNames)}};
                if (rule.fixed) item.insert(QStringLiteral("fixed"), DirectionKey(*rule.fixed));
                rules << item;
            }
            services << QJsonObject{
                {QStringLiteral("id"), service.id},
                {QStringLiteral("group"), service.group},
                {QStringLiteral("title"), service.title},
                {QStringLiteral("subtitle"), service.subtitle},
                {QStringLiteral("default"), DirectionKey(service.defaultDirection)},
                {QStringLiteral("rules"), rules},
            };
        }
        return QJsonObject{{QStringLiteral("version"), list.version}, {QStringLiteral("groups"), groups}, {QStringLiteral("services"), services}};
    }

    ServiceList ServiceListFromJson(const QJsonObject &json) {
        ServiceList list;
        list.version = std::max(0, json.value(QStringLiteral("version")).toInt(0));
        QSet<QString> groupIds;
        for (const auto &value : json.value(QStringLiteral("groups")).toArray()) {
            const auto obj = value.toObject();
            Group group{obj.value(QStringLiteral("id")).toString(), obj.value(QStringLiteral("title")).toString(),
                        obj.value(QStringLiteral("subtitle")).toString()};
            if (!routingIsId(group.id) || group.title.isEmpty() || groupIds.contains(group.id)) continue;
            groupIds.insert(group.id);
            list.groups << group;
        }
        QSet<QString> serviceIds;
        for (const auto &value : json.value(QStringLiteral("services")).toArray()) {
            const auto obj = value.toObject();
            Service service;
            service.id = obj.value(QStringLiteral("id")).toString();
            service.group = obj.value(QStringLiteral("group")).toString();
            service.title = obj.value(QStringLiteral("title")).toString();
            service.subtitle = obj.value(QStringLiteral("subtitle")).toString();
            const auto direction = ParseDirection(obj.value(QStringLiteral("default")).toString());
            if (!routingIsId(service.id) || serviceIds.contains(service.id) || service.title.isEmpty() || !direction) continue;
            if (!service.group.isEmpty() && !groupIds.contains(service.group)) service.group.clear();
            service.defaultDirection = *direction;
            for (const auto &ruleValue : obj.value(QStringLiteral("rules")).toArray()) {
                const auto ruleObj = ruleValue.toObject();
                ServiceRule rule;
                for (const auto &setValue : ruleObj.value(QStringLiteral("ruleSets")).toArray()) {
                    const auto setObj = setValue.toObject();
                    RuleSet set{setObj.value(QStringLiteral("listName")).toString(), setObj.value(QStringLiteral("url")).toString()};
                    if (set.url.startsWith(QStringLiteral("https://")) && !rule.ruleSets.contains(set)) rule.ruleSets << set;
                }
                rule.processNames = routingStrings(ruleObj.value(QStringLiteral("processNames")));
                if (ruleObj.contains(QStringLiteral("fixed"))) {
                    rule.fixed = ParseDirection(ruleObj.value(QStringLiteral("fixed")).toString());
                    if (!rule.fixed) continue;
                }
                // One kind or the other, as the core's list has it.
                if (rule.ruleSets.isEmpty() == rule.processNames.isEmpty()) continue;
                service.rules << rule;
            }
            if (service.rules.isEmpty()) continue;
            serviceIds.insert(service.id);
            list.services << service;
        }
        return list;
    }

    QJsonArray ChoicesToJson(const Choices &choices) {
        QStringList entries;
        for (auto it = choices.cbegin(); it != choices.cend(); ++it) entries << it.key() + u':' + DirectionKey(it.value());
        entries.sort();
        return QJsonArray::fromStringList(entries);
    }

    Choices ChoicesFromJson(const QJsonValue &json) {
        Choices out;
        for (const auto &item : json.toArray()) {
            const QString entry = item.toString();
            const qsizetype colon = entry.indexOf(u':');
            if (colon <= 0) continue;
            const QString id = entry.left(colon);
            const auto direction = ParseDirection(entry.mid(colon + 1));
            if (direction && routingIsId(id)) out.insert(id, *direction);
        }
        return out;
    }

    Direction DirectionOf(const Service &service, const Choices &choices) {
        return choices.value(service.id, service.defaultDirection);
    }

    ServiceList DisplayServices(ServiceList list) {
        // The core's services.json has Russian labels and can update independently of the app.
        // Only translate known text so a revised name or description from the list wins.
        const auto localize = [](QString &text) {
            if (text == QStringLiteral("Игры и лаунчеры")) text = QCoreApplication::translate("Crown::Routing", "Games and launchers");
            else if (text == QStringLiteral("Популярные игры")) text = QCoreApplication::translate("Crown::Routing", "Popular games");
            else if (text == QStringLiteral("Нейросети")) text = QCoreApplication::translate("Crown::Routing", "AI services");
            else if (text == QStringLiteral("магазин, вход и загрузки")) text = QCoreApplication::translate("Crown::Routing", "store, sign-in and downloads");
            else if (text == QStringLiteral("сама игра, по имени процесса")) text = QCoreApplication::translate("Crown::Routing", "game traffic by process name");
            else if (text == QStringLiteral("Мессенджер и голосовые каналы")) text = QCoreApplication::translate("Crown::Routing", "Messaging and voice channels");
            else if (text == QStringLiteral("Мессенджер")) text = QCoreApplication::translate("Crown::Routing", "Messaging");
            else if (text == QStringLiteral("Видео напрямую, служебные адреса — через VPN"))
                text = QCoreApplication::translate("Crown::Routing", "Video goes direct, service addresses through the VPN");
            else if (text == QStringLiteral("ChatGPT, Claude, Gemini и другие")) text = QCoreApplication::translate("Crown::Routing", "ChatGPT, Claude, Gemini and others");
        };
        for (auto &group : list.groups) {
            localize(group.title);
            localize(group.subtitle);
        }
        for (auto &service : list.services) {
            localize(service.title);
            localize(service.subtitle);
        }
        return list;
    }

    QStringList ServiceSummary(const ServiceList &list, const Choices &choices, const QStringList &unavailable, Direction direction) {
        QStringList names, fixed;
        QSet<QString> collapsed;
        for (const auto &group : list.groups) {
            if (GroupDirection(list, group.id, choices) != direction) continue;
            const auto ids = list.servicesOf(group.id);
            if (std::any_of(ids.begin(), ids.end(), [&](const QString &id) { return unavailable.contains(id); })) continue;
            collapsed.insert(group.id);
            names << group.title;
        }
        for (const auto &service : list.services) {
            if (unavailable.contains(service.id)) continue;
            if (!collapsed.contains(service.group) && DirectionOf(service, choices) == direction) {
                names << (service.id == QLatin1String("twitch")
                              ? QCoreApplication::translate("Crown::Routing", "Twitch video") : service.title);
            }
            if (std::any_of(service.rules.begin(), service.rules.end(), [direction](const ServiceRule &rule) {
                    return rule.fixed == direction;
                })) {
                fixed << QCoreApplication::translate("Crown::Routing", "%1 service addresses").arg(service.title);
            }
        }
        return names + fixed;
    }

    std::optional<Direction> GroupDirection(const ServiceList &list, const QString &groupId, const Choices &choices) {
        std::optional<Direction> shared;
        for (const auto &id : list.servicesOf(groupId)) {
            const Direction direction = DirectionOf(*list.service(id), choices);
            if (shared && *shared != direction) return std::nullopt;
            shared = direction;
        }
        return shared;
    }

    OwnRuleSummary SummarizeOwnRules(const QList<OwnRule> &rules, const std::function<bool(const QString &)> &programMissing) {
        OwnRuleSummary summary;
        for (const auto &rule : rules) {
            if (rule.kind == OwnRule::Kind::Program && programMissing(rule.value)) summary.missingPrograms.insert(rule.value);
            else if (rule.direction == Direction::Direct) ++summary.direct;
            else ++summary.vpn;
        }
        return summary;
    }

    QJsonArray OwnRulesToJson(const QList<OwnRule> &rules) {
        QJsonArray out;
        for (const auto &rule : rules) {
            out << QJsonObject{
                {QStringLiteral("kind"), rule.kind == OwnRule::Kind::Program ? QStringLiteral("program") : QStringLiteral("domain")},
                {QStringLiteral("direction"), DirectionKey(rule.direction)},
                {QStringLiteral("value"), rule.value},
            };
        }
        return out;
    }

    QList<OwnRule> OwnRulesFromJson(const QJsonValue &json) {
        QList<OwnRule> out;
        for (const auto &value : json.toArray()) {
            if (out.size() >= kMaxOwnRules) break;
            const auto obj = value.toObject();
            const QString kind = obj.value(QStringLiteral("kind")).toString();
            const auto direction = ParseDirection(obj.value(QStringLiteral("direction")).toString());
            OwnRule rule;
            rule.value = obj.value(QStringLiteral("value")).toString();
            if (!direction) continue;
            rule.direction = *direction;
            if (kind == QLatin1String("program")) {
                rule.kind = OwnRule::Kind::Program;
                if (!IsProgramPath(rule.value)) continue;
            } else if (kind == QLatin1String("domain")) {
                rule.kind = OwnRule::Kind::Domain;
                if (rule.value.isEmpty() || CanonicalDomain(rule.value) != rule.value) continue;
            } else {
                continue;
            }
            const bool repeated = std::any_of(out.cbegin(), out.cend(), [&rule](const OwnRule &other) {
                return other.kind == rule.kind && other.value == rule.value;
            });
            if (!repeated) out << rule;
        }
        return out;
    }

    QString CanonicalDomain(const QString &text) {
        QString host = text.trimmed().toLower();
        if (host.startsWith(QStringLiteral("*."))) host.remove(0, 2);
        if (host.startsWith(u'.')) host.remove(0, 1);
        if (host.endsWith(u'.')) host.chop(1);
        if (host.isEmpty() || host.size() > 253 || routingHasControl(host)) return {};
        // A scheme, a port, a path, a user or a query: not a bare domain.
        for (const QChar c : std::as_const(host)) {
            if (c.isSpace() || c == u'/' || c == u'\\' || c == u':' || c == u'@' || c == u'?' || c == u'#' || c == u'*') return {};
        }
        const QString ace = QString::fromLatin1(QUrl::toAce(host));
        if (ace.isEmpty() || ace.size() > 253) return {};
        static const QRegularExpression label(QStringLiteral("^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$"));
        const QStringList labels = ace.split(u'.');
        for (const auto &part : labels) {
            if (!label.match(part).hasMatch()) return {};
        }
        // 10.0.0.1 or 1.2: an address, which a domain rule never matches.
        static const QRegularExpression digits(QStringLiteral("^[0-9]+$"));
        if (digits.match(labels.last()).hasMatch()) return {};
        return ace;
    }

    bool IsProgramPath(const QString &path) {
        if (path.isEmpty() || path.size() > 32767 || routingHasControl(path) || path != path.trimmed()) return false;
        if (path.endsWith(u'/') || path.endsWith(u'\\')) return false;
        // The core reports Windows paths with backslashes; a path with / would never match.
        const bool drive = path.size() >= 3 && path[0].isLetter() && path[0].unicode() < 0x80 && path[1] == u':' && path[2] == u'\\';
        const bool unc = path.startsWith(QStringLiteral("\\\\")) && path.size() > 2;
        if (drive || unc) return !path.contains(u'/');
        return path.startsWith(u'/') && path.size() > 1;
    }

    bool IsNarrowFolder(const QString &folder, const QStringList &broad) {
        if (!IsProgramPath(folder)) return false;
        const bool windows = !folder.startsWith(u'/');
        const auto same = windows ? Qt::CaseInsensitive : Qt::CaseSensitive;
        for (const auto &dir : broad) {
            if (!dir.isEmpty() && folder.compare(dir, same) == 0) return false;
        }
        const auto parts = folder.split(windows ? u'\\' : u'/', Qt::SkipEmptyParts);
        return parts.size() >= (windows ? 3 : 2);
    }

    bool IsLeadingServiceRule(const QJsonObject &rule) {
        const QString action = rule.value(QStringLiteral("action")).toString();
        static const QStringList service = {QStringLiteral("hijack-dns"), QStringLiteral("sniff"), QStringLiteral("resolve"),
                                            QStringLiteral("route-options")};
        if (service.contains(action)) return true;
        if (action != QLatin1String("route") || rule.value(QStringLiteral("ip_is_private")) != QJsonValue(true)) return false;
        if (rule.value(QStringLiteral("outbound")).toString() != QLatin1String("direct")) return false;
        // The private networks and nothing else: another condition would narrow the rule to something of the base's own.
        static const QSet<QString> plain = {QStringLiteral("name"), QStringLiteral("type"), QStringLiteral("action"), QStringLiteral("outbound"),
                                            QStringLiteral("ip_is_private"), QStringLiteral("disabled")};
        for (auto it = rule.constBegin(); it != rule.constEnd(); ++it) {
            if (!plain.contains(it.key()) && !routingUnset(it.value())) return false;
        }
        return true;
    }

    QJsonArray ComposeRules(const QJsonArray &baseRules, const ServiceList &list, const Choices &choices, const QList<OwnRule> &own,
                            const ComposeHooks &hooks) {
        QSet<QString> used;
        for (const auto &value : baseRules) used.insert(value.toObject().value(QStringLiteral("name")).toString());

        QJsonArray out;
        qsizetype base = 0;
        for (; base < baseRules.size() && IsLeadingServiceRule(baseRules.at(base).toObject()); ++base) out << baseRules.at(base);

        // «Свои правила»: a program's path before a folder (a file of the folder may have the other direction), programs
        // before sites (the program's own choice covers every site it opens).
        QStringList paths[2], folders[2];
        QList<OwnRule> sites;
        for (const auto &rule : own) {
            const int at = rule.direction == Direction::Direct ? 0 : 1;
            if (rule.kind == OwnRule::Kind::Domain) {
                sites << rule;
                continue;
            }
            const QString pattern = hooks.folderPattern ? hooks.folderPattern(rule.value) : QString();
            if (pattern.isEmpty()) {
                if (!paths[at].contains(rule.value)) paths[at] << rule.value;
            } else if (!folders[at].contains(pattern)) {
                folders[at] << pattern;
            }
        }
        const auto text = [](const char *source) { return QCoreApplication::translate("Crown::Routing", source); };
        const Direction order[2] = {Direction::Direct, Direction::Vpn};
        for (const int at : {0, 1}) {
            if (paths[at].isEmpty()) continue;
            const QString name = at == 0 ? text(QT_TRANSLATE_NOOP("Crown::Routing", "Own rules: programs direct")) : text(QT_TRANSLATE_NOOP("Crown::Routing", "Own rules: programs through the VPN"));
            out << routingRule(used, name, order[at], QStringLiteral("process_path"), paths[at]);
        }
        for (const int at : {0, 1}) {
            if (folders[at].isEmpty()) continue;
            const QString name = at == 0 ? text(QT_TRANSLATE_NOOP("Crown::Routing", "Own rules: program folders direct")) : text(QT_TRANSLATE_NOOP("Crown::Routing", "Own rules: program folders through the VPN"));
            out << routingRule(used, name, order[at], QStringLiteral("process_path_regex"), folders[at]);
        }
        // A site covers its subdomains, so a deeper one goes first (mail.example.com through the VPN ahead of example.com
        // direct); sites of one depth never overlap, and those of a direction share a rule.
        std::stable_sort(sites.begin(), sites.end(), [](const OwnRule &a, const OwnRule &b) {
            const auto depthA = a.value.count(u'.'), depthB = b.value.count(u'.');
            if (depthA != depthB) return depthA > depthB;
            return a.direction == Direction::Direct && b.direction != Direction::Direct;
        });
        for (qsizetype from = 0; from < sites.size();) {
            const Direction direction = sites[from].direction;
            QStringList domains;
            for (; from < sites.size() && sites[from].direction == direction; ++from) {
                if (!domains.contains(sites[from].value)) domains << sites[from].value;
            }
            const QString name = direction == Direction::Direct ? text(QT_TRANSLATE_NOOP("Crown::Routing", "Own rules: sites direct")) : text(QT_TRANSLATE_NOOP("Crown::Routing", "Own rules: sites through the VPN"));
            out << routingRule(used, name, direction, QStringLiteral("domain_suffix"), domains);
        }

        // «Сервисы маршрутизации», in the list's order.
        for (const auto &service : list.services) {
            const Direction chosen = DirectionOf(service, choices);
            const QString name = QCoreApplication::translate("Crown::Routing", "Service: %1").arg(service.title);
            for (const auto &rule : service.rules) {
                const Direction direction = rule.fixed.value_or(chosen);
                if (!rule.processNames.isEmpty()) {
                    out << routingRule(used, name, direction, QStringLiteral("process_name"), rule.processNames);
                    continue;
                }
                QStringList sets;
                for (const auto &set : rule.ruleSets) {
                    const bool listed = !set.listName.isEmpty() && hooks.knownListName && hooks.knownListName(set.listName);
                    const QString entry = listed ? set.listName : set.url;
                    if (!entry.isEmpty() && !sets.contains(entry)) sets << entry;
                }
                if (!sets.isEmpty()) out << routingRule(used, name, direction, QStringLiteral("rule_set"), sets);
            }
        }

        for (; base < baseRules.size(); ++base) out << baseRules.at(base);
        return out;
    }

} // namespace Crown::Routing
