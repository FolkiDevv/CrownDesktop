#pragma once

#include <QRegularExpression>
#include <QString>
#include <QStringList>

// «Серверы для БС» (GLOSSARY): a server is one when its name holds one of the keywords of the «Конфигурация проверок»
// (CheckConfig::WlKeywords) as a whole word, ignoring case. There is no other way to mark a server. Ported from Crown
// for Android's WhitelistKeywords.kt. The patterns are the dialect of the auto-selector's name and tier filters
// (AutoSelectorPlan compiles them case-insensitively and searches the whole name), so the managed auto-selectors take
// them as they are.
namespace Crown::Servers::WhitelistKeywords {

    // Found in a name that holds any keyword as a word: «БС» matches in «RU LTE обход БС» and «БС-2», not inside
    // «ОБСЕРВАТОРИЯ»; digits and punctuation count as word boundaries. No keyword: matches nothing.
    QString Regex(const QStringList &keywords);

    // Found in exactly the names Regex is not found in: the ordinary servers.
    QString NotRegex(const QStringList &keywords);

    // Regex compiled as the auto-selector compiles it.
    QRegularExpression Compile(const QStringList &keywords);

    bool IsWhitelistServer(const QString &name, const QStringList &keywords);

    // With CheckConfig::WlKeywords(): the core's configuration, the bundled copy until the core first answers.
    QStringList Keywords();
    bool IsWhitelistServer(const QString &name);

}
