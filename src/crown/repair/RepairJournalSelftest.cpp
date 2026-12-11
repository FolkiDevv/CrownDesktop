// The self-test of the rollback journal of «Починка»: the journal scenarios of T/repair/RepairRollbackTest.kt of Crown
// for Android, one for one, plus the journal file (openspec persist-repair-rollback-journal). A target of its own, built
// on demand: `cmake --build build --target crown_repair_journal_selftest`, then run build/crown_repair_journal_selftest.
// Exit code 0 when every scenario passes.

#include <cstdio>
#include <latch>
#include <map>
#include <mutex>
#include <thread>

#include <QCoreApplication>
#include <QDir>
#include <QFile>
#include <QTemporaryDir>

#include "src/crown/repair/RepairJournal.h"

using namespace Crown::Repair;
using EntryPtr = RepairJournal::EntryPtr;

namespace {
    int g_failures = 0;
    bool g_scenarioFailed = false;

#define CHECK(expr)                                                                                     \
    do {                                                                                                \
        if (!(expr)) {                                                                                  \
            std::printf("    check failed (line %d): %s\n", __LINE__, #expr);                           \
            g_scenarioFailed = true;                                                                    \
        }                                                                                               \
    } while (false)

    void scenario(const char *name, const std::function<void()> &body) {
        g_scenarioFailed = false;
        body();
        std::printf("%s %s\n", g_scenarioFailed ? "FAIL" : "PASS", name);
        if (g_scenarioFailed) ++g_failures;
    }

    RepairJournal::Options keyed(const QString &key, std::function<bool()> stillOurs, const QString &keepIf = {}) {
        RepairJournal::Options o;
        o.key = key;
        o.stillOurs = std::move(stillOurs);
        o.keepIf = keepIf;
        return o;
    }

    std::function<bool(QString *)> ok(const std::function<void()> &f) {
        return [f](QString *) {
            f();
            return true;
        };
    }

    std::function<bool(QString *)> failing(const std::function<bool()> &fails, const std::function<void()> &f) {
        return [fails, f](QString *error) {
            if (fails()) {
                *error = QStringLiteral("cannot write");
                return false;
            }
            f();
            return true;
        };
    }

    QStringList steps(const QList<EntryPtr> &entries) {
        QStringList out;
        for (const auto &e : entries) out += e->step;
        return out;
    }

    // A fake app setting store; log records every change and rollback in order.
    struct FakeSettings {
        std::map<QString, QString> values{{"dns", "local"}, {"mtu", "9000"}, {"server", "a"}};
        QStringList log;
    };

    // A fix that sets key to value; failingRestores restores fail before one works.
    class FakeFix : public RepairFix {
    public:
        FakeFix(FakeSettings &settings, QString kind, QString key, QString value, int failingRestores = 0)
            : m_settings(settings), m_kind(std::move(kind)), m_key(std::move(key)), m_value(std::move(value)),
              m_before(settings.values[m_key]), m_failing(failingRestores) {}

        QString kind() const override { return m_kind; }
        std::optional<FixChange> change() const override { return FixChange{m_key, m_before, m_value}; }
        void apply(const ApplyDone &done) override {
            m_settings.values[m_key] = m_value;
            m_settings.log += QStringLiteral("apply %1=%2").arg(m_key, m_value);
            done(true, {});
        }
        bool stillApplied() const override { return m_settings.values[m_key] == m_value; }
        bool restore(QString *error) override {
            if (m_failing-- > 0) {
                *error = QStringLiteral("cannot write");
                return false;
            }
            m_settings.values[m_key] = m_before;
            m_settings.log += QStringLiteral("restore %1=%2").arg(m_key, m_before);
            return true;
        }

    private:
        FakeSettings &m_settings;
        QString m_kind, m_key, m_value, m_before;
        int m_failing;
    };

    class FakeSettler : public Settler {
    public:
        int settles = 0;
        void settle(bool, const std::function<void()> &done) override {
            ++settles;
            if (done) done();
        }
    };

    SettingAccess access(FakeSettings &s, std::function<bool(const QString &)> writeFails = {}) {
        SettingAccess a;
        a.read = [&s](const QString &key) -> std::optional<QString> {
            const auto it = s.values.find(key);
            if (it == s.values.end()) return std::nullopt;
            return it->second;
        };
        a.write = [&s, writeFails](const QString &key, const QString &value, QString *error) {
            if (writeFails && writeFails(key)) {
                *error = QStringLiteral("cannot write");
                return false;
            }
            s.values[key] = value;
            s.log += QStringLiteral("recover %1=%2").arg(key, value);
            return true;
        };
        return a;
    }
} // namespace

int main(int argc, char **argv) {
    QCoreApplication app(argc, argv);
    QTemporaryDir dir;
    if (!dir.isValid()) {
        std::printf("FAIL no temporary directory\n");
        return 2;
    }
    int fileNo = 0;
    const auto newFile = [&] { return std::make_shared<JournalFile>(dir.filePath(QStringLiteral("journal-%1.json").arg(++fileNo))); };

    std::printf("== RepairRollbackTest: the journal ==\n");

    scenario("theJournalPutsEachChangeBackOnce", [] {
        RepairJournal journal;
        QStringList log;
        const auto first = journal.record("dns_direct", "direct_dns_whitelisted", {}, ok([&] { log += "dns"; }));
        journal.record("servers", "switched_server", {}, ok([&] { log += "server"; }));
        RepairJournal::Options vpn;
        vpn.keepIf = "sites_vpn";
        journal.record("dns_vpn", {}, vpn, ok([&] { log += "vpn"; }));
        CHECK(journal.restore(first));
        CHECK(!journal.restore(first));
        CHECK(journal.restoreKeptBy("sites_vpn").size() == 1);
        CHECK(journal.restoreAll().size() == 1);
        CHECK(journal.restoreAll().isEmpty());
        CHECK((log == QStringList{"dns", "vpn", "server"}));
    });

    scenario("aRestoreThatThrowsStopsNoneOfTheOthersAndIsTriedAgainLater", [] {
        QStringList failed;
        RepairJournal journal([&](const EntryPtr &e, const QString &) { failed += e->step; });
        QStringList log;
        int serverFails = 1;
        journal.record("dns_direct", "direct_dns_whitelisted", {}, ok([&] { log += "dns"; }));
        journal.record("servers", "switched_server", {}, failing([&] { return serverFails-- > 0; }, [&] { log += "server"; }));
        journal.record("sites_vpn", "mtu_lowered", {}, ok([&] { log += "mtu"; }));
        CHECK((steps(journal.restoreAll()) == QStringList{"sites_vpn", "dns_direct"}));
        CHECK((log == QStringList{"mtu", "dns"}));
        CHECK((failed == QStringList{"servers"}));
        // The failed one is still in effect, so the next rollback tries it again.
        CHECK((steps(journal.applied()) == QStringList{"servers"}));
        CHECK((steps(journal.restoreAll()) == QStringList{"servers"}));
        CHECK(journal.applied().isEmpty());
        CHECK((log == QStringList{"mtu", "dns", "server"}));
    });

    scenario("aSupersededChangeIsNotPutBackOverANewerValue", [] {
        // The stop's restore and the first retry both fail; the user then sets the same setting; the later retry must
        // not write the old value over the newer one (compare and set).
        FakeSettings settings;
        auto fix = std::make_shared<FakeFix>(settings, "direct_dns_whitelisted", "dns", "77.88.8.8", 2);
        fix->apply([](bool, const QString &) {});
        RepairJournal journal;
        journal.record("dns_direct", fix);
        CHECK(journal.restoreAll().isEmpty());
        QStringList superseded;
        UnrestoredChanges unrestored({}, {}, [&](const EntryPtr &e) { superseded += e->step; });
        unrestored.keep(journal, std::make_shared<FakeSettler>());
        unrestored.retry();
        CHECK(unrestored.pending());
        settings.values["dns"] = "9.9.9.9";
        unrestored.retry();
        CHECK(settings.values["dns"] == "9.9.9.9");
        CHECK(!unrestored.pending());
        CHECK((superseded == QStringList{"dns_direct"}));
        for (const auto &line : settings.log) CHECK(!line.startsWith("restore dns="));
    });

    scenario("aChangeStillInPlaceIsPutBackByTheRetry", [] {
        FakeSettings settings;
        auto fix = std::make_shared<FakeFix>(settings, "direct_dns_whitelisted", "dns", "77.88.8.8", 2);
        fix->apply([](bool, const QString &) {});
        RepairJournal journal;
        journal.record("dns_direct", fix);
        journal.restoreAll();
        UnrestoredChanges unrestored;
        auto settler = std::make_shared<FakeSettler>();
        unrestored.keep(journal, settler);
        unrestored.retry();
        unrestored.retry();
        CHECK(settings.values["dns"] == "local");
        CHECK(!unrestored.pending());
        // The run whose change was put back lets the VPN take it up.
        CHECK(settler->settles == 1);
    });

    scenario("aWriterBeforeTheCompareAndSetSupersedesTheRestore", [] {
        std::mutex lock;
        QString value = "77.88.8.8";
        RepairJournal journal({}, {}, [&](const std::function<void()> &block) {
            std::lock_guard guard(lock);
            block();
        });
        journal.record("dns_direct", "direct_dns_whitelisted", keyed({}, [&] { return value == "77.88.8.8"; }),
                       ok([&] { value = "local"; }));
        // The other writer gets there first: the restore sees its value and keeps it.
        value = "9.9.9.9";
        journal.restoreAll();
        CHECK(value == "9.9.9.9");
    });

    scenario("aWriterDuringTheCompareAndSetWaitsAndKeepsItsValue", [] {
        // The other writer tries while the check and the restore run: it waits for the transaction and writes after it,
        // so the newer value is the one that stays — never the old one over it.
        std::mutex lock;
        QString value = "77.88.8.8";
        std::latch inside(1);
        std::latch tried(1);
        bool gotInWhileRestoring = true;
        std::thread writer([&] {
            inside.wait();
            // While the restore holds the transaction the writer cannot get in…
            gotInWhileRestoring = lock.try_lock();
            if (gotInWhileRestoring) lock.unlock();
            tried.count_down();
            // …and writes once it is over.
            std::lock_guard guard(lock);
            value = "9.9.9.9";
        });
        RepairJournal journal({}, {}, [&](const std::function<void()> &block) {
            std::lock_guard guard(lock);
            block();
        });
        journal.record("dns_direct", "direct_dns_whitelisted", keyed({}, [&] { return value == "77.88.8.8"; }), ok([&] {
                           inside.count_down();
                           // The restore goes on only once the writer has tried (and failed) to get in.
                           tried.wait();
                           value = "local";
                       }));
        journal.restoreAll();
        writer.join();
        CHECK(!gotInWhileRestoring);
        CHECK(value == "9.9.9.9");
    });

    scenario("anOlderChangeOfTheSameSettingWaitsForTheNewerRestore (A -> B -> C)", [] {
        // A → B (first fix) and B → C (second fix) on one setting; the C → B restore fails: the A → B change must not be
        // dropped as superseded (it would see C) — it stays pending, and once C → B works, B → A follows.
        QString value = "A";
        bool newerFails = true;
        RepairJournal journal;
        value = "B";
        journal.record("dns_direct", "direct_dns_whitelisted", keyed("dns", [&] { return value == "B"; }), ok([&] { value = "A"; }));
        value = "C";
        journal.record("dns_vpn", "vpn_dns_alternative", keyed("dns", [&] { return value == "C"; }),
                       failing([&] { return newerFails; }, [&] { value = "B"; }));
        CHECK(journal.restoreAll().isEmpty());
        CHECK(value == "C");
        CHECK(journal.retriable().size() == 2);
        newerFails = false;
        CHECK(journal.retryFailed().size() == 2);
        CHECK(value == "A");
        CHECK(journal.applied().isEmpty());
    });

    scenario("aChangeBoundToItsRunIsNotRetriedByALaterRun", [] {
        // The VPN started for the checks could not be stopped by the stop: a later run must not stop the VPN the user may
        // have started since.
        RepairJournal journal;
        QStringList stops;
        bool fails = true;
        RepairJournal::Options vpn;
        vpn.keepIf = "sites_vpn";
        vpn.retriable = false;
        journal.record("dns_vpn", {}, vpn, failing([&] { return fails; }, [&] { stops += "stop"; }));
        journal.restoreAll();
        CHECK(journal.unrestored().size() == 1);
        fails = false;
        UnrestoredChanges unrestored;
        unrestored.keep(journal, std::make_shared<FakeSettler>());
        CHECK(!unrestored.pending());
        unrestored.retry();
        CHECK(stops.isEmpty());
    });

    scenario("aChainOfOneSettingAcrossRunsIsPutBackInOrder", [] {
        // Run 1 wrote A → B and could not put it back; run 2 then wrote B → C and could not either. The older change must
        // not be dropped as superseded while the newer one is still in place: both are carried in one journal.
        QString value = "A";
        bool firstFails = true;
        bool secondFails = true;
        UnrestoredChanges carry;
        RepairJournal first;
        value = "B";
        first.record("dns_direct", "direct_dns_whitelisted", keyed("dns", [&] { return value == "B"; }),
                     failing([&] { return firstFails; }, [&] { value = "A"; }));
        first.restoreAll();
        carry.keep(first, std::make_shared<FakeSettler>());
        RepairJournal second;
        value = "C";
        second.record("dns_vpn", "vpn_dns_alternative", keyed("dns", [&] { return value == "C"; }),
                      failing([&] { return secondFails; }, [&] { value = "B"; }));
        second.restoreAll();
        carry.keep(second, std::make_shared<FakeSettler>());
        // Run 1's change could be put back now, run 2's still not: run 1's waits (it would see C and be dropped).
        firstFails = false;
        carry.retry();
        CHECK(value == "C");
        CHECK(carry.pending());
        secondFails = false;
        carry.retry();
        CHECK(value == "A");
        CHECK(!carry.pending());
    });

    scenario("aRetryWithNothingToPutBackStillAnswers", [] {
        // The run of «Починка» starts from this answer (#94): without it the run never begins.
        UnrestoredChanges carry;
        int answered = 0;
        carry.retry([&] { ++answered; });
        CHECK(answered == 1);
    });

    scenario("theServerChainSurvivesARunBoundVpnStopThatCannotBeRetried", [] {
        QString server = "A";
        bool selectionFails = true;
        QStringList stops;
        RepairJournal journal;
        server = "B";
        journal.record("servers", "switched_server", keyed("server", [&] { return server == "B"; }), ok([&] { server = "A"; }));
        server = "C";
        journal.record("dns_vpn", {}, keyed("server", [&] { return server == "C"; }, "sites_vpn"),
                       failing([&] { return selectionFails; }, [&] { server = "B"; }));
        RepairJournal::Options vpn;
        vpn.keepIf = "sites_vpn";
        vpn.retriable = false;
        journal.record("dns_vpn", {}, vpn, [&](QString *error) {
            stops += "stop";
            *error = "cannot stop";
            return false;
        });
        journal.restoreAll();
        CHECK(server == "C");
        UnrestoredChanges carry;
        carry.keep(journal, std::make_shared<FakeSettler>());
        CHECK(carry.pending());
        selectionFails = false;
        carry.retry();
        CHECK(server == "A");
        CHECK(!carry.pending());
        // The VPN stop was tried once, in its run, never again.
        CHECK((stops == QStringList{"stop"}));
    });

    std::printf("== The journal file: repair-journal.json ==\n");

    scenario("aChangeIsOnDiskBeforeItIsApplied", [&] {
        const auto file = newFile();
        FakeSettings settings;
        auto fix = std::make_shared<FakeFix>(settings, "vpn_dns_alternative", "dns", "https://1.1.1.1/dns-query");
        RepairJournal journal({}, {}, {}, file);
        const auto entry = journal.record("dns_vpn", fix);
        CHECK(entry != nullptr);
        CHECK(QFile::exists(file->path()));
        const auto onDisk = JournalFile(file->path()).records();
        CHECK(onDisk.size() == 1);
        CHECK(onDisk.value(0).setting == "dns" && onDisk.value(0).before == "local" && onDisk.value(0).after == "https://1.1.1.1/dns-query");
        CHECK(onDisk.value(0).kind == "vpn_dns_alternative" && onDisk.value(0).step == "dns_vpn");
    });

    scenario("aClientKilledAfterTheFixPutsItBackAtTheNextStart", [&] {
        // vpn_dns_alternative applied, then the process dies before the recheck: the next start finds the record and
        // puts the user's value back.
        const auto path = newFile()->path();
        FakeSettings settings;
        settings.values["dns"] = "https://8.8.8.8/dns-query";
        {
            auto fix = std::make_shared<FakeFix>(settings, "vpn_dns_alternative", "dns", "https://1.1.1.1/dns-query");
            RepairJournal journal({}, {}, {}, std::make_shared<JournalFile>(path));
            journal.record("dns_vpn", fix);
            fix->apply([](bool, const QString &) {});
            // Killed here: no rollback, the journal in memory is gone.
        }
        CHECK(settings.values["dns"] == "https://1.1.1.1/dns-query");
        const auto result = RecoverInterrupted(std::make_shared<JournalFile>(path), access(settings));
        CHECK(result.restored == 1 && result.superseded == 0 && result.failed == 0);
        CHECK(settings.values["dns"] == "https://8.8.8.8/dns-query");
        CHECK(!QFile::exists(path));
        // A second start finds nothing.
        CHECK(!RecoverInterrupted(std::make_shared<JournalFile>(path), access(settings)).any());
    });

    scenario("anInterruptedChangeChangedSinceIsKept", [&] {
        const auto path = newFile()->path();
        FakeSettings settings;
        {
            auto fix = std::make_shared<FakeFix>(settings, "direct_dns_whitelisted", "dns", "77.88.8.8");
            RepairJournal journal({}, {}, {}, std::make_shared<JournalFile>(path));
            journal.record("dns_direct", fix);
            fix->apply([](bool, const QString &) {});
        }
        settings.values["dns"] = "9.9.9.9";
        const auto result = RecoverInterrupted(std::make_shared<JournalFile>(path), access(settings));
        CHECK(result.superseded == 1 && result.restored == 0);
        CHECK(settings.values["dns"] == "9.9.9.9");
        CHECK(!QFile::exists(path));
    });

    scenario("anInterruptedChainIsPutBackInOrder (A -> B -> C)", [&] {
        const auto path = newFile()->path();
        FakeSettings settings;
        settings.values["dns"] = "A";
        {
            RepairJournal journal({}, {}, {}, std::make_shared<JournalFile>(path));
            auto b = std::make_shared<FakeFix>(settings, "direct_dns_whitelisted", "dns", "B");
            journal.record("dns_direct", b);
            b->apply([](bool, const QString &) {});
            auto c = std::make_shared<FakeFix>(settings, "vpn_dns_alternative", "dns", "C");
            journal.record("dns_vpn", c);
            c->apply([](bool, const QString &) {});
        }
        const auto result = RecoverInterrupted(std::make_shared<JournalFile>(path), access(settings));
        CHECK(result.restored == 2);
        CHECK(settings.values["dns"] == "A");
        CHECK((settings.log.mid(settings.log.size() - 2) == QStringList{"recover dns=B", "recover dns=A"}));
    });

    scenario("aFailedRecoveryStaysForTheNextStartAndTheChainWaits", [&] {
        const auto path = newFile()->path();
        FakeSettings settings;
        settings.values["dns"] = "A";
        {
            RepairJournal journal({}, {}, {}, std::make_shared<JournalFile>(path));
            auto b = std::make_shared<FakeFix>(settings, "direct_dns_whitelisted", "dns", "B");
            journal.record("dns_direct", b);
            b->apply([](bool, const QString &) {});
            auto c = std::make_shared<FakeFix>(settings, "vpn_dns_alternative", "dns", "C");
            journal.record("dns_vpn", c);
            c->apply([](bool, const QString &) {});
        }
        bool fails = true;
        auto result = RecoverInterrupted(std::make_shared<JournalFile>(path), access(settings, [&](const QString &) { return fails; }));
        CHECK(result.failed == 2 && result.restored == 0 && result.superseded == 0);
        CHECK(settings.values["dns"] == "C");
        CHECK(JournalFile(path).records().size() == 2);
        fails = false;
        result = RecoverInterrupted(std::make_shared<JournalFile>(path), access(settings));
        CHECK(result.restored == 2);
        CHECK(settings.values["dns"] == "A");
        CHECK(!QFile::exists(path));
    });

    scenario("aKeptFixLeavesTheFileButAStopStillPutsItBack", [&] {
        const auto file = newFile();
        FakeSettings settings;
        auto fix = std::make_shared<FakeFix>(settings, "direct_dns_whitelisted", "dns", "77.88.8.8");
        RepairJournal journal({}, {}, {}, file);
        const auto entry = journal.record("dns_direct", fix);
        fix->apply([](bool, const QString &) {});
        journal.keep(entry);
        CHECK(!QFile::exists(file->path()));
        // A crash now keeps the fix…
        CHECK(!RecoverInterrupted(std::make_shared<JournalFile>(file->path()), access(settings)).any());
        CHECK(settings.values["dns"] == "77.88.8.8");
        // …and the stop of the run still puts it back.
        CHECK(journal.restoreAll().size() == 1);
        CHECK(settings.values["dns"] == "local");
    });

    scenario("aRestoredOrSupersededChangeLeavesTheFile", [&] {
        const auto file = newFile();
        FakeSettings settings;
        RepairJournal journal({}, {}, {}, file);
        auto dns = std::make_shared<FakeFix>(settings, "direct_dns_whitelisted", "dns", "77.88.8.8");
        const auto dnsEntry = journal.record("dns_direct", dns);
        dns->apply([](bool, const QString &) {});
        auto mtu = std::make_shared<FakeFix>(settings, "mtu_lowered", "mtu", "1280");
        journal.record("sites_vpn", mtu);
        mtu->apply([](bool, const QString &) {});
        CHECK(JournalFile(file->path()).records().size() == 2);
        CHECK(journal.restore(dnsEntry));
        CHECK(JournalFile(file->path()).records().size() == 1);
        settings.values["mtu"] = "1400";
        CHECK(journal.restoreAll().size() == 1);
        CHECK(settings.values["mtu"] == "1400");
        CHECK(!QFile::exists(file->path()));
    });

    scenario("anUnrestoredChangeStaysOnDiskUntilTheRetry", [&] {
        const auto file = newFile();
        FakeSettings settings;
        auto fix = std::make_shared<FakeFix>(settings, "direct_dns_whitelisted", "dns", "77.88.8.8", 1);
        RepairJournal journal({}, {}, {}, file);
        journal.record("dns_direct", fix);
        fix->apply([](bool, const QString &) {});
        CHECK(journal.restoreAll().isEmpty());
        UnrestoredChanges carry({}, {}, {}, file);
        carry.keep(journal, std::make_shared<FakeSettler>());
        // Closed before the retry: the next start would put it back.
        CHECK(JournalFile(file->path()).records().size() == 1);
        carry.retry();
        CHECK(settings.values["dns"] == "local");
        CHECK(!QFile::exists(file->path()));
    });

    scenario("aChangeThatCannotBeWrittenToDiskIsNotMade", [&] {
        const auto file = std::make_shared<JournalFile>(dir.filePath("missing-dir/journal.json"));
        FakeSettings settings;
        auto fix = std::make_shared<FakeFix>(settings, "direct_dns_whitelisted", "dns", "77.88.8.8");
        RepairJournal journal({}, {}, {}, file);
        CHECK(journal.record("dns_direct", fix) == nullptr);
        CHECK(journal.applied().isEmpty());
    });

    scenario("aProviderUpdateIsNotOnDisk", [&] {
        const auto file = newFile();
        RepairJournal journal({}, {}, {}, file);
        RepairJournal::Options update;
        update.reversible = false;
        journal.record("subscription", "subscription_updated", update, [](QString *) { return true; });
        CHECK(!QFile::exists(file->path()));
    });

    scenario("aDamagedFileIsSetAsideAndAnUnknownSettingDropped", [&] {
        const auto path = newFile()->path();
        {
            QFile f(path);
            CHECK(f.open(QIODevice::WriteOnly));
            f.write("{not json");
        }
        FakeSettings settings;
        CHECK(!RecoverInterrupted(std::make_shared<JournalFile>(path), access(settings)).any());
        CHECK(QFile::exists(path + ".damaged"));
        const auto file = std::make_shared<JournalFile>(path);
        file->add({"x", "dns_direct", "direct_dns_whitelisted", "dns_direct", "no_such_setting", "a", "b", 0});
        const auto result = RecoverInterrupted(std::make_shared<JournalFile>(path), access(settings));
        CHECK(result.dropped == 1);
        CHECK(!QFile::exists(path));
    });

    scenario("aCarriedChangeLeavesTheFileOfItsRun", [&] {
        // The carry has no file of its own: the retry still removes the record where the run wrote it, so a later kept
        // fix of the same value is not put back at the next start.
        const auto file = newFile();
        FakeSettings settings;
        auto fix = std::make_shared<FakeFix>(settings, "direct_dns_whitelisted", "dns", "77.88.8.8", 1);
        RepairJournal journal({}, {}, {}, file);
        journal.record("dns_direct", fix);
        fix->apply([](bool, const QString &) {});
        journal.restoreAll();
        UnrestoredChanges carry;
        carry.keep(journal, std::make_shared<FakeSettler>());
        carry.retry();
        CHECK(settings.values["dns"] == "local");
        CHECK(!QFile::exists(file->path()));
    });

    scenario("aNewerFormatIsLeftAlone", [&] {
        const auto path = newFile()->path();
        const QByteArray newer = R"({"version": 99, "changes": [{"id": "x"}]})";
        {
            QFile f(path);
            CHECK(f.open(QIODevice::WriteOnly));
            f.write(newer);
        }
        FakeSettings settings;
        CHECK(!RecoverInterrupted(std::make_shared<JournalFile>(path), access(settings)).any());
        auto fix = std::make_shared<FakeFix>(settings, "direct_dns_whitelisted", "dns", "77.88.8.8");
        RepairJournal journal({}, {}, {}, std::make_shared<JournalFile>(path));
        // Not on disk, not made.
        CHECK(journal.record("dns_direct", fix) == nullptr);
        QFile f(path);
        CHECK(f.open(QIODevice::ReadOnly) && f.readAll() == newer);
    });

    std::printf("%s: %d scenario(s) failed\n", g_failures == 0 ? "OK" : "FAILED", g_failures);
    return g_failures == 0 ? 0 : 1;
}
