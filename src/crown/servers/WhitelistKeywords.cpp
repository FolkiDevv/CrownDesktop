#include "src/crown/servers/WhitelistKeywords.h"

#include "src/crown/CheckConfig.h"

namespace Crown::Servers::WhitelistKeywords {

    QString Regex(const QStringList &keywords) {
        QStringList words;
        for (const auto &keyword : keywords) {
            const auto word = QRegularExpression::escape(keyword.trimmed());
            if (!word.isEmpty() && !words.contains(word)) words << word;
        }
        if (words.isEmpty()) return QStringLiteral("(?!)");
        return QStringLiteral("(?<!\\p{L})(?:%1)(?!\\p{L})").arg(words.join(QLatin1Char('|')));
    }

    QString NotRegex(const QStringList &keywords) {
        return QStringLiteral("(?s)^(?!.*%1)").arg(Regex(keywords));
    }

    QRegularExpression Compile(const QStringList &keywords) {
        return QRegularExpression(Regex(keywords), QRegularExpression::CaseInsensitiveOption);
    }

    bool IsWhitelistServer(const QString &name, const QStringList &keywords) {
        return Compile(keywords).match(name).hasMatch();
    }

    QStringList Keywords() {
        return CheckConfig::WlKeywords();
    }

    bool IsWhitelistServer(const QString &name) {
        // Compiled again only when the keywords change (a new configuration from the core). Main thread, as the catalog.
        static QStringList compiledFor;
        static QRegularExpression pattern;
        static bool compiled = false;
        const auto keywords = Keywords();
        if (!compiled || keywords != compiledFor) {
            compiledFor = keywords;
            pattern = Compile(keywords);
            compiled = true;
        }
        return pattern.match(name).hasMatch();
    }

}
