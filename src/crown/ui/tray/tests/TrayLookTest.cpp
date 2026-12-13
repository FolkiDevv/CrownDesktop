// The tray icon's look (FolkiDevv/CrownDesktop#169): the crown's colour by the connection method, the blink while connecting,
// the dot of a problem, the «off» crown by the taskbar, and the pictures script/crown/gen_tray_icons.py rendered for it.

#include <QImage>
#include <QtTest>

#include "src/crown/ui/tray/TrayLook.h"

using namespace Crown::Ui;
using Method = ConnectionMethod::Method;
using State = TrayLook::State;
using Platform = TrayLook::Platform;
using TrayLook::Look;

namespace {

    const QList<Method> kMethods{Method::Tun, Method::SystemProxy, Method::ProxyOnly};
    const QList<State> kStates{State::Off, State::Connecting, State::Protected, State::Problem};
    const QList<Platform> kPlatforms{Platform::Windows, Platform::Linux, Platform::MacOS};

}

class TrayLookTest : public QObject {
    Q_OBJECT

private slots:
    void colourByMethod() {
        for (const auto platform : kPlatforms) {
            for (const bool light : {false, true}) {
                QCOMPARE(TrayLook::For(State::Protected, Method::Tun, platform, light), (Look{QStringLiteral("Raspberry"), false, false}));
                QCOMPARE(TrayLook::For(State::Protected, Method::SystemProxy, platform, light), (Look{QStringLiteral("Blue"), false, false}));
                QCOMPARE(TrayLook::For(State::Protected, Method::ProxyOnly, platform, light), (Look{QStringLiteral("Green"), false, false}));
            }
        }
    }

    // Connecting, reconnecting and disconnecting: the method's crown, blinking.
    void connectingBlinks() {
        QCOMPARE(TrayLook::For(State::Connecting, Method::Tun, Platform::Windows, false), (Look{QStringLiteral("Raspberry"), true, false}));
        QCOMPARE(TrayLook::For(State::Connecting, Method::SystemProxy, Platform::Linux, false), (Look{QStringLiteral("Blue"), true, false}));
        QCOMPARE(TrayLook::For(State::Connecting, Method::ProxyOnly, Platform::MacOS, false), (Look{QStringLiteral("Green"), true, false}));
    }

    void problemHasTheDot() {
        QCOMPARE(TrayLook::For(State::Problem, Method::Tun, Platform::Windows, false), (Look{QStringLiteral("RaspberryProblem"), false, false}));
        QCOMPARE(TrayLook::For(State::Problem, Method::SystemProxy, Platform::Windows, true), (Look{QStringLiteral("BlueProblem"), false, false}));
        QCOMPARE(TrayLook::For(State::Problem, Method::ProxyOnly, Platform::Linux, false), (Look{QStringLiteral("GreenProblem"), false, false}));
    }

    // White on a dark taskbar, dark on a light one; Linux does not tell its panel's theme; macOS takes a template image.
    void offFollowsTheTaskbar() {
        for (const auto method : kMethods) {
            QCOMPARE(TrayLook::For(State::Off, method, Platform::Windows, false), (Look{QStringLiteral("White"), false, false}));
            QCOMPARE(TrayLook::For(State::Off, method, Platform::Windows, true), (Look{QStringLiteral("Dark"), false, false}));
            QCOMPARE(TrayLook::For(State::Off, method, Platform::Linux, false), (Look{QStringLiteral("White"), false, false}));
            QCOMPARE(TrayLook::For(State::Off, method, Platform::Linux, true), (Look{QStringLiteral("White"), false, false}));
            QCOMPARE(TrayLook::For(State::Off, method, Platform::MacOS, false), (Look{QStringLiteral("Dark"), false, true}));
            QCOMPARE(TrayLook::For(State::Off, method, Platform::MacOS, true), (Look{QStringLiteral("Dark"), false, true}));
        }
    }

    // Throne's mode wins; with neither on, the choice: «Только прокси», or TUN still waiting for its right.
    void appliedMethod() {
        for (const auto chosen : kMethods) {
            QCOMPARE(TrayLook::Applied(true, false, chosen), Method::Tun);
            QCOMPARE(TrayLook::Applied(true, true, chosen), Method::Tun);
            QCOMPARE(TrayLook::Applied(false, true, chosen), Method::SystemProxy);
            QCOMPARE(TrayLook::Applied(false, false, chosen), chosen);
        }
    }

    // Every picture a look names exists in every size, square, with a crown on it.
    void picturesExist() {
        Q_INIT_RESOURCE(tray);
        QSet<QString> names;
        for (const auto state : kStates)
            for (const auto method : kMethods)
                for (const auto platform : kPlatforms)
                    for (const bool light : {false, true}) names.insert(TrayLook::For(state, method, platform, light).name);
        QCOMPARE(names.size(), 8);
        for (const auto &name : names) {
            for (const int size : TrayLook::Sizes()) {
                const QString path = TrayLook::Resource(name, size);
                const QImage image(path);
                QVERIFY2(!image.isNull(), qPrintable(path));
                QCOMPARE(image.size(), QSize(size, size));
                QVERIFY2(image.hasAlphaChannel(), qPrintable(path));
                // Transparent corner (no plate), opaque body of the middle peak.
                QCOMPARE(qAlpha(image.pixel(0, 0)), 0);
                QVERIFY2(qAlpha(image.pixel(size / 2, size * 3 / 5)) > 200, qPrintable(path));
            }
        }
    }
};

QTEST_GUILESS_MAIN(TrayLookTest)
#include "TrayLookTest.moc"
