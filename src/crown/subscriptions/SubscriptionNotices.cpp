#include "src/crown/subscriptions/SubscriptionNotices.h"

#include <algorithm>

#include <QDateTime>
#include <QSet>

namespace {

    constexpr qint64 crownNoticesDaySeconds = 24 * 60 * 60;

    // The eight groups of an IPv6 address; false when it is none.
    bool crownNoticesExpandV6(const QString &address, QList<int> *out) {
        const auto parts = address.split(QStringLiteral("::"));
        if (parts.size() > 2) return false;
        const auto groups = [](const QString &text, QList<int> *into) {
            if (text.isEmpty()) return true;
            for (const auto &group : text.split(QLatin1Char(':'))) {
                if (group.isEmpty() || group.size() > 4) return false;
                bool ok = false;
                const int value = group.toInt(&ok, 16);
                if (!ok) return false;
                *into << value;
            }
            return true;
        };
        QList<int> head;
        if (!groups(parts[0], &head)) return false;
        if (parts.size() == 1) {
            if (head.size() != 8) return false;
            *out = head;
            return true;
        }
        QList<int> tail;
        if (!groups(parts[1], &tail)) return false;
        const qsizetype missing = 8 - head.size() - tail.size();
        if (missing < 1) return false;
        *out = head;
        for (qsizetype i = 0; i < missing; ++i) *out << 0;
        *out << tail;
        return true;
    }

    bool crownNoticesUnspecifiedOrLoopback(const QString &address) {
        const auto v4 = address.split(QLatin1Char('.'));
        if (v4.size() == 4) {
            bool digits = true;
            for (const auto &part : v4) {
                if (part.isEmpty() || part.size() > 3) digits = false;
                for (const QChar c : part) {
                    if (c < QLatin1Char('0') || c > QLatin1Char('9')) digits = false;
                }
            }
            if (digits) {
                QList<int> bytes;
                for (const auto &part : v4) bytes << part.toInt();
                for (const int byte : bytes) {
                    if (byte > 255) return false;
                }
                return bytes[0] == 127 || (bytes[0] == 0 && bytes[1] == 0 && bytes[2] == 0 && bytes[3] == 0);
            }
        }
        if (!address.contains(QLatin1Char(':'))) return false;
        // IPv6: "::", "::1" and their long forms; anything else is a real address.
        QList<int> groups;
        if (!crownNoticesExpandV6(address, &groups)) return false;
        for (qsizetype i = 0; i + 1 < groups.size(); ++i) {
            if (groups[i] != 0) return false;
        }
        return groups.last() == 0 || groups.last() == 1;
    }

    // The provider's placeholders as one quote: trimmed, without empty ones or repeats.
    // A provider may send thousands of them: a set for the repeats, and a bounded quote.
    QString crownNoticesPlaceholderText(const QStringList &names) {
        using namespace Crown::Subscriptions::Notices;
        QStringList out;
        QSet<QString> seen;
        for (const auto &name : names) {
            if (out.size() == kMaxPlaceholderLines) break;
            const auto trimmed = name.trimmed();
            if (trimmed.isEmpty() || seen.contains(trimmed)) continue;
            seen.insert(trimmed);
            out << trimmed;
        }
        return out.join(QLatin1Char('\n')).left(kMaxMessageChars);
    }

}

namespace Crown::Subscriptions::Notices {

    Expiry ExpiryOf(qint64 expire, qint64 now) {
        if (expire <= 0) return Expiry::None;
        if (expire <= now) return Expiry::Expired;
        if (expire - now <= kExpiryWarningDays * crownNoticesDaySeconds) return Expiry::Soon;
        return Expiry::Ok;
    }

    qint64 RemainingOf(qint64 total, qint64 used) {
        if (used <= 0) return total;
        return used >= total ? 0 : total - used;
    }

    Traffic TrafficOf(bool hasQuota, qint64 total, qint64 used) {
        if (!hasQuota) return Traffic::None;
        if (total <= 0) return Traffic::Unlimited;
        const qint64 remaining = RemainingOf(total, used);
        if (remaining == 0) return Traffic::Exhausted;
        // remaining / total < 10 % without overflowing on huge quotas.
        const bool lowShare = static_cast<double>(remaining) * 100.0 < static_cast<double>(total) * kLowTrafficPercent;
        if (remaining < kLowTrafficBytes || lowShare) return Traffic::Low;
        return Traffic::Ok;
    }

    int CalendarDaysLeft(qint64 expire, qint64 now, const QTimeZone &zone) {
        if (expire <= now) return 0;
        const QDate today = QDateTime::fromSecsSinceEpoch(now, zone).date();
        const QDate end = QDateTime::fromSecsSinceEpoch(expire, zone).date();
        return static_cast<int>(std::max<qint64>(today.daysTo(end), 0));
    }

