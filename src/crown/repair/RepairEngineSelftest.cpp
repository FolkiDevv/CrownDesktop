// The self-test of the run of «Починка» (#94): the engine scenarios of T/repair/RepairEngineTest.kt and
// T/repair/RepairRollbackTest.kt of Crown for Android that the desktop engine (RepairEngine) keeps, over a fake core and
// fake fixes. The plan's skips are the core's on the desktop (CrownRepairCheck), so the fake core answers them here. A
// target of its own, built on demand: `cmake --build build --target crown_repair_engine_selftest`, then run
// build/crown_repair_engine_selftest. Exit code 0 when every scenario passes.

#include <cstdio>
#include <map>
#include <thread>

#include <QCoreApplication>
#include <QFile>
#include <QTemporaryDir>

#include "src/crown/repair/RepairEngine.h"

using namespace Crown::Repair;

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

    const QStringList kOrder{"internet", "whitelists", "clock", "other_vpn", "service", "proxy_port", "firewall", "dns_direct",
                             "subscription", "servers", "dns_vpn", "sites_vpn", "ru_direct"};

    StepResult result(const QString &status, const QStringList &findings = {}) {
        StepResult r;
        r.status = status;
        r.findings = findings;
        return r;
    }

    StepResult ok() { return result(Status::Ok); }
    StepResult fail(const QString &finding) { return result(Status::Fail, {finding}); }

    // The app's settings, as the fixes change them; log records every change and rollback in order.
    struct FakeSettings {
        std::map<QString, QString> values{{"dns", "local"}, {"mtu", "9000"}, {"server", "1"}, {"vpn", "off"}};
        QStringList log;
    };

    class FakeFix : public RepairFix {
    public:
        FakeFix(FakeSettings &settings, QString kind, QString key, QString value)
            : m_settings(settings), m_kind(std::move(kind)), m_key(std::move(key)), m_value(std::move(value)), m_before(settings.values[m_key]) {}

        QString kind() const override { return m_kind; }
        std::optional<FixChange> change() const override {
            if (!reversibleFix) return std::nullopt;
            return FixChange{m_key, m_before, m_value};
        }
        void apply(const ApplyDone &done) override {
            m_settings.values[m_key] = m_value;
            m_settings.log += QStringLiteral("apply %1=%2").arg(m_key, m_value);
            done(applies, applies ? QString() : QStringLiteral("did not apply"));
        }
        bool stillApplied() const override { return m_settings.values[m_key] == m_value; }
        bool restore(QString *error) override {
            if (failingRestores-- > 0) {
                *error = QStringLiteral("cannot write");
                return false;
            }
            if (!reversibleFix) return true;
            m_settings.values[m_key] = m_before;
            m_settings.log += QStringLiteral("restore %1=%2").arg(m_key, m_before);
            return true;
        }
        bool reversible() const override { return reversibleFix; }
        bool hasRecheck() const override { return light.has_value(); }
        void recheck(const std::function<void(const RecheckResult &)> &done) override { done(light.value_or(RecheckResult{})); }

        bool applies = true;
        int failingRestores = 0;
        bool reversibleFix = true;
        std::optional<RecheckResult> light;

    private:
        FakeSettings &m_settings;
        QString m_kind, m_key, m_value, m_before;
    };

    // The core and the client's checks in one: a step answers by rule (the default ok), and the fixes by step.
    class FakeChecks : public RepairChecks {
    public:
        using Rule = std::function<StepResult(const Done &done, const QDeadlineTimer &deadline)>;
        using FixesRule = std::function<std::optional<QList<std::shared_ptr<RepairFix>>>(const StepResult &)>;

        QMap<QString, Rule> rules;
        QMap<QString, FixesRule> fixes;
        QStringList ran;
        QMap<QString, QStringList> seen;
        int settles = 0;
        int waitingSettles = 0;
        std::function<void()> onSettle;

        StepResult run(const QString &step, const Done &done, const QDeadlineTimer &deadline) override {
            ran << step;
            QStringList before;
            for (const auto &r : done) before << r.step;
            seen.insert(step, before);
            const auto rule = rules.value(step);
            return rule ? rule(done, deadline) : ok();
        }

        std::optional<QList<std::shared_ptr<RepairFix>>> fixesFor(const QString &step, const StepResult &r, const Done &) override {
            const auto rule = fixes.value(step);
            if (!rule) return QList<std::shared_ptr<RepairFix>>{};
            return rule(r);
        }

        bool apply(const std::shared_ptr<RepairFix> &fix, const QDeadlineTimer &, QString *error) override {
            bool result = false;
            fix->apply([&](bool applied, const QString &why) {
                result = applied;
                if (error != nullptr) *error = why;
            });
            return result;
        }

        std::optional<RecheckResult> recheck(const std::shared_ptr<RepairFix> &fix, const QDeadlineTimer &) override {
            if (!fix->hasRecheck()) return std::nullopt;
            std::optional<RecheckResult> out;
            fix->recheck([&](const RecheckResult &r) { out = r; });
            return out;
        }

        void settle(bool wait, const QDeadlineTimer &) override {
            ++settles;
            if (wait) ++waitingSettles;
            if (onSettle) onSettle();
        }
    };

    // The fake core's plan rule for the checks through the VPN: skipped while «Доступность серверов» did not pass.
    FakeChecks::Rule throughVpn(const FakeChecks::Rule &then) {
        return [then](const Done &done, const QDeadlineTimer &deadline) {
            const auto *servers = FindResult(done, "servers");
            if (servers != nullptr && !servers->passed()) return StepResult::Skipped("no_working_server");
            return then ? then(done, deadline) : ok();
        };
    }

    struct Run {
        RepairProgress progress;
        QList<RepairProgress> published;
    };

    Run runEngine(FakeChecks &checks, RepairJournal &journal, const std::shared_ptr<StopSignal> &stop = {}, RepairEngine::Now now = {},
                  RepairEngine::Timeout timeout = {}) {
        Run run;
        RepairEngine engine(checks, journal, stop, std::move(now), std::move(timeout));
        run.progress = engine.run(kOrder, [&](const RepairProgress &p) { run.published << p; });
        return run;
    }

    Run runEngine(FakeChecks &checks) {
        RepairJournal journal;
        return runEngine(checks, journal);
    }

    // A fix offered once per step and kind, like the client's.
    FakeChecks::FixesRule offer(const QList<std::shared_ptr<FakeFix>> &list) {
        return [list](const StepResult &) {
            QList<std::shared_ptr<RepairFix>> out;
            for (const auto &f : list) out << f;
            return std::optional(out);
        };
    }
} // namespace

