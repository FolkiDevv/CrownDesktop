#include "src/crown/update/Cache.h"

#include <QTemporaryDir>
#include <QtTest>

class UpdateCacheTest : public QObject {
    Q_OBJECT
private slots:
    void cachedPackage() {
        QTemporaryDir dir;
        QVERIFY(dir.isValid());
        const auto package = dir.filePath("package");
        const auto ready = package + ".ready";
        QFile file(package);
        QVERIFY(file.open(QIODevice::WriteOnly));
        QCOMPARE(file.write("abc"), 3);
        file.close();
        const auto hash = QStringLiteral("ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad");
        using Crown::Update::PackageHash;
        QVERIFY(PackageHash(ready, 3).isEmpty());
        QVERIFY(file.rename(ready));
        QCOMPARE(PackageHash(ready, 3), hash);
        QCOMPARE(PackageHash(ready, 0), hash);
        QVERIFY(PackageHash(ready, 4).isEmpty());
        QVERIFY(file.open(QIODevice::WriteOnly | QIODevice::Truncate));
        QCOMPARE(file.write("xyz"), 3);
        file.close();
        QVERIFY(file.rename(package));
        QVERIFY(PackageHash(package, 3) != hash);
        QVERIFY(PackageHash(ready, 3).isEmpty());
    }

    void space() {
        using namespace Crown::Update;
        QVERIFY(!EnoughSpace(-1, 120));
        QVERIFY(!EnoughSpace(119, 120));
        QVERIFY(EnoughSpace(120, 120));
        QVERIFY(!EnoughSpace(MaxPackageBytes - 1, 0));
        QVERIFY(EnoughSpace(MaxPackageBytes, 0));
    }
};

QTEST_GUILESS_MAIN(UpdateCacheTest)
#include "CacheTest.moc"
