#include "src/crown/ui/tray/TrayLook.h"

namespace Crown::Ui::TrayLook {

    using Method = ConnectionMethod::Method;

    Method Applied(bool tun, bool systemProxy, Method chosen) {
        if (tun) return Method::Tun;
        return systemProxy ? Method::SystemProxy : chosen;
    }

    Look For(State state, Method method, Platform platform, bool lightTaskbar) {
        if (state == State::Off) {
            // A template image takes only the alpha: macOS paints it black or white for the menu bar.
            if (platform == Platform::MacOS) return {QStringLiteral("Dark"), false, true};
            const bool dark = platform == Platform::Windows && lightTaskbar;
            return {dark ? QStringLiteral("Dark") : QStringLiteral("White"), false, false};
        }
        QString colour;
        switch (method) {
            case Method::Tun: colour = QStringLiteral("Raspberry"); break;
            case Method::SystemProxy: colour = QStringLiteral("Blue"); break;
            case Method::ProxyOnly: colour = QStringLiteral("Green"); break;
        }
        if (state == State::Problem) return {colour + QStringLiteral("Problem"), false, false};
        return {colour, state == State::Connecting, false};
    }

    QList<int> Sizes() {
        return {16, 18, 20, 22, 24, 32, 36, 40, 48};
    }

    QString Resource(const QString &name, int size) {
        return QStringLiteral(":/crown/tray/%1-%2.png").arg(name).arg(size);
    }

    Platform Current() {
#if defined(Q_OS_WIN)
        return Platform::Windows;
#elif defined(Q_OS_MACOS)
        return Platform::MacOS;
#else
        return Platform::Linux;
#endif
    }

}