int main(int argc, char **argv) {
    QCoreApplication app(argc, argv);
    QTemporaryDir dir;
    int files = 0;
    const auto newFile = [&] { return std::make_shared<JournalFile>(dir.filePath(QStringLiteral("journal-%1.json").arg(++files))); };

    scenario("runsEveryCheckInOrderWithTheEarlierResults", [&] {
        FakeChecks checks;
        const auto run = runEngine(checks);
        CHECK(checks.ran == kOrder);
        for (int i = 0; i < kOrder.size(); i++) CHECK(checks.seen.value(kOrder[i]) == kOrder.mid(0, i));
        CHECK(!run.progress.stopped);
        CHECK(run.progress.results.size() == kOrder.size());
        for (const auto &r : run.progress.results) CHECK(r.status == Status::Ok);
    });

    scenario("publishesTheRunningCheckAndThenItsResult", [&] {
        FakeChecks checks;
        const auto run = runEngine(checks);
        // Initial, then for each check: running, done.
        CHECK(run.published.size() == 1 + 2 * kOrder.size());
        CHECK(run.published.first().current.isEmpty() && run.published.first().results.isEmpty());
        CHECK(run.published[1].current == "internet" && run.published[1].results.isEmpty());
        CHECK(run.published[2].current.isEmpty() && run.published[2].results.size() == 1);
        CHECK(run.published.last().results.size() == kOrder.size());
    });

    scenario("aSkipOfTheCoreIsNoErrorAndTheRunGoesOn", [&] {
        FakeChecks checks;
        checks.rules["servers"] = [](const Done &, const QDeadlineTimer &) { return fail("no_server_answers"); };
        checks.rules["dns_vpn"] = throughVpn({});
        checks.rules["sites_vpn"] = throughVpn({});
        const auto results = runEngine(checks).progress.results;
        CHECK(results["dns_vpn"].skip == "no_working_server");
        CHECK(results["sites_vpn"].skip == "no_working_server");
        CHECK(results["ru_direct"].status == Status::Ok);
    });

    scenario("aCheckOverItsTimeLimitIsNotChecked", [&] {
        FakeChecks checks;
        checks.rules["subscription"] = [](const Done &, const QDeadlineTimer &deadline) {
            while (!deadline.hasExpired()) std::this_thread::sleep_for(std::chrono::milliseconds(5));
            return ok();
        };
        RepairJournal journal;
        const auto results = runEngine(checks, journal, {}, {}, [](const QString &) { return 50; }).progress.results;
        CHECK(results["subscription"].status == Status::Skipped);
        CHECK(results["subscription"].skip == Skip::TimedOut);
        CHECK(results["servers"].status == Status::Ok);
    });

    scenario("stopEndsTheRunAndMarksTheRestStopped", [&] {
        FakeChecks checks;
        const auto stop = std::make_shared<StopSignal>();
        checks.rules["servers"] = [stop](const Done &, const QDeadlineTimer &) {
            // The user presses «Остановить» while the servers are tested; the check gives up at once.
            std::thread([stop] { stop->stop(); }).detach();
            while (!stop->sleep(1000)) {
            }
            return ok();
        };
        RepairJournal journal;
        const auto run = runEngine(checks, journal, stop);
        CHECK(run.progress.stopped);
        CHECK(checks.ran.last() == "servers");
        CHECK(run.progress.results.size() == kOrder.size());
        CHECK(run.progress.results["subscription"].status == Status::Ok);
        for (const QString step : {"servers", "dns_vpn", "sites_vpn", "ru_direct"}) {
            CHECK(run.progress.results[step].skip == Skip::Stopped);
        }
        // Nothing was changed: no rollback to show.
        for (const auto &p : run.published) CHECK(!p.undoing);
        CHECK(checks.settles == 0);
    });

    scenario("recordsWhenAndHowLongEachCheckRan", [&] {
        qint64 clock = 1000;
        FakeChecks checks;
        for (const auto &step : kOrder) {
            checks.rules[step] = [&clock](const Done &, const QDeadlineTimer &) {
                clock += 10;
                return ok();
            };
        }
        RepairJournal journal;
        const auto results = runEngine(checks, journal, {}, [&clock] { return clock; }).progress.results;
        CHECK(results["internet"].startedAtMs == 1000);
        CHECK(results["internet"].elapsedMs == 10);
        CHECK(results["whitelists"].startedAtMs == 1010);
    });

    scenario("aFixThatHelpsMarksTheCheckFixedAndStays", [&] {
        FakeSettings settings;
        FakeChecks checks;
        auto fix = std::make_shared<FakeFix>(settings, "direct_dns_whitelisted", "dns", "77.88.8.8");
        checks.rules["dns_direct"] = [&settings](const Done &, const QDeadlineTimer &) {
            return settings.values["dns"] == "77.88.8.8" ? ok() : fail("dns_no_answer");
        };
        checks.fixes["dns_direct"] = offer({fix});
        const auto file = newFile();
        RepairJournal journal({}, {}, {}, file);
        const auto results = runEngine(checks, journal).progress.results;
        CHECK(results["dns_direct"].status == Status::Fixed);
        CHECK(results["dns_direct"].fix == "direct_dns_whitelisted");
        CHECK(results["dns_direct"].findings == QStringList{"dns_no_answer"});
        CHECK(results["dns_direct"].fixChange.has_value() && results["dns_direct"].fixChange->before == "local");
        CHECK(settings.values["dns"] == "77.88.8.8");
        // Kept: a later crash does not put it back.
        CHECK(file->records().isEmpty());
    });

    scenario("aFixThatDoesNotHelpIsPutBackBeforeTheNextOneIsTried", [&] {
        FakeSettings settings;
        FakeChecks checks;
        auto first = std::make_shared<FakeFix>(settings, "vpn_dns_alternative", "dns", "1.1.1.1");
        auto second = std::make_shared<FakeFix>(settings, "mtu_lowered", "mtu", "1280");
        checks.rules["sites_vpn"] = [&settings](const Done &, const QDeadlineTimer &) {
            // Only the MTU helps, and only with the DNS as it was.
            return settings.values["mtu"] == "1280" && settings.values["dns"] == "local" ? ok() : fail("vpn_sites_down");
        };
        checks.fixes["sites_vpn"] = offer({first, second});
        const auto results = runEngine(checks).progress.results;
        CHECK(settings.log == QStringList({"apply dns=1.1.1.1", "restore dns=local", "apply mtu=1280"}));
        CHECK(results["sites_vpn"].status == Status::Fixed);
        CHECK(results["sites_vpn"].fix == "mtu_lowered");
        CHECK(results["sites_vpn"].rolledBack == QStringList{"vpn_dns_alternative"});
        CHECK(checks.waitingSettles == 1);
    });

    scenario("whenNoFixHelpsEverySettingIsBackAndTheCheckStaysFailed", [&] {
        FakeSettings settings;
        FakeChecks checks;
        auto first = std::make_shared<FakeFix>(settings, "vpn_dns_alternative", "dns", "1.1.1.1");
        auto second = std::make_shared<FakeFix>(settings, "mtu_lowered", "mtu", "1280");
        checks.rules["sites_vpn"] = [](const Done &, const QDeadlineTimer &) { return fail("vpn_sites_down"); };
        checks.fixes["sites_vpn"] = offer({first, second});
        const auto file = newFile();
        RepairJournal journal({}, {}, {}, file);
        const auto results = runEngine(checks, journal).progress.results;
        CHECK(results["sites_vpn"].status == Status::Fail);
        CHECK(results["sites_vpn"].rolledBack == QStringList({"vpn_dns_alternative", "mtu_lowered"}));
        CHECK(settings.values["dns"] == "local" && settings.values["mtu"] == "9000");
        CHECK(journal.applied().isEmpty());
        CHECK(file->records().isEmpty());
    });

    scenario("aFixThatFailsToApplyIsPutBack", [&] {
        FakeSettings settings;
        FakeChecks checks;
        auto fix = std::make_shared<FakeFix>(settings, "port_changed", "port", "20811");
        fix->applies = false;
        checks.rules["proxy_port"] = [](const Done &, const QDeadlineTimer &) { return fail("port_busy"); };
        checks.fixes["proxy_port"] = offer({fix});
        const auto results = runEngine(checks).progress.results;
        CHECK(results["proxy_port"].status == Status::Fail);
        CHECK(results["proxy_port"].rolledBack == QStringList{"port_changed"});
        CHECK(settings.log.last() == "restore port=");
    });

    scenario("stopPutsBackEveryChangeNewestFirstIncludingTheFixesThatHelped", [&] {
        FakeSettings settings;
        FakeChecks checks;
        const auto stop = std::make_shared<StopSignal>();
        auto dns = std::make_shared<FakeFix>(settings, "direct_dns_whitelisted", "dns", "77.88.8.8");
        auto server = std::make_shared<FakeFix>(settings, "switched_server", "server", "2");
        checks.rules["dns_direct"] = [&settings](const Done &, const QDeadlineTimer &) {
            return settings.values["dns"] == "77.88.8.8" ? ok() : fail("dns_no_answer");
        };
        checks.fixes["dns_direct"] = offer({dns});
        checks.rules["servers"] = [&settings, stop](const Done &, const QDeadlineTimer &) {
            StepResult r = settings.values["server"] == "2" ? ok() : result(Status::Warn, {"current_server_down"});
            r.servers = ServersFound{.total = 2, .answering = 1, .chosenId = 2, .currentAnswers = settings.values["server"] == "2"};
            return r;
        };
        checks.fixes["servers"] = offer({server});
        // «Остановить» on the check after the servers were fixed.
        checks.rules["dns_vpn"] = [stop](const Done &, const QDeadlineTimer &) {
            stop->stop();
            return ok();
        };
        const auto file = newFile();
        RepairJournal journal({}, {}, {}, file);
        const auto run = runEngine(checks, journal, stop);
        CHECK(run.progress.stopped);
        CHECK(settings.log.mid(2) == QStringList({"restore server=1", "restore dns=local"}));
        // The rows the fixes acted on show what they found again, and that the fix was undone.
        const auto servers = run.progress.results["servers"];
        CHECK(servers.status == Status::Warn);
        CHECK(servers.fix.isEmpty() && servers.undoneFix == "switched_server");
        CHECK(servers.servers.has_value() && !servers.servers->currentAnswers);
        CHECK(run.progress.results["dns_direct"].status == Status::Fail);
        CHECK(run.progress.results["dns_direct"].undoneFix == "direct_dns_whitelisted");
        CHECK(run.progress.results["dns_vpn"].skip == Skip::Stopped);
        bool undoing = false;
        for (const auto &p : run.published) undoing = undoing || p.undoing;
        CHECK(undoing && !run.published.last().undoing);
        CHECK(checks.settles >= 1);
        CHECK(file->records().isEmpty());
    });

    scenario("aStopUndoesOnlyFixesItReversedNotProviderContent", [&] {
        FakeSettings settings;
        FakeChecks checks;
        const auto stop = std::make_shared<StopSignal>();
        auto update = std::make_shared<FakeFix>(settings, "subscription_updated", "subscription", "new");
        update->reversibleFix = false;
        checks.rules["subscription"] = [&settings](const Done &, const QDeadlineTimer &) {
            return settings.values["subscription"] == "new" ? ok() : fail("subscription_expired");
        };
        checks.fixes["subscription"] = offer({update});
        checks.rules["servers"] = [stop](const Done &, const QDeadlineTimer &) {
            stop->stop();
            return ok();
        };
        RepairJournal journal;
        const auto run = runEngine(checks, journal, stop);
        CHECK(run.progress.results["subscription"].status == Status::Fixed);
        CHECK(run.progress.results["subscription"].undoneFix.isEmpty());
        CHECK(settings.values["subscription"] == "new");
    });

    scenario("theVpnStartedForTheChecksStaysWhenTheSitesOpen", [&] {
        FakeSettings settings;
        FakeChecks checks;
        RepairJournal journal;
        checks.rules["sites_vpn"] = [&](const Done &, const QDeadlineTimer &) {
            settings.values["vpn"] = "on";
            RepairJournal::Options o;
            o.keepIf = "sites_vpn";
            o.retriable = false;
            journal.record("sites_vpn", {}, o, [&](QString *) {
                settings.values["vpn"] = "off";
                return true;
            });
            return ok();
        };
        runEngine(checks, journal);
        CHECK(settings.values["vpn"] == "on");
    });

    scenario("theVpnStartedForTheChecksIsStoppedWhenTheSitesStillFail", [&] {
        FakeSettings settings;
        FakeChecks checks;
        RepairJournal journal;
        checks.rules["dns_vpn"] = [&](const Done &, const QDeadlineTimer &) {
            settings.values["vpn"] = "on";
            RepairJournal::Options o;
            o.keepIf = "sites_vpn";
            o.retriable = false;
            journal.record("dns_vpn", {}, o, [&](QString *) {
                settings.values["vpn"] = "off";
                return true;
            });
            return ok();
        };
        checks.rules["sites_vpn"] = [](const Done &, const QDeadlineTimer &) { return fail("vpn_sites_down"); };
        const auto results = runEngine(checks, journal).progress.results;
        CHECK(settings.values["vpn"] == "off");
        CHECK(results["dns_vpn"].status == Status::Ok);
        CHECK(results["sites_vpn"].status == Status::Fail);
        CHECK(checks.waitingSettles == 1);
    });

    scenario("anUpdateThatLeavesTheSelectedServerDownIsFollowedByTheSwitch", [&] {
        FakeSettings settings;
        FakeChecks checks;
        auto update = std::make_shared<FakeFix>(settings, "subscription_updated", "subscription", "new");
        update->reversibleFix = false;
        auto server = std::make_shared<FakeFix>(settings, "switched_server", "server", "2");
        server->light = RecheckResult{true, {}};
        checks.rules["servers"] = [&settings](const Done &, const QDeadlineTimer &) {
            if (settings.values["subscription"] != "new") {
                StepResult r = fail("no_server_answers");
                r.servers = ServersFound{.total = 2};
                return r;
            }
            StepResult r = result(Status::Warn, {"current_server_down"});
            r.servers = ServersFound{.total = 3, .answering = 1, .chosenId = 2};
            return r;
        };
        checks.fixes["servers"] = [&](const StepResult &r) {
            QList<std::shared_ptr<RepairFix>> out;
            if (r.has("no_server_answers")) out << update;
            if (r.has("current_server_down")) out << server;
            return std::optional(out);
        };
        const auto servers = runEngine(checks).progress.results["servers"];
        CHECK(servers.status == Status::Fixed);
        CHECK(servers.fix == "switched_server");
        CHECK(servers.findings == QStringList{"current_server_down"});
        // A light recheck brings no servers: the summary of the warning it acted on stays.
        CHECK(servers.servers.has_value() && servers.servers->total == 3);
    });

    scenario("aWarningWithoutAFollowUpThatStillSaysTheProblemIsNoFix", [&] {
        FakeSettings settings;
        FakeChecks checks;
        auto update = std::make_shared<FakeFix>(settings, "subscription_updated", "subscription", "new");
        update->reversibleFix = false;
        checks.rules["servers"] = [&settings](const Done &, const QDeadlineTimer &) {
            return settings.values["subscription"] != "new" ? fail("no_server_answers") : result(Status::Warn, {"current_server_down"});
        };
        checks.fixes["servers"] = [&](const StepResult &r) {
            QList<std::shared_ptr<RepairFix>> out;
            if (r.has("no_server_answers")) out << update;
            return std::optional(out);
        };
        const auto servers = runEngine(checks).progress.results["servers"];
        CHECK(servers.status == Status::Warn);
        CHECK(servers.fix.isEmpty());
        CHECK(settings.values["subscription"] == "new");
    });

    scenario("aFailedLookupOfTheFollowUpFixesLeavesTheWarning", [&] {
        FakeSettings settings;
        FakeChecks checks;
        auto update = std::make_shared<FakeFix>(settings, "subscription_updated", "subscription", "new");
        update->reversibleFix = false;
        checks.rules["servers"] = [&settings](const Done &, const QDeadlineTimer &) {
            return settings.values["subscription"] != "new" ? fail("no_server_answers") : result(Status::Warn, {"current_server_down"});
        };
        checks.fixes["servers"] = [&](const StepResult &r) -> std::optional<QList<std::shared_ptr<RepairFix>>> {
            if (r.has("no_server_answers")) return QList<std::shared_ptr<RepairFix>>{update};
            return std::nullopt;
        };
        const auto servers = runEngine(checks).progress.results["servers"];
        CHECK(servers.status == Status::Warn);
        CHECK(servers.has("current_server_down"));
    });

    scenario("aFixedCheckCarriesTheServersOfItsRecheck", [&] {
        FakeSettings settings;
        FakeChecks checks;
        auto update = std::make_shared<FakeFix>(settings, "subscription_updated", "subscription", "new");
        update->reversibleFix = false;
        checks.rules["servers"] = [&settings](const Done &, const QDeadlineTimer &) {
            StepResult r = settings.values["subscription"] == "new" ? ok() : fail("no_server_answers");
            r.servers = ServersFound{.total = settings.values["subscription"] == "new" ? 5 : 1, .answering = 0};
            return r;
        };
        checks.fixes["servers"] = offer({update});
        const auto servers = runEngine(checks).progress.results["servers"];
        CHECK(servers.status == Status::Fixed);
        CHECK(servers.servers.has_value() && servers.servers->total == 5);
    });

    scenario("aChangeThatCannotBePutBackStopsFurtherFixesOfTheCheck", [&] {
        FakeSettings settings;
        FakeChecks checks;
        auto first = std::make_shared<FakeFix>(settings, "vpn_dns_alternative", "dns", "1.1.1.1");
        // Twice in the fix loop, once more when the check ends failed.
        first->failingRestores = 3;
        auto second = std::make_shared<FakeFix>(settings, "mtu_lowered", "mtu", "1280");
        checks.rules["sites_vpn"] = [](const Done &, const QDeadlineTimer &) { return fail("vpn_sites_down"); };
        checks.fixes["sites_vpn"] = offer({first, second});
        RepairJournal journal;
        const auto sites = runEngine(checks, journal).progress.results["sites_vpn"];
        CHECK(sites.status == Status::Fail);
        CHECK(sites.note.contains("vpn_dns_alternative"));
        CHECK(settings.values["mtu"] == "9000");
        // Still in effect, to be tried again by a later run.
        CHECK(journal.unrestored().size() == 1);
    });

    scenario("aFinishedRunKeepsItsFixesAndLeavesTheFileEmpty", [&] {
        FakeSettings settings;
        FakeChecks checks;
        const auto file = newFile();
        RepairJournal journal({}, {}, {}, file);
        checks.rules["servers"] = [&](const Done &, const QDeadlineTimer &) {
            // The server chosen for the checks, persisted while the run goes on.
            RepairJournal::Options o;
            o.keepIf = "sites_vpn";
            o.persist = RepairJournal::Persist{"server", "1", "2"};
            journal.record("servers", {}, o, [](QString *) { return true; });
            CHECK(file->records().size() == 1);
            return ok();
        };
        runEngine(checks, journal);
        CHECK(file->records().isEmpty());
        CHECK(!QFile::exists(file->path()));
    });

    scenario("aChangeAFinishedRunCouldNotPutBackKeepsItsRecord", [&] {
        FakeSettings settings;
        FakeChecks checks;
        const auto file = newFile();
        RepairJournal journal({}, {}, {}, file);
        checks.rules["servers"] = [&](const Done &, const QDeadlineTimer &) {
            // The server chosen for the VPN raised for the checks; its rollback fails when «Сайты через VPN» fails.
            RepairJournal::Options o;
            o.keepIf = "sites_vpn";
            o.persist = RepairJournal::Persist{"server", "1", "2"};
            journal.record("servers", {}, o, [](QString *error) {
                *error = QStringLiteral("cannot write");
                return false;
            });
            return ok();
        };
        checks.rules["sites_vpn"] = [](const Done &, const QDeadlineTimer &) { return fail("vpn_sites_down"); };
        runEngine(checks, journal);
        CHECK(journal.unrestored().size() == 1);
        // Still in effect: a restart before the next run puts it back from the file.
        CHECK(file->records().size() == 1);
    });

    std::printf("%s: %d scenario(s) failed\n", g_failures == 0 ? "OK" : "FAILED", g_failures);
    return g_failures == 0 ? 0 : 1;
}
