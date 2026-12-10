#include "src/crown/servers/WhitelistKeywords.h"

#include "src/crown/CheckConfig.h"

namespace Crown::Servers::WhitelistKeywords {

    QString Regex(const QStringList &keywords) {
        QStringList words;
        for (const auto &keyword : keywords) {
            const auto word = keyword.trimmed();
            if (!word.isEmpty() && !words.contains(word)) words << QRegularExpression::escape(word);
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

    const QStringList &Keywords() {
        return CheckConfig::WlKeywords();
    }

    bool IsWhitelistServer(const QString &name) {
        static const QRegularExpression pattern = Compile(Keywords());
        return pattern.match(name).hasMatch();
    }

}
