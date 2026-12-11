#pragma once

#include <functional>
#include <optional>

#include <QByteArray>
#include <QJsonObject>
#include <QJsonValue>
#include <QList>
#include <QString>
#include <QStringList>

#include "src/crown/telemetry/SnapshotLabels.h"

namespace Configs {
    struct SettingsValues;
}

namespace Crown::Telemetry {

    // The Снимок настроек (FolkiDevv/CrownDesktop#104; Crown's SettingsSnapshot.kt, `SettingsSnapshotEvent` of the
    // contract), built from data the caller gathered: pure, so tests/SnapshotTest.cpp covers every masking rule. Each
    // part says what it lets through:
    // - settings: every labelled key (SnapshotLabels) with its effective value, masked by its label; crown.json's keys
    //   as "crown.<key>";
    // - unlabeled: how many keys have no label (never their names or values);
    // - groups: own subscriptions only, by their `sub` hash, without `hwid*` options, the user agent masked;
    // - route: the routing profile in effect by its source, rules only counted, only the names of built-in rule-sets;
    // - selected_kind, selected_server, ui.
    // Secrets never leave the client: the core gets the finished event (CrownTelemetryRecord).
    namespace SettingsSnapshot {
        // The content stays under this many bytes, leaving room for the envelope within the 64 KiB event limit.
        inline constexpr int kMaxContentBytes = 60 * 1024;
        // At most this many top-level keys of the user's own JSON, each at most kMaxKeyChars.
        inline constexpr int kMaxJsonKeys = 32;
        inline constexpr int kMaxKeyChars = 64;
        // Own JSON longer than this is not parsed (only set and large are shown).
        inline constexpr int kMaxJsonChars = 64 * 1024;
        // The longest sent text and the most entries of a sent list.
        inline constexpr int kMaxText = 64;
        inline constexpr int kMaxList = 32;
        // The most servers of a DNS list shown.
        inline constexpr int kMaxServers = 8;

        // One Throne key: its effective and its default value as JSON (bool, number, string or array of strings).
        struct ThroneValue {
            QString key;
            QJsonValue value;
            QJsonValue defaultValue;
        };

        // Every key of SettingsSchema::Keys() in values, with the default of a fresh SettingsValues.
        QList<ThroneValue> ThroneValues(const Configs::SettingsValues &values);

        // A group of an own subscription: its `sub` hash and what describes its settings.
        struct Group {
            QString sub;
            bool archive = false;
            bool skipAutoUpdate = false;
            bool autoClearUnavailable = false;
            bool frontProxy = false;
            bool landingProxy = false;
            bool ownRoute = false;
            bool importSubRoute = false;
            // SubscriptionOptions::ToJson(): the group's options, defaults omitted.
            QJsonObject options;
        };

        // One rule of the routing profile, as the snapshot counts it.
        struct RouteRuleInfo {
            // ruleTypeToToken: "custom", "simple_address_proxy", …
            QString type;
            bool disabled = false;
            bool remote = false;
            // RouteRule::action, "route" when empty.
            QString action;
            // "proxy", "direct", "block", "warp_bypass" or "server".
            QString outbound;
            // The matcher kinds the rule uses (kRouteMatchers names).
            QStringList matchers;
            QStringList ruleSets;
        };

        struct RouteInfo {
            // builtin | own | foreign | remote | raw | user.
            QString source;
            // Only for builtin (the token "smart" or "whitelist") and own (the profile's name).
            QString name;
            QList<RouteRuleInfo> rules;
            QString defaultOutbound;
            bool customDns = false;
            bool autoUpdate = false;
        };

        enum class SelectedKind { None, Own, Auto, Foreign };

        struct Input {
            QList<ThroneValue> throne;
            // crown.json as it is stored.
            QJsonObject crown;
            QList<Group> groups;
            std::optional<RouteInfo> route;
            // Whether a rule-set entry is a name of the built-in catalog (anything else is only counted).
            std::function<bool(const QString &)> builtinRuleSet;
            SelectedKind selected = SelectedKind::None;
            // The name of an own server (SelectedKind::Own).
            QString selectedName;
        };

        struct Built {
            QJsonObject content;
            // The canonical form: keys sorted at every level, no spaces. What hash covers.
            QByteArray canonical;
            // sha256 of canonical, 64 lowercase hex digits.
            QString hash;

            // The event's own fields: the content and hash.
            QByteArray Fields() const;
        };

        // The snapshot of input, shrunk under kMaxContentBytes; nullopt only when even the shrunk one does not fit.
        std::optional<Built> Build(const Input &input);

        // value as the snapshot shows it under rule.
        QJsonValue Shown(const SnapshotRule &rule, const QJsonValue &value, const QJsonValue &defaultValue);

        // Only the scheme and host of text: {"scheme","host"}, {"set": true} when no host can be told apart, {"set":
        // false} when empty. A DNS list may name several servers separated by commas: an array of those then.
        QJsonValue Address(const QString &text, bool list);
        // (scheme or "", host) of an address that is reportable (Crown's TelemetryAddress), else nullopt.
        std::optional<std::pair<QString, QString>> AddressParts(const QString &raw);

        // The user's own JSON: whether it is set and its snake_case top-level keys.
        QJsonObject OwnJson(const QString &text);

        // The `sub` of a subscription URL: sha256("crown-telemetry:" + shortUuid), nullopt without a shortUuid.
        std::optional<QString> SubHash(const QString &url);
        std::optional<QString> ShortUuid(const QString &url);

        QByteArray Canonical(const QJsonObject &object);
        QString Sha256(const QByteArray &bytes);
    } // namespace SettingsSnapshot

} // namespace Crown::Telemetry
