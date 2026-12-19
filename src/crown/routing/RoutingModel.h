#pragma once

#include <functional>
#include <optional>

#include <QHash>
#include <QJsonArray>
#include <QJsonObject>
#include <QList>
#include <QSet>
#include <QString>
#include <QStringList>

// The «Сервисы маршрутизации» and «Свои правила» as data (ADR 0007), and how they go into the routing profile of «Умный»
// (FolkiDevv/CrownDesktop#163), without Qt Widgets and without Throne's database: crown_routing_test covers it. The
// stored state is in RoutingSettings (crown.json); the profile is built in TrafficModes.
namespace Crown::Routing {

    // Where the traffic of a rule goes.
    enum class Direction {
        Direct, // «Напрямую»: past the VPN
        Vpn,    // «Через VPN»
    };

    // "direct" / "vpn", as crown.json and the core's list spell them.
    QString DirectionKey(Direction direction);
    std::optional<Direction> ParseDirection(const QString &key);

    // A rule set of a service: Throne's list name (srslist.h, such as geosite-steam) when the core knows one, and the
    // https URL of the .srs file.
    struct RuleSet {
        QString listName;
        QString url;
        bool operator==(const RuleSet &) const = default;
    };

    // One rule of a service: its traffic matches any of the rule sets, or any of the process names (sing-box
    // process_name, the file name of the executable); never both kinds.
    struct ServiceRule {
        QList<RuleSet> ruleSets;
        QStringList processNames;
        // A direction that does not follow the service's switch (Twitch's service addresses always go through the VPN).
        std::optional<Direction> fixed;
        bool operator==(const ServiceRule &) const = default;
    };

    struct Service {
        // Stable across versions of the list: the user's choice is kept under it.
        QString id;
        // The id of its group, empty for a service of its own.
        QString group;
        QString title;
        QString subtitle;
        Direction defaultDirection = Direction::Vpn;
        // In order: they go into the profile so.
        QList<ServiceRule> rules;
        bool operator==(const Service &) const = default;
    };

    // An expandable row of «Маршрутизация», such as «Игры и лаунчеры».
    struct Group {
        QString id;
        QString title;
        QString subtitle;
        bool operator==(const Group &) const = default;
    };

    // The list of the core (CrownGetRoutingServices) for this OS: groups and services in the list's order.
    struct ServiceList {
        // 0: no answer of the core yet.
        int version = 0;
        QList<Group> groups;
        QList<Service> services;

        // nullptr when the list has no service of that id.
        const Service *service(const QString &id) const;
        // The ids of the group's services, in order.
        QStringList servicesOf(const QString &groupId) const;
        bool operator==(const ServiceList &) const = default;
    };

    QJsonObject ServiceListToJson(const ServiceList &list);
    // A stored list back; an entry that is not what ServiceListToJson writes is left out, as is a rule left without
    // anything to match and a service left without rules.
    ServiceList ServiceListFromJson(const QJsonObject &json);

    // Localize a copy for the two routing tabs only. Storage and profile generation use the original list.
    ServiceList DisplayServices(ServiceList list);

    // The user's position of each switch moved, by service id. An id the current list does not have is kept, and skipped
    // while it is missing: the service may come back in a later version of the list.
    using Choices = QHash<QString, Direction>;

    // Stored as sorted "<id>:<direction>" strings, such as "steam:vpn": the Снимок настроек sends them as they are, ids and
    // directions only.
    QJsonArray ChoicesToJson(const Choices &choices);
    // An entry that is no service id with "direct" or "vpn" is left out.
    Choices ChoicesFromJson(const QJsonValue &json);

    // Where the service's switch is: the user's choice, else its default.
    Direction DirectionOf(const Service &service, const Choices &choices);
    // The switch of a group: the direction all its services share, nullopt when they differ («настроены по
    // отдельности») or the group has none.
    std::optional<Direction> GroupDirection(const ServiceList &list, const QString &groupId, const Choices &choices);

    // Mode tab: collapse a whole group only if all its services apply in the same direction.
    QStringList ServiceSummary(const ServiceList &list, const Choices &choices, const QStringList &unavailable, Direction direction);

    // A rule of «Свои правила»: a program by the path of its file, or a site with its subdomains.
    struct OwnRule {
        enum class Kind {
            Program, // value: the full path, as the core reports it (case and the drive letter included)
            Domain,  // value: a domain in lowercase ASCII (punycode), without a leading dot
        };
        Kind kind = Kind::Domain;
        Direction direction = Direction::Direct;
        QString value;
        bool operator==(const OwnRule &) const = default;
    };

    // At most this many «Свои правила»: the list goes into every config.
    inline constexpr int kMaxOwnRules = 512;

    // A snapshot for the summaries and the missing-file badges. Mode and connection changes only read it.
    struct OwnRuleSummary {
        int direct = 0;
        int vpn = 0;
        QSet<QString> missingPrograms;

        int ready() const { return direct + vpn; }
        int total() const { return ready() + int(missingPrograms.size()); }
    };

    OwnRuleSummary SummarizeOwnRules(const QList<OwnRule> &rules, const std::function<bool(const QString &)> &programMissing);

    QJsonArray OwnRulesToJson(const QList<OwnRule> &rules);
    // Malformed entries and repeats of a kind and value are left out; at most kMaxOwnRules.
    QList<OwnRule> OwnRulesFromJson(const QJsonValue &json);

    // The domain a site rule is written for: trimmed, lowercase, without a leading "*." or "." and a trailing dot,
    // international names in punycode. Empty when text is no domain name (an address, a URL, a path, a bad label).
    QString CanonicalDomain(const QString &text);
    // An absolute path of a program file: C:\..., \\server\... on Windows, /... elsewhere; no control characters.
    bool IsProgramPath(const QString &path);
    // Whether a folder rule for this folder stays with one app: not one of broad (a home or a profile folder, compared
    // without case for Windows paths), and at least three parts deep on Windows (C:\Program Files\Discord,
    // \\server\share\app) and two elsewhere (/opt/app). A drive's root or D:\Portable would catch every program in it.
    bool IsNarrowFolder(const QString &folder, const QStringList &broad);

    // What the composition needs from Throne: whether the client's built-in rule-set list knows a name (else the rule
    // set goes by URL), and the process_path_regex for a program whose folder changes with updates (empty for one
    // matched by its path).
    struct ComposeHooks {
        std::function<bool(const QString &listName)> knownListName;
        std::function<QString(const QString &path)> folderPattern;
    };

    // Whether a rule of the base profile is a service rule that stays ahead of everything: DNS hijacking, sniffing,
    // resolving, route options, and the private networks direct.
    bool IsLeadingServiceRule(const QJsonObject &rule);

    // The rules of «Умный», in Throne's share format (RouteRule::to_share_json): the base's leading service rules, then
    // «Свои правила» (programs by path, programs by folder, sites; «Напрямую» before «Через VPN» in each, a deeper site
    // before the site it belongs to), then the
    // services in the list's order at their switches' directions, then the rest of the base (Russian sites direct; the
    // profile's default sends the rest through the VPN). Rule names are unique.
    QJsonArray ComposeRules(const QJsonArray &baseRules, const ServiceList &list, const Choices &choices, const QList<OwnRule> &own,
                            const ComposeHooks &hooks);

} // namespace Crown::Routing
