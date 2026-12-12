#include "src/crown/subscriptions/NoticeBoard.h"

#include <algorithm>

#include <QDateTime>
#include <QJsonObject>
#include <QSet>
#include <QTimer>

#include "include/database/DatabaseManager.h"
#include "include/database/GroupsRepo.h"
#include "include/database/ProfilesRepo.h"
#include "include/database/entities/Group.h"
#include "include/database/entities/Profile.h"
#include "include/engine/EngineEvents.h"
#include "src/crown/CrownSettings.h"
#include "src/crown/managed/ManagedProfiles.h"
#include "src/crown/subscriptions/AnnounceLinks.h"
#include "src/crown/subscriptions/ProviderLinks.h"

namespace {

    // The days left change at midnight and the end passes at any minute: read again this often anyway.
    constexpr int crownNoticeClockMs = 60 * 1000;

    Crown::Subscriptions::Notices::Facts crownNoticeFacts(const Configs::Group &group) {
        using namespace Crown::Subscriptions;
        Notices::Facts facts;
        facts.groupId = group.id;
        facts.name = group.name;
        const auto &info = group.sub_info;
        if (info.valid) {
            facts.expire = info.expire;
            facts.hasQuota = info.has_quota;
            facts.total = info.total;
            facts.used = info.used();
            facts.announce = AnnounceLinks::Clean(info.announce.left(Notices::kMaxMessageChars));
            // Only pages the provider's buttons may open.
            facts.webUrl = ProviderLinks::Safe(info.web_url, false);
            facts.supportUrl = ProviderLinks::Safe(info.support_url, true);
            facts.deviceLimit = info.device_limit;
            facts.noServers = info.no_servers;
        }
        for (const auto &profile : Configs::dataManager->profilesRepo->GetProfileBatch(group.Profiles())) {
            if (profile == nullptr || profile->outbound == nullptr || profile->type == QLatin1String("autoselector")) continue;
            if (IsPlaceholderProfile(*profile)) facts.placeholders << AnnounceLinks::Clean(profile->outbound->name);
            else ++facts.usable;
        }
        return facts;
    }

}

namespace Crown::Subscriptions {

    bool IsPlaceholderProfile(const Configs::Profile &profile) {
        const auto &outbound = profile.outbound;
        if (outbound == nullptr || outbound->invalid || !outbound->HasServerEndpoint()) return false;
        // GetPort, not server_port: WireGuard keeps its port in the peer.
        bool known = false;
        const int port = outbound->GetPort().toInt(&known);
        return Notices::IsPlaceholder(outbound->GetAddress(), known ? port : 0, outbound->ServerPortOptional());
    }

    NoticeBoard *NoticeBoard::instance() {
        static auto *board = new NoticeBoard;
        return board;
    }

    NoticeBoard::NoticeBoard(QObject *parent) : QObject(parent), m_reloadTimer(new QTimer(this)), m_clock(new QTimer(this)) {
        m_reloadTimer->setSingleShot(true);
        m_reloadTimer->setInterval(300);
        connect(m_reloadTimer, &QTimer::timeout, this, &NoticeBoard::reload);
        m_clock->setInterval(crownNoticeClockMs);
        connect(m_clock, &QTimer::timeout, this, &NoticeBoard::scheduleReload);
        m_clock->start();

        auto *events = Engine::EngineEvents::instance();
        connect(events, &Engine::EngineEvents::profilesChanged, this, &NoticeBoard::scheduleReload);
        connect(events, &Engine::EngineEvents::profilesRemoved, this, &NoticeBoard::scheduleReload);
        connect(events, &Engine::EngineEvents::groupsChanged, this, &NoticeBoard::scheduleReload);
        connect(events, &Engine::EngineEvents::subscriptionFinished, this, &NoticeBoard::scheduleReload);
        connect(events, &Engine::EngineEvents::subscriptionGroupChanged, this, &NoticeBoard::scheduleReload);
        reload();
    }

    void NoticeBoard::scheduleReload() {
        m_reloadTimer->start();
    }

