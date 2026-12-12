// The address of the core's mixed inbound that «Адрес прокси» shows and copies (FolkiDevv/CrownDesktop#165).

#include <QtTest>

#include "src/crown/connection/LocalProxy.h"

using Crown::LocalProxy::Endpoint;

class LocalProxyTest : public QObject {
    Q_OBJECT

private slots:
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
};

QTEST_GUILESS_MAIN(LocalProxyTest)

#include "LocalProxyTest.moc"
