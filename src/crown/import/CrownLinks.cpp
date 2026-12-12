#include "src/crown/import/CrownLinks.h"

#include <QByteArray>
#include <QHash>
#include <QRegularExpression>
#include <QStringList>
#include <QUrl>

namespace {

    const QString crownLinksScheme = QStringLiteral("crown://");

    bool crownLinksIsHttp(const QString &text) {
        return text.startsWith(QLatin1String("https://"), Qt::CaseInsensitive) ||
               text.startsWith(QLatin1String("http://"), Qt::CaseInsensitive);
    }

    bool crownLinksHasBreak(const QString &text) {
        return text.contains(QLatin1Char('\n')) || text.contains(QLatin1Char('\r'));
    }

    // Percent-decoding as UTF-8: '+' stays a plus (a token may hold it), a malformed escape stays as it is. Escapes that
    // decode to invalid UTF-8 come out as U+FFFD: the name was malformed in the link itself.
    QString crownLinksDecode(const QString &text) {
        if (!text.contains(QLatin1Char('%'))) return text;
        const QByteArray in = text.toUtf8();
        QByteArray out;
        out.reserve(in.size());
        const auto hex = [](char c) -> int {
            if (c >= '0' && c <= '9') return c - '0';
            if (c >= 'a' && c <= 'f') return c - 'a' + 10;
            if (c >= 'A' && c <= 'F') return c - 'A' + 10;
            return -1;
        };
        for (qsizetype i = 0; i < in.size(); i++) {
            if (in[i] == '%' && i + 2 < in.size() && hex(in[i + 1]) >= 0 && hex(in[i + 2]) >= 0) {
                out.append(static_cast<char>(hex(in[i + 1]) << 4 | hex(in[i + 2])));
                i += 2;
            } else {
                out.append(in[i]);
            }
        }
        return QString::fromUtf8(out);
    }

    // Query parameters by lower-case name, values percent-decoded; the first of a repeated name wins.
    QHash<QString, QString> crownLinksParams(const QString &query) {
        QHash<QString, QString> params;
        for (const QString &pair : query.split(QLatin1Char('&'), Qt::SkipEmptyParts)) {
            const qsizetype eq = pair.indexOf(QLatin1Char('='));
            const QString name = (eq < 0 ? pair : pair.left(eq)).toLower();
            if (!params.contains(name)) params.insert(name, eq < 0 ? QString() : crownLinksDecode(pair.mid(eq + 1)));
        }
        return params;
    }

    // The url and name of a subscribe query. A raw http(s) URL (a panel inserts it as it is) keeps its own query and
    // escapes: it runs up to &name= or the end and is not decoded. An encoded URL is one parameter, decoded once.
    Crown::Import::Links::Subscribe crownLinksFromQuery(const QString &query) {
        static const QRegularExpression rawUrl(QStringLiteral("(?:^|&)url=(https?://)"), QRegularExpression::CaseInsensitiveOption);
        if (const auto raw = rawUrl.match(query); raw.hasMatch()) {
            const qsizetype start = raw.capturedStart(1);
            qsizetype end = query.indexOf(QLatin1String("&name="), start, Qt::CaseInsensitive);
            if (end < 0) end = query.size();
            QString rest = query;
            rest.remove(raw.capturedStart(0), end - raw.capturedStart(0));
            return {query.mid(start, end - start), crownLinksParams(rest).value(QStringLiteral("name"))};
        }
        const auto params = crownLinksParams(query);
        return {params.value(QStringLiteral("url")), params.value(QStringLiteral("name"))};
    }

    // The throne:// form of a subscription: base64 of "URL#name", as Throne's own throne://addsub links carry it.
    QString crownLinksAddSub(const QString &url, const QString &name) {
        QString data = url.trimmed();
        // The name goes percent-encoded: the reader decodes it once, so a decoded "%25" stays "%".
        if (const QString n = name.trimmed(); !n.isEmpty()) data += QLatin1Char('#') + QString::fromLatin1(QUrl::toPercentEncoding(n));
        return QStringLiteral("throne://addsub/") + QString::fromLatin1(data.toUtf8().toBase64());
    }

