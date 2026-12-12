#include "src/crown/subscriptions/NoticeTexts.h"

#include <algorithm>

#include <QCoreApplication>

#include "src/crown/subscriptions/SubscriptionTexts.h"

namespace Crown::Subscriptions {

    namespace NoticeWords {
        QString Later() { return QCoreApplication::translate("Crown::Subscriptions", "Later"); }
        QString CheckAgain() { return QCoreApplication::translate("Crown::Subscriptions", "Check again"); }
        QString More() { return QCoreApplication::translate("Crown::Subscriptions", "More"); }
        QString HideMessage() { return QCoreApplication::translate("Crown::Subscriptions", "Hide the message"); }
        QString GotIt() { return QCoreApplication::translate("Crown::Subscriptions", "Got it"); }
        QString Account() { return QCoreApplication::translate("Crown::Subscriptions", "Account"); }
        QString Support() { return QCoreApplication::translate("Crown::Subscriptions", "Support"); }
        QString AnnounceTitle(const QString &name) { return QCoreApplication::translate("Crown::Subscriptions", "Message from %1").arg(name); }
    }

    NoticeTexts NoticeTexts::Of(const Notices::Notice &notice) {
        using Notices::Level;
        using Notices::Reason;
        const auto &facts = notice.facts;
        const QString &name = facts.name;
        const bool blocked = notice.level == Level::Blocked;
        NoticeTexts out;
        switch (notice.reason) {
            case Reason::Expired:
                out.title = QCoreApplication::translate("Crown::Subscriptions", "The %1 subscription has ended").arg(name);
                out.body = facts.expire > 0 ? QCoreApplication::translate("Crown::Subscriptions", "It ended on %1. Renew it: when you come back to Crown, the subscription is checked by itself.")
                                                  .arg(Texts::Day(facts.expire))
                                            : QCoreApplication::translate("Crown::Subscriptions", "Renew it: when you come back to Crown, the subscription is checked by itself.");
                break;
            case Reason::Exhausted:
                out.title = QCoreApplication::translate("Crown::Subscriptions", "No traffic left in %1").arg(name);
                out.body = QCoreApplication::translate("Crown::Subscriptions", "Top it up: when you come back to Crown, the subscription is checked by itself.");
                break;
            case Reason::DeviceLimit:
                out.title = QCoreApplication::translate("Crown::Subscriptions", "Device limit in %1").arg(name);
                out.body = blocked ? QCoreApplication::translate("Crown::Subscriptions", "Every device the subscription allows is in use, so it gave no servers. Free a device in your account.")
                                   : QCoreApplication::translate("Crown::Subscriptions", "Every device the subscription allows is in use, so it did not update. The servers of the last update still work.");
                break;
            case Reason::Refused:
            case Reason::Placeholders:
                if (blocked) {
                    out.title = QCoreApplication::translate("Crown::Subscriptions", "%1 does not work").arg(name);
                    out.body = QCoreApplication::translate("Crown::Subscriptions", "Instead of servers the provider sent a message:");
                } else {
                    out.title = QCoreApplication::translate("Crown::Subscriptions", "%1 did not update").arg(name);
                    out.body = QCoreApplication::translate("Crown::Subscriptions", "The provider sent a message instead of servers. The servers of the last update still work.");
                }
                break;
            case Reason::Expiring:
                out.title = QCoreApplication::translate("Crown::Subscriptions", "The %1 subscription is ending").arg(name);
                out.body = notice.daysLeft <= 0 ? QCoreApplication::translate("Crown::Subscriptions", "It ends today. Renew it so the VPN keeps working.")
                                                : QCoreApplication::translate("Crown::Subscriptions", "%n day(s) left, until %1. Renew it in advance so the VPN keeps working.", nullptr, notice.daysLeft)
                                                      .arg(Texts::Day(facts.expire));
                break;
            case Reason::LowTraffic:
                out.title = QCoreApplication::translate("Crown::Subscriptions", "Little traffic left in %1").arg(name);
                out.body = QCoreApplication::translate("Crown::Subscriptions", "%1 of %2 left. Top it up in advance so the VPN keeps working.")
                               .arg(Texts::Size(Notices::RemainingOf(facts.total, facts.used)), Texts::Size(facts.total));
                break;
            case Reason::Announce:
                out.title = NoticeWords::AnnounceTitle(name);
                out.body = notice.message;
                break;
        }
        if (notice.reason != Reason::Announce) out.quote = notice.message;
        // The provider's page: to renew or top up while the end or the traffic is the reason, otherwise the account (the
        // device limit, a refusal); support when the provider gave no page.
        if (!facts.webUrl.isEmpty()) {
            out.providerUrl = facts.webUrl;
            if (!notice.renews()) out.providerLabel = NoticeWords::Account();
            else out.providerLabel = notice.aboutTraffic() ? QCoreApplication::translate("Crown::Subscriptions", "Top up") : QCoreApplication::translate("Crown::Subscriptions", "Renew");
        } else if (!facts.supportUrl.isEmpty()) {
            out.providerUrl = facts.supportUrl;
            out.providerLabel = NoticeWords::Support();
            out.providerIsSupport = true;
        }
        return out;
    }

}
