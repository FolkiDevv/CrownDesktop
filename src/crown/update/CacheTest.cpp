#include "src/crown/update/Cache.h"
#include "src/crown/update/Prefetch.h"
#include "src/crown/update/Wifi.h"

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
        QFile stale(ready);
        QVERIFY(stale.open(QIODevice::WriteOnly));
        QCOMPARE(stale.write("old"), 3);
        stale.close();
        QVERIFY(Crown::Update::PublishPackage(package, ready));
        file.setFileName(ready);
        QCOMPARE(PackageHash(ready, 3), hash);
        QCOMPARE(PackageHash(ready, 0), hash);
        QVERIFY(PackageHash(ready, 4).isEmpty());
        QVERIFY(file.open(QIODevice::WriteOnly | QIODevice::Truncate));
        QCOMPARE(file.write("xyz"), 3);
        file.close();
        QVERIFY(PackageHash(ready, 3) != hash);
        QVERIFY(file.rename(package));
        QVERIFY(PackageHash(package, 3) != hash);
        QVERIFY(PackageHash(ready, 3).isEmpty());
    }

    void networkCost() {
        using Crown::Update::NetworkManagerUnmetered;
        for (unsigned value = 0; value <= 5; ++value)
            QCOMPARE(NetworkManagerUnmetered(value), value == 2 || value == 4);
    }

    void networkChangesDuringTransfer() {
        Crown::Update::Prefetch transfer;
        QVERIFY(transfer.allowed([] { return true; }));
        QVERIFY(!transfer.allowed([] { return false; }));
        QVERIFY(transfer.allowed([&] {
            transfer.requestInstall();
            return false;
        }));
        int probes = 0;
        QVERIFY(transfer.allowed([&] { ++probes; return false; }));
        QCOMPARE(probes, 0);
    }

    void cancellationDuringProbe() {
        Crown::Update::Prefetch transfer;
        QVERIFY(!transfer.allowed([&] {
            transfer.cancelAutomatic();
            return true;
        }));
        transfer.requestInstall();
        QVERIFY(!transfer.allowed([] { return true; }));
        QVERIFY(transfer.restart());
    }

    void joinTransfer() {
        Crown::Update::Prefetch transfer;
        QVERIFY(transfer.automatic());
        transfer.requestInstall();
        transfer.cancelAutomatic();
        QVERIFY(transfer.joined());
        QVERIFY(!transfer.automatic());
        QVERIFY(!transfer.cancelled());
        transfer.changeChannel();
        transfer.requestInstall();
        QVERIFY(transfer.cancelled());
        QVERIFY(!transfer.joined());
        QVERIFY(!transfer.restart());
    }

    void channelChangeRequiresNewOffer() {
        for (bool clickFirst : {true, false}) {
            Crown::Update::Prefetch transfer;
            if (clickFirst) transfer.requestInstall();
            transfer.changeChannel();
            QCOMPARE(transfer.installRequested(), clickFirst);
            if (!clickFirst) transfer.requestInstall();
            QVERIFY(transfer.installRequested());
            QVERIFY(transfer.cancelled());
            QVERIFY(!transfer.joined());
            QVERIFY(!transfer.restart());
            QVERIFY(!transfer.allowed([] { return true; }));
        }
    }

    void installDuringCleanup() {
        Crown::Update::Prefetch transfer;
        transfer.cancelAutomatic();
        QVERIFY(!transfer.automatic());
        transfer.requestInstall();
        QVERIFY(transfer.cancelled());
        QVERIFY(transfer.restart());
        QVERIFY(!transfer.joined());
        transfer.changeChannel();
        transfer.requestInstall();
        QVERIFY(!transfer.restart());
        QVERIFY(transfer.cancelled());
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
