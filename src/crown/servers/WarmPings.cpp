#include "src/crown/servers/WarmPings.h"

#include <QCoreApplication>
#include <QDateTime>
#include <QPointer>
#include <QTimer>
#include <QtDebug>

#include "include/database/entities/Profile.h"
#include "include/engine/EngineHost.h"
#include "include/engine/tests/TestRunner.h"

namespace Crown::Servers {

    WarmPings::WarmPings(std::function<ServerSections()> sections, QObject *parent)
        : QObject(parent), m_sections(std::move(sections)), m_hideTimer(new QTimer(this)), m_shownTimer(new QTimer(this)),
          m_tickTimer(new QTimer(this)) {
        m_hideTimer->setSingleShot(true);
        m_hideTimer->setInterval(kHideStopMs);
        connect(m_hideTimer, &QTimer::timeout, this, &WarmPings::stopOwn);
        m_shownTimer->setSingleShot(true);
        m_shownTimer->setInterval(kShownDelayMs);
        connect(m_shownTimer, &QTimer::timeout, this, &WarmPings::startRound);
        m_tickTimer->setInterval(kRefreshMs);
        connect(m_tickTimer, &QTimer::timeout, this, &WarmPings::tick);
    }

    void WarmPings::setVisible(bool visible) {
        if (visible == m_visible) return;
        m_visible = visible;
        if (visible) {
            m_hideTimer->stop();
            m_tickTimer->start();
            startRound();
            return;
        }
        m_tickTimer->stop();
        m_shownTimer->stop();
        // A glance elsewhere does not stop the round; hidden this long, it does.
        m_hideTimer->start();
    }

    void WarmPings::rowShown(int profileId) {
        if (!m_visible || m_shownAsked.contains(profileId)) return;
        m_shownAsked.insert(profileId);
        m_wanted << profileId;
        // Rows come into view a few at a time: one test for those of the moment.
        if (!m_shownTimer->isActive()) m_shownTimer->start();
    }

    bool WarmPings::testNow(int profileId) {
        if (m_session != Session::None) return false;
        return startSession(Session::User, {profileId});
    }

    void WarmPings::tick() {
        // Results grown older than LatencyFreshness::kMaxAgeSecs go; before they do, a new round measures them again.
        emit reloadWanted();
        // No round yet: the first one found the runner busy, so it is tried again.
        if (!m_recordValid || m_record.due(QDateTime::currentMSecsSinceEpoch(), kRefreshRoundMs)) startRound();
    }

    void WarmPings::startRound() {
        if (!m_visible) return;
        const auto sections = m_sections();
        const qint64 now = QDateTime::currentMSecsSinceEpoch();
        const bool fresh = !m_recordValid || m_record.due(now, kIntervalMs);
        QList<int> ids;
        if (fresh) {
            QSet<int> seen;
            for (const int id : m_wanted + RoundPlan::Round(sections)) {
                if (ids.size() >= RoundPlan::kLimit) break;
                if (!seen.contains(id)) {
                    seen.insert(id);
                    ids << id;
                }
            }
        } else {
            ids = RoundPlan::FollowUp(sections, m_record, m_record.at / 1000, m_wanted);
        }
        if (ids.isEmpty()) {
            m_wanted.clear();
            return;
        }
        if (m_session != Session::None) {
            // This section's session runs: what it does not cover is tested right after it.
            m_testAgain = true;
            return;
        }
        // Another session (the user's in the classic interface, an auto-selector's ranking) runs: this round is skipped and
        // nothing is recorded as tested.
        if (!startSession(Session::Round, ids)) return;

        QSet<int> all;
        for (const auto &server : sections.allServers()) all.insert(server.id);
        const QSet<int> picked(ids.cbegin(), ids.cend());
        qInfo().noquote() << QStringLiteral("crown servers: background %1 of %2 of %3 servers")
                                 .arg(fresh ? QStringLiteral("round") : QStringLiteral("follow-up"))
                                 .arg(ids.size())
                                 .arg(all.size());
        if (fresh) {
            m_record = RoundRecord{now, all, picked};
            m_recordValid = true;
            // Rows in view ask again after a new round, except those still waiting.
            m_shownAsked.intersect(QSet<int>(m_wanted.cbegin(), m_wanted.cend()));
        } else {
            m_record.known += all;
            m_record.left += picked;
        }
        m_wanted.removeIf([&picked](int id) { return picked.contains(id); });
        if (!m_wanted.isEmpty()) m_testAgain = true;
    }

    bool WarmPings::startSession(Session kind, const QList<int> &ids) {
        auto *tests = Engine::host()->tests();
        if (tests->isRunning()) return false;
        const quint64 gen = ++m_gen;
        m_session = kind;
        m_stopped = false;
        auto done = std::make_shared<std::atomic_bool>(false);
        m_sessionDone = done;
        m_sessionIds = ids;
        m_results.clear();
        m_testing = QSet<int>(ids.cbegin(), ids.cend());
        emit testingChanged();

        QPointer<WarmPings> self(this);
        // On the main thread, once per profile, never for an inconclusive result.
        auto onResult = [self, gen](const std::shared_ptr<Configs::Profile> &profile) {
            if (self == nullptr || profile == nullptr || gen != self->m_gen) return;
            self->m_results.insert(profile->id);
            if (self->m_testing.remove(profile->id)) emit self->testingChanged();
            emit self->resultArrived(profile->id, profile->latency);
        };
        // On a test thread after every result hook ran, or at once on a refusal.
        auto onFinished = [self, gen, done] {
            done->store(true);
            QMetaObject::invokeMethod(QCoreApplication::instance(), [self, gen] {
                if (self != nullptr) self->onFinished(gen);
            }, Qt::QueuedConnection);
        };
        // Unattended: a busy runner says nothing in a dialog. A result hook also keeps Throne from deleting the servers
        // that failed (a group's «remove unavailable»).
        if (!tests->runUrlTests(ids, onFinished, false, onResult)) {
            ++m_gen;
            m_session = Session::None;
            m_testing.clear();
            emit testingChanged();
            return false;
        }
        return true;
    }

    void WarmPings::onFinished(quint64 gen) {
        if (gen != m_gen || m_session == Session::None) return;
        const auto kind = m_session;
        m_session = Session::None;
        if (kind == Session::Round && m_recordValid) {
            // What the round still has to test: nothing after a whole session, else those without a result (stopped when
            // the section hid). The runner's own stop flag is not read here: by now another session may have reset it.
            if (!m_stopped) {
                for (const int id : std::as_const(m_sessionIds)) m_record.left.remove(id);
            } else {
                m_record.left -= m_results;
            }
        }
        m_sessionIds.clear();
        // Always: the session itself ended, so «Проверяем пинг…» goes even when every server has answered.
        m_testing.clear();
        emit testingChanged();
        emit reloadWanted();
        const bool again = m_testAgain && m_visible;
        m_testAgain = false;
        if (again) startRound();
    }

    void WarmPings::stopOwn() {
        m_testAgain = false;
        // Rows asked for but not tested yet are asked for again when they show.
        for (const int id : std::as_const(m_wanted)) m_shownAsked.remove(id);
        m_wanted.clear();
        m_shownTimer->stop();
        // Only this section's round: the user's own check («Проверить задержку») runs on.
        if (m_session == Session::Round && m_sessionDone != nullptr && !m_sessionDone->load()) {
            auto *tests = Engine::host()->tests();
            if (tests->isRunning()) {
                qInfo() << "crown servers: hidden, stopping the background check";
                m_stopped = true;
                tests->stop();
            }
        }
    }

}
