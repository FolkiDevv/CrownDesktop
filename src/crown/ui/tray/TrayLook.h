#pragma once

#include <QList>
#include <QString>

#include "src/crown/ui/settings/ConnectionMethod.h"

// What the tray icon shows (#169), without Qt Widgets: the bare crown of res/crown/tray/Crown.svg in the colour of the
// connection method. Off is white (dark on a light Windows taskbar, a template image on macOS), TUN raspberry, the system
// proxy blue, «Только прокси» green. Connecting blinks the method's crown; a problem adds an amber dot.
namespace Crown::Ui::TrayLook {

    enum class State { Off, Connecting, Protected, Problem };

    enum class Platform { Windows, Linux, MacOS };

    struct Look {
        // The picture: res/crown/tray/<name>-<size>.png, one per size of Sizes().
        QString name;
        // Connecting: the picture alternates with a dim copy of itself.
        bool blink = false;
        // macOS draws it as a template image: in the menu bar's own colour.
        bool mask = false;

        bool operator==(const Look &other) const = default;
    };

    // The method the icon shows, by the rule of the home screen's method plate: Throne's mode as it is (a TUN chosen while
    // connected keeps the system proxy until it is applied), and the choice when neither is on: «Только прокси», or TUN not
    // applied yet.
    ConnectionMethod::Method Applied(bool tun, bool systemProxy, ConnectionMethod::Method chosen);

    // lightTaskbar: the Windows taskbar uses the light theme; other platforms do not tell it.
    Look For(State state, ConnectionMethod::Method method, Platform platform, bool lightTaskbar);

    // The pixel sizes script/crown/gen_tray_icons.py renders: Windows 16-48 (100-300 % DPI), Linux 22-48, macOS's 18 pt
    // glyph at @1x and @2x.
    QList<int> Sizes();

    // The resource of one size: ":/crown/tray/<name>-<size>.png".
    QString Resource(const QString &name, int size);

    // The platform this build runs on.
    Platform Current();

}
