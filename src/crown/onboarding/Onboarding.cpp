#include "src/crown/onboarding/Onboarding.h"

namespace Crown::Onboarding {

    const QString MethodDoneKey = QStringLiteral("onboarding_method_done");
    const QString RoutingDoneKey = QStringLiteral("onboarding_routing_done");

    Start AtStart(const QJsonValue &methodDone, const QJsonValue &routingDone, bool hasServers) {
        Start start;
        if (routingDone.isBool() && routingDone.toBool()) return start;
        if (!methodDone.isBool()) {
            if (hasServers) {
                // An update: the method is the user's already, so «Как подключаться?» is never shown.
                start.writes.insert(MethodDoneKey, true);
                start.writes.insert(RoutingDoneKey, false);
                start.routingNews = true;
            } else {
                start.writes.insert(MethodDoneKey, false);
                start.writes.insert(RoutingDoneKey, false);
            }
            return start;
        }
        if (!routingDone.isBool()) start.writes.insert(RoutingDoneKey, false);
        start.routingNews = methodDone.toBool() && hasServers;
        return start;
    }

    bool MethodPending(const QJsonValue &methodDone) {
        return methodDone.isBool() && !methodDone.toBool();
    }

}