    // One line: a leading crown:// link rewritten, anything else returned unchanged.
    QString crownLinksLine(const QString &text) {
        const QString content = text.trimmed();
        if (!content.startsWith(crownLinksScheme, Qt::CaseInsensitive)) return text;
        const QString rest = content.mid(crownLinksScheme.size());
        qsizetype commandEnd = 0;
        while (commandEnd < rest.size() && rest.at(commandEnd) != QLatin1Char('/') && rest.at(commandEnd) != QLatin1Char('?') &&
               rest.at(commandEnd) != QLatin1Char('#')) {
            commandEnd++;
        }
        const QString command = rest.left(commandEnd).toLower();
        const QString tail = rest.mid(commandEnd);
        if (command != QLatin1String("addsub") && command != QLatin1String("install-config")) return QStringLiteral("throne://") + rest;

        const bool slash = tail.startsWith(QLatin1Char('/'));
        const QString path = slash ? tail.mid(1) : tail;
        if (slash && crownLinksIsHttp(path)) {
            const qsizetype hash = path.indexOf(QLatin1Char('#'));
            if (hash < 0) return crownLinksAddSub(path, {});
            return crownLinksAddSub(path.left(hash), crownLinksDecode(path.mid(hash + 1)));
        }
        // A path that is not a URL is the base64 payload of throne://addsub.
        if (slash && !path.isEmpty() && !path.startsWith(QLatin1Char('?'))) return QStringLiteral("throne://addsub") + tail;

        QString query = path.startsWith(QLatin1Char('?')) ? path.mid(1) : path;
        query = query.left(query.indexOf(QLatin1Char('#')) < 0 ? query.size() : query.indexOf(QLatin1Char('#')));
        const auto subscribe = crownLinksFromQuery(query);
        return crownLinksAddSub(subscribe.url, subscribe.name);
    }

}

namespace Crown::Import::Links {

    QString ToThrone(const QString &text) {
        if (!text.contains(crownLinksScheme, Qt::CaseInsensitive)) return text;
        if (!crownLinksHasBreak(text)) return crownLinksLine(text);
        static const QRegularExpression breaks(QStringLiteral("\r\n|\r|\n"));
        QStringList lines = text.split(breaks);
        bool changed = false;
        for (QString &line : lines) {
            QString rewritten = crownLinksLine(line);
            if (rewritten != line) {
                line = std::move(rewritten);
                changed = true;
            }
        }
        return changed ? lines.join(QLatin1Char('\n')) : text;
    }

    std::optional<QString> ViewLink(const QString &link) {
        if (crownLinksHasBreak(link)) return std::nullopt;
        return ToThrone(link).trimmed();
    }

    std::optional<Subscribe> SubscribeLink(const QString &link) {
        const QString content = ToThrone(link.trimmed()).trimmed();
        if (content.isEmpty() || crownLinksHasBreak(content)) return std::nullopt;

        static const QString addsub = QStringLiteral("throne://addsub/");
        if (content.startsWith(addsub, Qt::CaseInsensitive)) {
            QString payload = content.mid(addsub.size());
            payload = payload.left(payload.indexOf(QLatin1Char('#')) < 0 ? payload.size() : payload.indexOf(QLatin1Char('#')));
            payload = crownLinksDecode(payload);
            const QByteArray bytes = payload.toLatin1();
            auto decoded = QByteArray::fromBase64Encoding(bytes, QByteArray::AbortOnBase64DecodingErrors);
            if (!decoded) decoded = QByteArray::fromBase64Encoding(bytes, QByteArray::Base64UrlEncoding | QByteArray::AbortOnBase64DecodingErrors);
            if (!decoded || decoded.decoded.isEmpty()) return std::nullopt;
            const QString data = QString::fromUtf8(decoded.decoded);
            const qsizetype hash = data.indexOf(QLatin1Char('#'));
            if (hash < 0) return Subscribe{data.trimmed(), {}};
            return Subscribe{data.left(hash).trimmed(), crownLinksDecode(data.mid(hash + 1)).trimmed()};
        }

        static const QString installConfig = QStringLiteral("clash://install-config");
        if (content.startsWith(installConfig, Qt::CaseInsensitive)) {
            QString query = content.mid(installConfig.size());
            if (query.startsWith(QLatin1Char('/'))) query = query.mid(1);
            if (!query.startsWith(QLatin1Char('?'))) return std::nullopt;
            query = query.mid(1);
            query = query.left(query.indexOf(QLatin1Char('#')) < 0 ? query.size() : query.indexOf(QLatin1Char('#')));
            auto subscribe = crownLinksFromQuery(query);
            subscribe.url = subscribe.url.trimmed();
            subscribe.name = subscribe.name.trimmed();
            return subscribe;
        }
        return std::nullopt;
    }

}
