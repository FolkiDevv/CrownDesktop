#pragma once

#include <QString>
#include <QStringList>

// The «Конфигурация проверок» the client reads. The core holds the one in effect (core/crown/checkconfig: downloaded,
// with the bundled copy as its floor) and answers it through CrownGetCheckConfig; the client keeps its last answer in
// CrownSettings ("check_config"), so the managed auto-selectors and «Серверы» have it before the core is up. Until the
// first answer the client falls back to res/crown/config.json, the copy of Crown for Android's
// app/src/simple/assets/simple/config.json that the core bundles too.
namespace Crown::CheckConfig {

    // Keywords that make a server a «Сервер для БС» when its name contains one, case-insensitively: the core's, else
    // the bundled ones.
    QStringList WlKeywords();

    // The tier filters of the managed auto-selectors (#32): the servers for whitelists, and the ordinary servers. The
    // core's (CrownGetCheckConfig), else built from the bundled keywords as the core builds them, text for text
    // (WhitelistKeywords::Regex), so the first answer of the core changes nothing for the same keywords. Compiled with
    // QRegularExpression::CaseInsensitiveOption, as AutoSelectorPlan compiles tier filters.
    QString WhitelistTierPattern();
    QString OrdinaryTierPattern();

    // The version of the configuration the core answered last, 0 before its first answer.
    int Version();

    // DNS servers that the «Белые списки» mode uses (bundled only: CrownGetCheckConfig does not carry them).
    const QStringList &WhitelistDns();

    // Main thread: keeps what the core answered. An answer whose patterns do not compile is dropped. True when the
    // stored configuration changed; CrownSettings then emits changed(SettingsKey).
    bool StoreFromCore(int version, const QStringList &wlKeywords, const QString &whitelistTierPattern,
                       const QString &ordinaryTierPattern);

    // Main thread, once at startup: asks the core for its configuration whenever the core's RPC comes up and every
    // 15 minutes after (the core downloads a new one every 12 hours, or on «Починка»), and stores the answer.
    void InstallSync();

    extern const QString SettingsKey;

}
