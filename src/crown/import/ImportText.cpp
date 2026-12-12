#include "src/crown/import/ImportText.h"

#include <algorithm>

#include <QCryptographicHash>
#include <QRegularExpression>
#include <QUrl>

namespace {

    bool crownTextHasBreak(const QString &text) {
        return text.contains(QLatin1Char('\n')) || text.contains(QLatin1Char('\r'));
    }

    bool crownTextHasSpace(const QString &text) {
        return std::any_of(text.cbegin(), text.cend(), [](QChar c) { return c.isSpace(); });
    }

    // The part of `text` before the first of `stops`.
    QString crownTextBefore(const QString &text, const QString &stops) {
        for (qsizetype i = 0; i < text.size(); i++) {
            if (stops.contains(text.at(i))) return text.left(i);
        }
        return text;
    }

}

namespace Crown::Import::Text {

    Kind KindOf(const QString &text) {
        const QString content = text.trimmed();
        if (content.isEmpty()) return Kind::Empty;
        const bool single = !crownTextHasBreak(content);
        if (single && IsHttpUrl(content)) return Kind::SubscriptionUrl;
        if (single && (content.startsWith(QLatin1String("clash://install-config"), Qt::CaseInsensitive) ||
                       content.startsWith(QLatin1String("throne://addsub"), Qt::CaseInsensitive))) {
            return Kind::SubscribeLink;
        }
        // The command is the host, as MainWindow::handle_deeplink_impl reads it: throne://route@add/… is "add", which the
        // classic interface imports without a question, so it is no route here.
        if (single && content.startsWith(QLatin1String("throne://"), Qt::CaseInsensitive)) {
            const QString command = QUrl(content).host();
            if (command == QLatin1String("route") || command == QLatin1String("remoteroute")) return Kind::RouteLink;
        }
        return Kind::Content;
    }

    bool IsHttpUrl(const QString &text) {
        qsizetype scheme = 0;
        if (text.startsWith(QLatin1String("https://"), Qt::CaseInsensitive)) scheme = 8;
        else if (text.startsWith(QLatin1String("http://"), Qt::CaseInsensitive)) scheme = 7;
        else return false;
        if (crownTextHasSpace(text)) return false;
        QString host = crownTextBefore(text.mid(scheme), QStringLiteral("/?#"));
        host = host.mid(host.lastIndexOf(QLatin1Char('@')) + 1);
        return !host.isEmpty() && host.front() != QLatin1Char(':');
    }

    QString HostOf(const QString &url) {
        const qsizetype schemeEnd = url.indexOf(QLatin1String("://"));
        QString host = crownTextBefore(schemeEnd < 0 ? url : url.mid(schemeEnd + 3), QStringLiteral("/?#"));
        host = host.mid(host.lastIndexOf(QLatin1Char('@')) + 1);
        // [IPv6]:port keeps its brackets; host:port loses the port.
        if (host.startsWith(QLatin1Char('['))) {
            const qsizetype close = host.indexOf(QLatin1Char(']'));
            return close < 0 ? host : host.left(close + 1);
        }
        return crownTextBefore(host, QStringLiteral(":"));
    }

    QStringList ImportUnits(const QStringList &payloads) {
        QStringList units;
        QStringList links;
        qsizetype linksAt = -1;
        for (const QString &raw : payloads) {
            const QString payload = raw.trimmed();
            if (payload.isEmpty()) continue;
            const bool shareLink = KindOf(payload) == Kind::Content && !crownTextHasSpace(payload) &&
                                   payload.contains(QLatin1String("://"));
            if (shareLink) {
                if (linksAt < 0) linksAt = units.size();
                links << payload;
            } else {
                units << payload;
            }
        }
        if (!links.isEmpty()) units.insert(linksAt, links.join(QLatin1Char('\n')));
        return units;
    }

    QString Normalize(const QString &link) {
        QString rest = link.trimmed();
        rest = rest.left(rest.indexOf(QLatin1Char('#')) < 0 ? rest.size() : rest.indexOf(QLatin1Char('#')));
        const qsizetype schemeEnd = rest.indexOf(QLatin1String("://"));
        if (schemeEnd <= 0) return rest;
        const QString scheme = rest.left(schemeEnd).toLower();
        rest = rest.mid(schemeEnd + 3);
        const qsizetype q = rest.indexOf(QLatin1Char('?'));
        const QString query = q < 0 ? QString() : rest.mid(q + 1);
        if (q >= 0) rest = rest.left(q);
        const QString authority = crownTextBefore(rest, QStringLiteral("/"));
        QString path = rest.mid(authority.size());
        const qsizetype at = authority.lastIndexOf(QLatin1Char('@'));
        const QString userInfo = at >= 0 ? authority.left(at + 1) : QString();
        QString host = authority.mid(at + 1).toLower();
        if ((scheme == QLatin1String("https") && host.endsWith(QLatin1String(":443"))) ||
            (scheme == QLatin1String("http") && host.endsWith(QLatin1String(":80")))) {
            host = host.left(host.lastIndexOf(QLatin1Char(':')));
        }
        while (path.endsWith(QLatin1Char('/'))) path.chop(1);
        QStringList params = query.split(QLatin1Char('&'), Qt::SkipEmptyParts);
        params.sort();
        const QString tail = params.isEmpty() ? QString() : QLatin1Char('?') + params.join(QLatin1Char('&'));
        return scheme + QLatin1String("://") + userInfo + host + path + tail;
    }

    QString Fingerprint(const QString &text) {
        static const QRegularExpression breaks(QStringLiteral("\r\n|\r|\n"));
        QStringList lines;
        for (const QString &line : text.trimmed().split(breaks)) {
            const QString normalized = Normalize(line);
            if (!normalized.isEmpty()) lines << normalized;
        }
        return QString::fromLatin1(QCryptographicHash::hash(lines.join(QLatin1Char('\n')).toUtf8(), QCryptographicHash::Sha256).toHex());
    }

    QString Digest(const QString &text) {
        return QString::fromLatin1(QCryptographicHash::hash(text.toUtf8(), QCryptographicHash::Sha256).toHex());
    }

}