    void NoticeBoard::reload() {
        m_reloadTimer->stop();
        const qint64 now = QDateTime::currentSecsSinceEpoch();
        const auto &groupsRepo = Configs::dataManager->groupsRepo;
        const int service = Managed::ServiceGroupId();
        QList<Notices::Notice> all;
        QList<int> subscriptions;
        QSet<int> existing;
        for (const int gid : groupsRepo->GetGroupsTabOrder()) {
            if (gid == service) continue;
            const auto group = groupsRepo->GetGroup(gid);
            if (group == nullptr) continue;
            existing.insert(gid);
            if (group->archive || group->url.trimmed().isEmpty()) continue;
            subscriptions << gid;
            all << Notices::Of(crownNoticeFacts(*group), now);
        }

        // «Позже» lasts while an amber message does: after a renewal or a top-up, the next period's first threshold shows
        // again. A deleted subscription leaves nothing behind.
        auto *settings = CrownSettings::instance();
        const QJsonObject stored = settings->value(QString::fromLatin1(kStateKey)).toObject();
        QJsonObject kept;
        QHash<int, QString> later;
        QHash<int, QString> hidden;
        for (auto it = stored.constBegin(); it != stored.constEnd(); ++it) {
            bool ok = false;
            const int gid = it.key().toInt(&ok);
            if (!ok || !existing.contains(gid)) continue;
            QJsonObject entry = it.value().toObject();
            if (!subscriptions.contains(gid)) {
                // An archived subscription keeps its choices for when it comes back.
                kept.insert(it.key(), entry);
                continue;
            }
            const bool amber = std::any_of(all.cbegin(), all.cend(), [gid](const Notices::Notice &notice) {
                return notice.groupId() == gid && notice.level == Notices::Level::Warning;
            });
            if (!amber) entry.remove(QStringLiteral("later"));
            if (entry.isEmpty()) continue;
            kept.insert(it.key(), entry);
            if (const auto token = entry.value(QStringLiteral("later")).toString(); !token.isEmpty()) later.insert(gid, token);
            if (const auto token = entry.value(QStringLiteral("hidden")).toString(); !token.isEmpty()) hidden.insert(gid, token);
        }
        if (kept != stored) settings->setValue(QString::fromLatin1(kStateKey), kept.isEmpty() ? QJsonValue() : QJsonValue(kept));

        const auto home = Notices::Pick(all, later, hidden);
        QStringList parts;
        const auto add = [&parts](const Notices::Notice &notice) {
            const auto &f = notice.facts;
            parts << QString::number(notice.groupId()) << QString::number(static_cast<int>(notice.reason)) << QString::number(static_cast<int>(notice.level))
                  << notice.message << QString::number(notice.daysLeft) << f.name << QString::number(f.expire) << QString::number(f.total)
                  << QString::number(f.used) << f.announce << f.webUrl << f.supportUrl;
        };
        for (const auto &notice : all) add(notice);
        parts << QStringLiteral("home");
        if (home) add(*home);
        const QString signature = parts.join(QChar(0x1F));
        m_all = all;
        m_home = home;
        if (signature == m_signature) return;
        m_signature = signature;
        emit changed();
    }

    std::optional<Notices::Notice> NoticeBoard::mainOf(int groupId) const {
        for (const auto &notice : m_all) {
            if (notice.groupId() == groupId && notice.level != Notices::Level::News) return notice;
        }
        return std::nullopt;
    }

    std::optional<Notices::Notice> NoticeBoard::announcementOf(int groupId) const {
        for (const auto &notice : m_all) {
            if (notice.groupId() == groupId && notice.reason == Notices::Reason::Announce) return notice;
        }
        for (const auto &notice : m_all) {
            if (notice.groupId() != groupId || notice.facts.announce.isEmpty()) continue;
            Notices::Notice whole = notice;
            whole.reason = Notices::Reason::Announce;
            whole.level = Notices::Level::News;
            whole.message = notice.facts.announce;
            whole.daysLeft = 0;
            return whole;
        }
        return std::nullopt;
    }

    void NoticeBoard::putOff(const Notices::Notice &notice) {
        store(notice.groupId(), QStringLiteral("later"), notice.token());
    }

    void NoticeBoard::hide(const Notices::Notice &notice) {
        store(notice.groupId(), QStringLiteral("hidden"), notice.token());
    }

    void NoticeBoard::store(int groupId, const QString &field, const QString &token) {
        auto *settings = CrownSettings::instance();
        QJsonObject stored = settings->value(QString::fromLatin1(kStateKey)).toObject();
        QJsonObject entry = stored.value(QString::number(groupId)).toObject();
        entry.insert(field, token);
        stored.insert(QString::number(groupId), entry);
        settings->setValue(QString::fromLatin1(kStateKey), stored);
        reload();
    }

}
