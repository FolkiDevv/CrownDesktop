#include "src/crown/subscriptions/ProviderLinks.h"

#include <QRegularExpression>
#include <QUrl>

namespace Crown::Subscriptions::ProviderLinks {

    namespace {

        // `//host…` with a host before the path, query or fragment and before any port. No user info: in
        // `https://bank.example@evil.example/` the host is the part after `@`, and the link would mislead.
        bool crownProviderHasHost(QStringView rest) {
            if (!rest.startsWith(u"//")) return false;
            QStringView authority = rest.mid(2);
            for (qsizetype i = 0; i < authority.size(); ++i) {
                const QChar c = authority.at(i);
                if (c == u'/' || c == u'?' || c == u'#' || c == u'\\') {
                    authority = authority.left(i);
                    break;
                }
            }
            if (authority.contains(u'@')) return false;
            QStringView host = authority;
            // An IPv6 literal keeps its colons.
            if (host.startsWith(u'[')) {
                const qsizetype end = host.indexOf(u']');
                if (end < 0) return false;
                host = host.mid(1, end - 1);
            } else if (const qsizetype colon = host.indexOf(u':'); colon >= 0) {
                host = host.left(colon);
            }
            if (host.trimmed().isEmpty()) return false;
            for (const QChar c : host) {
                if (c.isSpace() || c.category() == QChar::Other_Control) return false;
            }
            return true;
        }

    }

    QString Safe(const QString &raw, bool allowTg) {
        const QString text = raw.trimmed();
        static const QRegularExpression scheme(QStringLiteral("^([A-Za-z][A-Za-z0-9+.\\-]*):"));
        const auto match = scheme.match(text);
        if (!match.hasMatch()) return {};
        // No line breaks or other control characters anywhere: the link is shown and handed to the system as one line.
        for (const QChar c : text) {
            if (c.category() == QChar::Other_Control) return {};
        }
        const QString name = match.captured(1).toLower();
        if (name == QLatin1String("http") || name == QLatin1String("https")) {
            // No backslash: QUrl reads `https://a.example\@b.example/` as user info `a.example\` on host b.example.
            if (text.contains(u'\\') || !crownProviderHasHost(QStringView(text).mid(name.size() + 1))) return {};
            // And the URL as QUrl reads it (TolerantMode, as ProviderPages::Open opens it): valid, a host, no user info.
            const QUrl url(text);
            if (!url.isValid() || url.host().isEmpty() || !url.userInfo().isEmpty()) return {};
            const QString urlScheme = url.scheme().toLower();
            if (urlScheme != QLatin1String("http") && urlScheme != QLatin1String("https")) return {};
            return text;
        }
        // Telegram as tg://<command>…, never a bare scheme.
        if (name == QLatin1String("tg")) return allowTg && text.size() > 5 && QStringView(text).mid(2, 3) == u"://" ? text : QString();
        return {};
    }

}
