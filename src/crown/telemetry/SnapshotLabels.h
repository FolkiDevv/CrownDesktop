#pragma once

#include <QHash>
#include <QJsonValue>
#include <QSet>
#include <QString>

namespace Crown::Telemetry {

    // What the Снимок настроек does with a settings key (FolkiDevv/CrownDesktop#104; Crown's SnapshotLabels.kt).
    enum class SnapshotLabel {
        // The effective value as it is.
        Send,
        // Only what SnapshotMask lets through.
        Mask,
        // Never in the snapshot: state, ids, timestamps, history, the view of a window, or a value that only identifies
        // the person.
        Skip,
    };

    // How a SnapshotLabel::Mask value is shown. Defaults and SnapshotRule::builtin values always go as they are.
    enum class SnapshotMask {
        None,
        // {"set": bool}: never the value, its length or a hash.
        Secret,
        // An address or URL: only its scheme and host, never the user, port, path or query.
        Address,
        // A DNS server list (comma-separated): Address for each server, at most SettingsSnapshot::kMaxServers.
        Dns,
        // Free text: {"set": bool}.
        Text,
        // A list of addresses, ranges or lines: {"set": bool, "count": n}.
        List,
        // The user's own JSON: {"set": bool, "keys": [top-level keys]}.
        Json,
    };

    struct SnapshotRule {
        SnapshotLabel label = SnapshotLabel::Skip;
        SnapshotMask mask = SnapshotMask::None;
        // Values of a masked key that are constants of the code and go as they are, as its default does.
        QSet<QString> builtin;
        // Why a key is skipped; documentation and the test only.
        QString why;
        // The default of a key of crown.json (Throne's keys take theirs from SettingsValues); undefined: absent until set.
        QJsonValue crownDefault = QJsonValue::Undefined;
    };

    // The labels send/mask/skip of every settings key of the desktop, kept here instead of on Throne's SettingsSchema so
    // its files stay untouched (ADR 0001): a new Throne key without a label fails the test (tests/SnapshotTest.cpp) and
    // is counted in the snapshot's "unlabeled", never sent.
    namespace SnapshotLabels {
        // Every key of Throne's SettingsSchema::Keys(), by its database name.
        const QHash<QString, SnapshotRule> &Throne();
        // The keys of crown.json (CrownSettings). The snapshot shows them under "crown.<key>" next to Throne's keys.
        const QHash<QString, SnapshotRule> &Crown();

        // The prefix of a crown.json key in the snapshot's "settings": Throne has keys of the same names (theme).
        inline constexpr auto kCrownPrefix = "crown.";

        // The `remote` mark (#105, Crown's design D7): the stored keys a Удалённое изменение may write, each with the
        // name of the change's setting that writes it ("crown.traffic_mode" is crown.json's). Nothing else is in reach
        // of a change: no security, listener, secret or account key.
        const QHash<QString, QString> &Remote();

        // The rule of a Throne key, or nullptr when it has none.
        const SnapshotRule *ThroneRuleOf(const QString &key);
        const SnapshotRule *CrownRuleOf(const QString &key);
    } // namespace SnapshotLabels

} // namespace Crown::Telemetry
