#include "src/crown/subscriptions/AnnounceLinks.h"

#include <QRegularExpression>

namespace {

    const QRegularExpression &crownAnnounceLinkPattern() {
        static const QRegularExpression pattern(
            QStringLiteral(R"((?:https?|tg)://[^\s<>"'«»]+|\bt\.me/[^\s<>"'«»]+|\bwww\.[^\s<>"'«»]+)"),
            QRegularExpression::CaseInsensitiveOption | QRegularExpression::UseUnicodePropertiesOption);
        return pattern;
    }

    // A zero-width space every so many characters of a run without spaces: a long link or key wraps in the label
    // instead of making it wider than its window. Never inside a surrogate pair or before a combining mark.
    QString crownAnnounceBreakable(QStringView text) {
        constexpr int kRun = 32;
        QString out;
        out.reserve(text.size() + text.size() / kRun);
        int run = 0;
        for (const QChar c : text) {
            if (c.isSpace()) {
                run = 0;
            } else if (run >= kRun && !c.isLowSurrogate() && !c.isMark()) {
                out += QChar(0x200B);
                run = 0;
            }
            if (!c.isSpace()) ++run;
            out += c;
        }
        return out;
    }

    QString crownAnnounceEscaped(QStringView text) {
        QString out = crownAnnounceBreakable(text).toHtmlEscaped();
        out.remove(QLatin1Char('\r'));
        out.replace(QLatin1Char('\n'), QStringLiteral("<br>"));
        return out;
    }

}

namespace Crown::Subscriptions::AnnounceLinks {

    QString Clean(const QString &text) {
        QString out = text;
        out.replace(QStringLiteral("\r\n"), QStringLiteral("\n"));
        out.replace(QLatin1Char('\r'), QLatin1Char('\n'));
        out.removeIf([](QChar c) {
            const char16_t u = c.unicode();
            if (u == u'\n' || u == u'\t') return false;
            if ((u >= 0x202A && u <= 0x202E) || (u >= 0x2066 && u <= 0x2069)) return true;
            // The implicit marks too: they move digits and punctuation in mixed text.
            if (u == 0x061C || u == 0x200E || u == 0x200F) return true;
            return c.category() == QChar::Other_Control;
        });
        return out.trimmed();
    }

    QString OneLine(const QString &text, qsizetype maxChars) {
        const QString line = Clean(text).section(QLatin1Char('\n'), 0, 0).simplified();
        return line.size() > maxChars ? line.left(maxChars - 1) + QChar(0x2026) : line;
    }

    QString TrimLink(const QString &found) {
        // One count up front, kept as the end moves back: the provider's text can be long.
        qsizetype parens = found.count(QLatin1Char('(')) - found.count(QLatin1Char(')'));
        qsizetype brackets = found.count(QLatin1Char('[')) - found.count(QLatin1Char(']'));
        qsizetype end = found.size();
        while (end > 0) {
            const QChar c = found.at(end - 1);
            bool trailing = false;
            if (c == QLatin1Char('.') || c == QLatin1Char(',') || c == QLatin1Char(';') || c == QLatin1Char(':') || c == QLatin1Char('!') ||
                c == QLatin1Char('?')) {
                trailing = true;
            } else if (c == QLatin1Char(')')) {
                // More closing than opening brackets up to here: this one closes the sentence's, not the link's.
                trailing = parens < 0;
                if (trailing) ++parens;
            } else if (c == QLatin1Char(']')) {
                trailing = brackets < 0;
                if (trailing) ++brackets;
            }
            if (!trailing) break;
            --end;
        }
        return found.left(end);
    }

    QString LinkUrl(const QString &link) {
        static const QRegularExpression scheme(QStringLiteral("^[A-Za-z][A-Za-z0-9+.-]*://"));
        return scheme.match(link).hasMatch() ? link : QStringLiteral("https://") + link;
    }

    QList<Link> Find(const QString &text) {
        QList<Link> out;
        for (auto it = crownAnnounceLinkPattern().globalMatch(text); it.hasNext();) {
            const auto match = it.next();
            const QString raw = TrimLink(match.captured(0));
            if (raw.isEmpty()) continue;
            out << Link{match.capturedStart(0), raw.size(), LinkUrl(raw)};
        }
        return out;
    }

    QString Html(const QString &text, const QString &linkColor) {
        static const QRegularExpression colour(QStringLiteral("^#[0-9A-Fa-f]{6}$"));
        const QString style = colour.match(linkColor).hasMatch() ? QStringLiteral(" style=\"color:%1\"").arg(linkColor) : QString();
        QString out;
        qsizetype at = 0;
        for (const auto &link : Find(text)) {
            out += crownAnnounceEscaped(QStringView(text).mid(at, link.start - at));
            out += QStringLiteral("<a href=\"%1\"%2>%3</a>")
                       .arg(link.url.toHtmlEscaped(), style, crownAnnounceEscaped(QStringView(text).mid(link.start, link.length)));
            at = link.start + link.length;
        }
        out += crownAnnounceEscaped(QStringView(text).mid(at));
        return QStringLiteral("<span style=\"white-space:pre-wrap\">") + out + QStringLiteral("</span>");
    }

}
