#pragma once

#include <QString>

#include "src/crown/subscriptions/SubscriptionNotices.h"

// The words of a subscription message (#44), as Crown for Android's NoticeTexts.kt: the same on «Главная» and on the
// card of «Серверы». No Qt Widgets; translated in the context "Crown::Subscriptions".
namespace Crown::Subscriptions {

    struct NoticeTexts {
        QString title;
        QString body;
        // The provider's own words set apart from ours (the placeholders' names, the announcement a red or amber message
        // quotes); empty when none, and for the announcement itself, whose words are the body.
        QString quote;
        // The button to the provider's page: «Продлить», «Пополнить», «Личный кабинет» or «Поддержка»; empty with no page.
        QString providerLabel;
        // The page it opens (Facts::webUrl or supportUrl), empty when the provider gave none.
        QString providerUrl;
        // The page is Telegram or another support link (ProviderLinks::Safe with allowTg).
        bool providerIsSupport = false;

        static NoticeTexts Of(const Notices::Notice &notice);
    };

    namespace NoticeWords {
        QString Later();
        QString CheckAgain();
        QString More();
        QString HideMessage();
        QString GotIt();
        QString Account();
        QString Support();
        // «Сообщение от %1»: the title of the whole announcement.
        QString AnnounceTitle(const QString &name);
    }

}
