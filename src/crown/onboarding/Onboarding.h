#pragma once

#include <QJsonObject>
#include <QJsonValue>
#include <QString>

// The onboarding of the simple interface (#166, the mockup's onbHTML): two screens over the whole window, each shown once.
// - A new installation, after the summary of the first subscription («Далее»): «Как подключаться?» (the connection
//   method), then «Что идёт через VPN» (what goes past the VPN and how to add an own rule).
// - An update from a version without «Маршрутизация»: only the second screen, once, as «Новый раздел «Маршрутизация»».
// Pure (Qt Core): the decisions over the stored marks, so crown_onboarding_test checks them alone.
namespace Crown::Onboarding {

    // CrownSettings keys, bool each. Absent in a profile older than #166. false: still to show; true: passed (or, for the
    // method, not for this profile: an update never asks for it).
    extern const QString MethodDoneKey;   // "onboarding_method_done"
    extern const QString RoutingDoneKey;  // "onboarding_routing_done"

    // What a start of the app does about the onboarding.
    struct Start {
        // Show «Новый раздел «Маршрутизация»» over the whole window now.
        bool routingNews = false;
        // Marks to write to CrownSettings now, so the profile is told apart once: a new installation that adds servers
        // later is never taken for an update.
        QJsonObject writes;
    };

    // At every start, from the stored marks (absent: QJsonValue::Undefined) and whether the profile holds any server.
    // - Neither mark: the first start of a build with the onboarding. With servers it is an update from a version without
    //   «Маршрутизация»: the method is not asked, the routing screen is shown. Without servers it is a new installation:
    //   both marks are written false and wait for the summary of the first subscription.
    // - The routing screen passed: nothing.
    // - The method passed (or skipped by an update) but not the routing screen, and servers present: the routing screen
    //   again (the app quit while it was on screen).
    // - The method still to show: nothing; the summary of the first subscription leads to it.
    // A mark that is not a bool counts as absent.
    Start AtStart(const QJsonValue &methodDone, const QJsonValue &routingDone, bool hasServers);

    // The summary of the first subscription ends with «Далее» into «Как подключаться?» instead of «Готово».
    bool MethodPending(const QJsonValue &methodDone);

}
