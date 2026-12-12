#include "src/crown/ui/servers/ProviderPages.h"

#include <QDateTime>
#include <QDesktopServices>
#include <QEvent>
#include <QUrl>
#include <QWidget>

#include "include/engine/services/GroupService.h"
#include "include/global/Logger.hpp"
#include "src/crown/subscriptions/ProviderLinks.h"

namespace {

    constexpr qint64 crownProviderRefreshGapMs = 60 * 1000;

    // When each subscription was last updated from here (epoch ms).
    QHash<int, qint64> &crownProviderRefreshed() {
        static QHash<int, qint64> refreshed;
        return refreshed;
    }

}

namespace Crown::Ui {

    ProviderPages *ProviderPages::Of(QWidget *inWindow) {
        QWidget *window = inWindow->window();
        if (auto *existing = window->findChild<ProviderPages *>(QString(), Qt::FindDirectChildrenOnly)) return existing;
        return new ProviderPages(window);
    }

    ProviderPages::ProviderPages(QWidget *window) : QObject(window), m_window(window) {
        m_window->installEventFilter(this);
    }

    bool ProviderPages::Open(QWidget *inWindow, int groupId, const QString &raw, bool allowTg) {
        const QString link = Subscriptions::ProviderLinks::Safe(raw, allowTg);
        if (link.isEmpty()) return false;
        const QUrl url(link);
        if (!url.isValid()) return false;
        auto *pages = Of(inWindow);
        pages->m_pending = groupId;
        pages->m_left = !pages->m_window->isActiveWindow();
        if (!QDesktopServices::openUrl(url)) {
            pages->m_pending = -1;
            return false;
        }
        return true;
    }

    void ProviderPages::RefreshSoon(int groupId) {
        auto &refreshed = crownProviderRefreshed();
        const qint64 now = QDateTime::currentMSecsSinceEpoch();
        const auto last = refreshed.constFind(groupId);
        if (last != refreshed.cend() && now - *last < crownProviderRefreshGapMs) return;
        // Quietly: the card shows «Обновлено только что», or the subscription's own message when it failed.
        const auto refusal = Engine::GroupService::Update(groupId, [groupId](const Subscription::UpdateOutcome &outcome) {
            if (!outcome.ok()) LOG_WARN(QStringLiteral("crown subscriptions: the update of %1 after the provider's page failed: %2").arg(groupId).arg(outcome.error));
        });
        if (refusal) {
            LOG_WARN(QStringLiteral("crown subscriptions: no update of %1 after the provider's page: %2").arg(groupId).arg(refusal->message));
            return;
        }
        refreshed.insert(groupId, now);
    }

    bool ProviderPages::eventFilter(QObject *watched, QEvent *event) {
        if (watched == m_window && m_pending >= 0) {
            if (event->type() == QEvent::WindowDeactivate) {
                m_left = true;
            } else if (event->type() == QEvent::WindowActivate && m_left) {
                const int groupId = m_pending;
                m_pending = -1;
                m_left = false;
                RefreshSoon(groupId);
            }
        }
        return QObject::eventFilter(watched, event);
    }

}
