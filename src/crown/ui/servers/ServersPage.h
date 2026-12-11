#pragma once

#include <QHash>
#include <QSet>

#include "src/crown/servers/ServerCatalog.h"
#include "src/crown/ui/pages/Page.h"

class QLabel;
class QVBoxLayout;
class QTimer;

namespace Crown::Subscriptions::Notices {
    struct Notice;
}

namespace Crown::Servers {
    struct Choice;
    class WarmPings;
}

namespace Crown::Ui {

    class IconButton;
    class ServerListGroup;
    class ServerSectionHeader;
    class ServerRow;
    class SubscriptionCard;

    // «Серверы» (#40): «Авто» on top; each subscription's card with its servers by country (a country opens to its
    // servers); «Мои серверы»; «Для белых списков». No protocol, address or port anywhere. A click chooses at once
    // (Servers::ServerChoice); the warm pings run while the section is on screen (Servers::WarmPings).
    class ServersPage : public Page {
        Q_OBJECT

    public:
        explicit ServersPage(QWidget *parent = nullptr);

    protected:
        void showEvent(QShowEvent *event) override;
        void hideEvent(QHideEvent *event) override;
        bool eventFilter(QObject *watched, QEvent *event) override;

    private:
        struct CountryRowRef {
            int groupId = -1;
            QString code;
            ServerRow *row = nullptr;
            IconButton *expand = nullptr;
            ServerListGroup *group = nullptr;
            QList<int> members;
            QList<ServerRow *> children;
        };

        // On screen: shown, in a window that is visible and not minimized.
        void updateVisibility();
        void reload();
        void scheduleReload();
        void rebuild();
        void buildAuto(QWidget *host, QVBoxLayout *layout);
        void buildSubscription(const Servers::SubscriptionSection &section, QWidget *host, QVBoxLayout *layout);
        void buildMine(QWidget *host, QVBoxLayout *layout);
        void buildWhitelist(QWidget *host, QVBoxLayout *layout);
        ServerRow *makeServerRow(const Servers::ServerEntry &server, QWidget *parent, bool badge);
        // #44: the part of a subscription card its red or amber message adds.
        QWidget *noticePart(const Subscriptions::Notices::Notice &notice);
        void toggleCountry(const QString &key);
        void openCountry(const QString &key, CountryRowRef &ref);

        void choose(const Servers::Choice &choice);
        void updateSelection();
        void updateAutoRow();
        void updatePings();
        void updateStatus();
        void checkShownRows();

        void serverMenu(int profileId, QWidget *anchor);
        void subscriptionMenu(int groupId, QWidget *anchor);
        void updateSubscription(int groupId);
        void renameServer(int profileId);
        void shareServer(int profileId);
        void deleteServer(int profileId);
        void renameSubscription(int groupId);
        void deleteSubscription(int groupId);
        void subscriptionParameters(int groupId);
        void connectTo(int profileId);

        int shownLatency(const Servers::ServerEntry &server) const;

        Servers::ServerCatalog::Snapshot m_snapshot;
        Servers::WarmPings *m_warm;
        // Live results of the running check, over the snapshot's until the next reload.
        QHash<int, int> m_live;
        QSet<QString> m_expanded;
        QSet<int> m_updating;

        QWidget *m_content = nullptr;
        QLabel *m_status;
        ServerRow *m_autoRow = nullptr;
        QHash<int, ServerRow *> m_serverRows;
        QHash<QString, CountryRowRef> m_countryRows;
        // Each subscription card's «Обновить» of the current rows.
        QHash<int, IconButton *> m_refreshButtons;
        // Each subscription's heading, for «Обновлено …».
        QHash<int, ServerSectionHeader *> m_subscriptionHeaders;
        // Each subscription's card, for the traffic, the term and the announcement.
        QHash<int, SubscriptionCard *> m_subscriptionCards;
        // What the current rows show (crownServersLayout): a reload with the same one keeps them.
        QString m_layout;

        QTimer *m_reloadTimer;
        QTimer *m_shownTimer;
        bool m_dirty = true;
        bool m_watchingWindow = false;
    };

}
