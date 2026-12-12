#pragma once

#include <QString>

namespace Configs {
    struct SubUserInfo;
}

// What the simple interface says about a subscription from what its provider sends (Group::sub_info: the
// Subscription-UserInfo, Announce and profile-update-interval headers): the card on «Серверы» and the summary after the
// first subscription (#43). No Qt Widgets; the texts are translated in the context "Crown::Subscriptions".
namespace Crown::Subscriptions::Texts {

    // A traffic amount: «86 ГБ», «1,5 ГБ», «512 МБ» (binary units, as the panels count them).
    QString Size(qint64 bytes);

    // A day such as «15 января 2027» in the interface's language.
    QString Day(qint64 epochSeconds);

    // Whole days from `now` until `expire`, a part of a day counting as one; 0 once it passed.
    int DaysLeft(qint64 expire, qint64 now);

    // «Осталось 86 ГБ из 120 ГБ», «Трафик без ограничений» when the total is 0, empty when the provider sends no traffic.
    QString Traffic(const Configs::SubUserInfo &info);

    // «Осталось 86 ГБ» / «Без ограничений» for the summary; empty when the provider sends no traffic.
    QString TrafficShort(const Configs::SubUserInfo &info);

    // «Действует до 15 января 2027, осталось 34 дн.», «Закончилась 2 декабря 2026», empty without an expiry date.
    QString Term(const Configs::SubUserInfo &info, qint64 now);

    // The traffic left as a share of the total, 0..1; negative when there is no meter to show (no total).
    double LeftShare(const Configs::SubUserInfo &info);

    // The provider's announcement as one line (the card shows only this; the whole of it is #44); empty without one.
    QString AnnounceLine(const Configs::SubUserInfo &info);

    // How often a subscription updates itself: «ежедневно», «каждые 12 ч», «каждые 30 мин». seconds > 0.
    QString UpdateEvery(qint64 seconds);

}
