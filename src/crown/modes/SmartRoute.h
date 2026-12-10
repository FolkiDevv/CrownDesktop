#pragma once

#include <functional>
#include <memory>

#include <QString>

class QObject;

namespace Configs {
    class RouteProfile;
}

// The content of «Умный»: the «Bypass Russia» profile of throneproj/routeprofiles, as in Crown for Android
// (TrafficModes.SMART_ROUTE_URL). Bypass_Russia is one throne://route/ link: a single profile, the one RouteProfile::
// FromShareInput reads. Profile_Russia, which the classic interface downloads, is a throne://remoteroute/ list of four
// remote profiles, Bypass_Russia among them, so it is not used. A snapshot ships in res/crown/routes/ for the first start
// and for a start without network. Main thread only.
namespace Crown::SmartRoute {

    inline constexpr char kUrl[] = "https://raw.githubusercontent.com/throneproj/routeprofiles/profile/Bypass_Russia";
    // At most one download a day, at start.
    inline constexpr qint64 kUpdateIntervalSecs = 24 * 60 * 60;
    // A Bypass_Russia link is well under 1 KB.
    inline constexpr qint64 kMaxBytes = 256 * 1024;

    // The link «Умный» is built from: the last download that passed Parse(), else the snapshot.
    QString CurrentLink();

    // The routing profile of a link, renamed to `name`; nullptr with *error when it does not parse, or when it holds
    // anything but rules to the proxy, direct and block exits and DNS hijacking (no endpoints, raw routes or rewritten
    // destinations): a download replaces the content of a profile without asking. `error` may be nullptr.
    std::shared_ptr<Configs::RouteProfile> Parse(const QString &link, const QString &name, QString *error);

    // Whether the last successful download is a day old or older (or never happened).
    bool UpdateDue(qint64 lastSecs, qint64 nowSecs);

    // Downloads the link off the main thread when UpdateDue() through Throne's HTTP helper. When the new link passes
    // Parse() and differs from CurrentLink(), stores it and calls `changed(previousLink)` on the main thread, while
    // `context` lives. A failure keeps the current link and is only logged.
    void UpdateIfDue(QObject *context, const std::function<void(const QString &previousLink)> &changed);

}