    bool IsPlaceholder(const QString &host, int port, bool portOptional) {
        QString address = host.trimmed().toLower();
        if (address.startsWith(QLatin1Char('['))) address.remove(0, 1);
        if (address.endsWith(QLatin1Char(']'))) address.chop(1);
        if (address.isEmpty()) return false;
        if (address == QLatin1String("localhost") || address.endsWith(QLatin1String(".localhost"))) return true;
        if (crownNoticesUnspecifiedOrLoopback(address)) return true;
        return !portOptional && port >= 0 && port <= 1;
    }

    QString Notice::token() const {
        switch (reason) {
            case Reason::Expiring: return QStringLiteral("expiring:%1").arg(daysLeft <= 0 ? 0 : daysLeft == 1 ? 1 : kExpiryWarningDays);
            case Reason::Refused: return QStringLiteral("refused:") + Hash(message);
            case Reason::Placeholders: return QStringLiteral("placeholders:") + Hash(message);
            case Reason::Announce: return QStringLiteral("announce:") + Hash(message);
            case Reason::Expired: return QStringLiteral("expired");
            case Reason::Exhausted: return QStringLiteral("exhausted");
            case Reason::DeviceLimit: return QStringLiteral("device_limit");
            case Reason::LowTraffic: return QStringLiteral("low_traffic");
        }
        return {};
    }

    bool Notice::renews() const {
        return reason == Reason::Expired || reason == Reason::Exhausted || reason == Reason::Expiring || reason == Reason::LowTraffic;
    }

    QList<Notice> Of(const Facts &facts, qint64 now, const QTimeZone &zone) {
        const auto expiry = ExpiryOf(facts.expire, now);
        const auto traffic = TrafficOf(facts.hasQuota, facts.total, facts.used);
        const QString announce = facts.announce.trimmed();
        const QString placeholders = crownNoticesPlaceholderText(facts.placeholders);
        // What the provider said about it: its placeholders; for the device limit also its announcement, which then most
        // likely explains the refusal (an end or used traffic is no news an announcement would be about).
        const QString said = placeholders.isEmpty() ? announce : placeholders;
        const bool noServers = facts.usable == 0;
        const auto make = [&facts](Reason reason, Level level, const QString &message = {}, int daysLeft = 0) {
            Notice notice;
            notice.facts = facts;
            notice.reason = reason;
            notice.level = level;
            notice.message = message;
            notice.daysLeft = daysLeft;
            return notice;
        };
        std::optional<Notice> main;
        if (expiry == Expiry::Expired) {
            main = make(Reason::Expired, Level::Blocked, placeholders);
        } else if (traffic == Traffic::Exhausted) {
            main = make(Reason::Exhausted, Level::Blocked, placeholders);
        } else if (facts.deviceLimit) {
            main = make(Reason::DeviceLimit, noServers ? Level::Blocked : Level::Warning, said);
        } else if (noServers && !placeholders.isEmpty()) {
            main = make(Reason::Placeholders, Level::Blocked, placeholders);
        } else if (facts.noServers && !announce.isEmpty()) {
            main = make(Reason::Refused, noServers ? Level::Blocked : Level::Warning, announce);
        } else if (expiry == Expiry::Soon) {
            main = make(Reason::Expiring, Level::Warning, {}, CalendarDaysLeft(facts.expire, now, zone));
        } else if (traffic == Traffic::Low) {
            main = make(Reason::LowTraffic, Level::Warning);
        }
        QList<Notice> out;
        if (main) out << *main;
        if (!announce.isEmpty() && (!main || main->message != announce)) out << make(Reason::Announce, Level::News, announce);
        return out;
    }

    std::optional<Notice> BlockedOf(const Facts &facts, qint64 now, const QTimeZone &zone) {
        for (const auto &notice : Of(facts, now, zone)) {
            if (notice.level == Level::Blocked) return notice;
        }
        return std::nullopt;
    }

    std::optional<Notice> Pick(const QList<Notice> &notices, const QHash<int, QString> &later, const QHash<int, QString> &hidden) {
        for (const auto &notice : notices) {
            if (notice.level == Level::Blocked) return notice;
        }
        for (const auto &notice : notices) {
            if (notice.level == Level::Warning && later.value(notice.groupId()) != notice.token()) return notice;
        }
        for (const auto &notice : notices) {
            if (notice.level == Level::News && hidden.value(notice.groupId()) != notice.token()) return notice;
        }
        return std::nullopt;
    }

    QString Hash(const QString &text) {
        quint64 h = 1125899906842597ULL;
        for (const QChar c : text.trimmed()) h = 31 * h + c.unicode();
        return QString::number(h, 16);
    }

}
