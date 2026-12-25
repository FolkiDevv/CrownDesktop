// The address and the links of the core's mixed inbound that «Адрес прокси» shows and copies (FolkiDevv/CrownDesktop#165,
// #170).

#include <QtTest>

#include "src/crown/connection/LocalProxy.h"
#include "include/database/SettingsValues.h"

using Crown::LocalProxy::Endpoint;
using Crown::LocalProxy::Link;
using Crown::LocalProxy::OpenToNetwork;

class LocalProxyTest : public QObject {
    Q_OBJECT

private slots:
    void tunRequiresCredentialsUnlessTheSystemProxyNeedsThePort() {
        Configs::SettingsValues settings;
        QVERIFY(settings.mixedInboundFor(false, false));
        QVERIFY(settings.mixedInboundFor(false, true));
        QVERIFY(settings.mixedInboundFor(true, true));
        QVERIFY(!settings.mixedInboundFor(true, false));
        settings.inbound_auth = true;
        QVERIFY(!settings.mixedInboundFor(true, false));
        settings.inbound_user = "user";
        settings.inbound_pass = " ";
        QVERIFY(!settings.mixedInboundFor(true, false));
        settings.inbound_pass = "password";
        QVERIFY(settings.mixedInboundFor(true, false));
        settings.inbound_auth = false;
        QVERIFY(!settings.mixedInboundFor(true, false));
        settings.inbound_auth = true;
        settings.inbound_user.clear();
        QVERIFY(!settings.mixedInboundFor(true, false));
        settings.inbound_user = "user";
        settings.disable_mixed_inbound = true;
        QVERIFY(!settings.mixedInboundFor(true, false));
        QVERIFY(!settings.mixedInboundFor(true, true));
        QVERIFY(!settings.mixedInboundFor(false, false));
    }

    void loopbackAsIs() {
        QCOMPARE(Endpoint(QStringLiteral("127.0.0.1"), 2080), QStringLiteral("127.0.0.1:2080"));
        QCOMPARE(Endpoint(QStringLiteral(" 127.0.0.1 "), 10808), QStringLiteral("127.0.0.1:10808"));
        QCOMPARE(Endpoint(QStringLiteral("192.168.1.5"), 2080), QStringLiteral("192.168.1.5:2080"));
        QCOMPARE(Endpoint(QStringLiteral("localhost"), 2080), QStringLiteral("localhost:2080"));
    }

    // A program on this computer cannot connect to 0.0.0.0 or ::: it reaches every interface at 127.0.0.1.
    void everyInterfaceIsLoopback() {
        QCOMPARE(Endpoint(QStringLiteral("0.0.0.0"), 2080), QStringLiteral("127.0.0.1:2080"));
        QCOMPARE(Endpoint(QStringLiteral("::"), 2080), QStringLiteral("127.0.0.1:2080"));
        QCOMPARE(Endpoint(QString(), 2080), QStringLiteral("127.0.0.1:2080"));
    }

    void ipv6InBrackets() {
        QCOMPARE(Endpoint(QStringLiteral("::1"), 2080), QStringLiteral("[::1]:2080"));
        QCOMPARE(Endpoint(QStringLiteral("fd00::5"), 2080), QStringLiteral("[fd00::5]:2080"));
    }

    void noPortNoAddress() {
        QCOMPARE(Endpoint(QStringLiteral("127.0.0.1"), 0), QString());
        QCOMPARE(Endpoint(QStringLiteral("127.0.0.1"), -1), QString());
        QCOMPARE(Endpoint(QStringLiteral("127.0.0.1"), 70000), QString());
    }

    // #170: the links «Скопировать» puts in the clipboard.
    void links() {
        QCOMPARE(Link(QStringLiteral("http"), QStringLiteral("127.0.0.1"), 2080), QStringLiteral("http://127.0.0.1:2080"));
        QCOMPARE(Link(QStringLiteral("socks5"), QStringLiteral("0.0.0.0"), 2080), QStringLiteral("socks5://127.0.0.1:2080"));
        QCOMPARE(Link(QStringLiteral("socks5"), QStringLiteral("::1"), 10808), QStringLiteral("socks5://[::1]:10808"));
        QCOMPARE(Link(QStringLiteral("http"), QStringLiteral("127.0.0.1"), 0), QString());
    }

    // The inbound's login and password, percent-encoded: ':' '@' '/' and the rest of the reserved characters cannot break
    // the link.
    void linksWithCredentials() {
        QCOMPARE(Link(QStringLiteral("http"), QStringLiteral("127.0.0.1"), 2080, QStringLiteral("user"), QStringLiteral("pass")),
                 QStringLiteral("http://user:pass@127.0.0.1:2080"));
        QCOMPARE(Link(QStringLiteral("socks5"), QStringLiteral("127.0.0.1"), 2080, QStringLiteral("a:b@c"), QStringLiteral("p/w d%")),
                 QStringLiteral("socks5://a%3Ab%40c:p%2Fw%20d%25@127.0.0.1:2080"));
        QCOMPARE(Link(QStringLiteral("http"), QStringLiteral("127.0.0.1"), 2080, QStringLiteral("user"), QString()),
                 QStringLiteral("http://user:@127.0.0.1:2080"));
        QCOMPARE(Link(QStringLiteral("http"), QStringLiteral("127.0.0.1"), 2080, QString(), QString()),
                 QStringLiteral("http://127.0.0.1:2080"));
    }

    void openToNetwork() {
        QVERIFY(!OpenToNetwork(QStringLiteral("127.0.0.1")));
        QVERIFY(!OpenToNetwork(QStringLiteral("127.0.0.2")));
        QVERIFY(!OpenToNetwork(QStringLiteral("::1")));
        QVERIFY(!OpenToNetwork(QStringLiteral(" localhost ")));
        QVERIFY(!OpenToNetwork(QString()));
        QVERIFY(OpenToNetwork(QStringLiteral("0.0.0.0")));
        QVERIFY(OpenToNetwork(QStringLiteral("::")));
        QVERIFY(OpenToNetwork(QStringLiteral("192.168.1.5")));
        QVERIFY(OpenToNetwork(QStringLiteral("fd00::5")));
        QVERIFY(OpenToNetwork(QStringLiteral("myhost.lan")));
    }
};

QTEST_GUILESS_MAIN(LocalProxyTest)

#include "LocalProxyTest.moc"
