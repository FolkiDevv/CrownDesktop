#include "src/crown/subscriptions/SubscriptionTexts.h"

#include <algorithm>

#include <QCoreApplication>
#include <QDateTime>
#include <QLocale>

#include "include/database/entities/Group.h"

namespace {

    // One decimal under 10 units («1,5»), none above («86»); never «2,0».
    QString crownSubNumber(double value) {
        const QLocale locale;
        if (value >= 10) return locale.toString(qRound64(value));
        const double rounded = qRound64(value * 10) / 10.0;
        if (rounded == static_cast<double>(static_cast<qint64>(rounded))) return locale.toString(static_cast<qint64>(rounded));
        return locale.toString(rounded, 'f', 1);
    }

}

namespace Crown::Subscriptions::Texts {

    QString Size(qint64 bytes) {
        constexpr double kib = 1024.0;
        const double value = static_cast<double>(std::max<qint64>(bytes, 0));
        if (value >= kib * kib * kib * kib) return QCoreApplication::translate("Crown::Subscriptions", "%1 TB").arg(crownSubNumber(value / (kib * kib * kib * kib)));
        if (value >= kib * kib * kib) return QCoreApplication::translate("Crown::Subscriptions", "%1 GB").arg(crownSubNumber(value / (kib * kib * kib)));
        if (value >= kib * kib) return QCoreApplication::translate("Crown::Subscriptions", "%1 MB").arg(crownSubNumber(value / (kib * kib)));
        return QCoreApplication::translate("Crown::Subscriptions", "%1 KB").arg(crownSubNumber(value / kib));
    }

    QString Day(qint64 epochSeconds) {
        return QLocale().toString(QDateTime::fromSecsSinceEpoch(epochSeconds).date(), QStringLiteral("d MMMM yyyy"));
    }

    int DaysLeft(qint64 expire, qint64 now) {
        if (expire <= now) return 0;
        return static_cast<int>((expire - now + 86399) / 86400);
    }

    QString Traffic(const Configs::SubUserInfo &info) {
        if (!info.valid || !info.has_quota) return {};
        if (info.total <= 0) return QCoreApplication::translate("Crown::Subscriptions", "Unlimited traffic");
        return QCoreApplication::translate("Crown::Subscriptions", "%1 left of %2").arg(Size(info.remaining()), Size(info.total));
    }

    QString TrafficShort(const Configs::SubUserInfo &info) {
        if (!info.valid || !info.has_quota) return {};
        if (info.total <= 0) return QCoreApplication::translate("Crown::Subscriptions", "Unlimited");
        return QCoreApplication::translate("Crown::Subscriptions", "%1 left").arg(Size(info.remaining()));
    }

    QString Term(const Configs::SubUserInfo &info, qint64 now) {
        if (!info.valid || info.expire <= 0) return {};
        if (info.expire <= now) return QCoreApplication::translate("Crown::Subscriptions", "Ended on %1").arg(Day(info.expire));
        return QCoreApplication::translate("Crown::Subscriptions", "Valid until %1, %n day(s) left", nullptr, DaysLeft(info.expire, now)).arg(Day(info.expire));
    }

    double LeftShare(const Configs::SubUserInfo &info) {
        if (!info.valid || !info.has_quota || info.total <= 0) return -1;
        return std::clamp(static_cast<double>(info.remaining()) / static_cast<double>(info.total), 0.0, 1.0);
    }

    QString AnnounceLine(const Configs::SubUserInfo &info) {
        QString line = info.announce.simplified();
        // Bidi overrides and the like would make it read as something else.
        line.removeIf([](QChar c) { return c.category() == QChar::Other_Format || c.category() == QChar::Other_Control; });
        return line;
    }

    QString UpdateEvery(qint64 seconds) {
        if (seconds == 86400) return QCoreApplication::translate("Crown::Subscriptions", "daily");
        if (seconds >= 3600 && seconds % 3600 == 0) return QCoreApplication::translate("Crown::Subscriptions", "every %n h", nullptr, static_cast<int>(seconds / 3600));
        return QCoreApplication::translate("Crown::Subscriptions", "every %n min", nullptr, static_cast<int>(std::max<qint64>(seconds / 60, 1)));
    }

}
