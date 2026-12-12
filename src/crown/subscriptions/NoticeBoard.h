#pragma once

#include <optional>

#include <QHash>
#include <QList>
#include <QObject>

#include "src/crown/subscriptions/SubscriptionNotices.h"

class QTimer;

namespace Configs {
    class Profile;
}

namespace Crown::Subscriptions {

    // A subscription's server that is a «заглушка» (Notices::IsPlaceholder on its address): «Серверы», «Авто» and the
    // tray leave it out (#44). A profile without an endpoint of its own (a chain, a custom configuration) is none.
    bool IsPlaceholderProfile(const Configs::Profile &profile);

    // The subscription messages of the simple interface (#44), read again whenever a subscription or its servers change,
    // and every few minutes for the days left: what «Главная» shows (home()), what «Серверы» marks (of()). The user's
    // «Позже» and ✕ live in CrownSettings under kStateKey: {"<group id>": {"later": token, "hidden": token}}; «Позже» is
    // forgotten once the subscription has no amber message (renewed or topped up), both with the subscription. Main thread.
    class NoticeBoard : public QObject {
        Q_OBJECT

    public:
        static constexpr const char *kStateKey = "subscription_notices";

        static NoticeBoard *instance();

        // Every message of every subscription, in the user's order of the subscriptions.
        const QList<Notices::Notice> &all() const { return m_all; }
        // The one message «Главная» shows (Notices::Pick), none when there is nothing to say.
        std::optional<Notices::Notice> home() const { return m_home; }
        // The red or amber message of a subscription, none when it has neither.
        std::optional<Notices::Notice> mainOf(int groupId) const;
        // The whole announcement of a subscription, also when a red or amber message quotes it.
        std::optional<Notices::Notice> announcementOf(int groupId) const;

        // «Позже»: the amber message stays away until its next threshold.
        void putOff(const Notices::Notice &notice);
        // ✕ on the announcement: away until the provider sends another text.
        void hide(const Notices::Notice &notice);

        // Reads everything again now.
        void reload();

    signals:
        void changed();

    private:
        explicit NoticeBoard(QObject *parent = nullptr);
        void scheduleReload();
        void store(int groupId, const QString &field, const QString &token);

        QList<Notices::Notice> m_all;
        std::optional<Notices::Notice> m_home;
        QTimer *m_reloadTimer;
        QTimer *m_clock;
        // What the last read gave, so a read that changed nothing does not redraw the screens.
        QString m_signature;
    };

}
