#include "src/crown/ui/repair/RepairDemo.h"

#include <QTimer>

#include "src/crown/ui/repair/RepairPage.h"
#include "src/crown/ui/widgets/Overlays.h"

namespace {

    using Crown::Repair::ServersSummary;
    using Crown::Repair::StepRow;

    StepRow crownDemoRow(const char *step, const char *status, const QStringList &findings = {}, const QMap<QString, qint64> &values = {}) {
        return StepRow{.step = QLatin1String(step), .status = QLatin1String(status), .findings = findings, .values = values};
    }

    StepRow crownDemoSkipped(const char *step, const char *reason) {
        return StepRow{.step = QLatin1String(step), .status = QStringLiteral("skipped"), .skip = QLatin1String(reason)};
    }

    StepRow crownDemoServers(const char *status, const QStringList &findings, int total, int answering, bool currentAnswers) {
        auto row = crownDemoRow("servers", status, findings);
        row.servers = ServersSummary{.total = total, .answering = answering, .chosen = answering > 0, .currentAnswers = currentAnswers};
        return row;
    }

    QMap<QString, qint64> crownDemoReached(int reached, int asked) {
        return {{QStringLiteral("reached"), reached}, {QStringLiteral("asked"), asked}};
    }

    // How long a check of the demonstration takes: the server tests are the long ones, as in a real run.
    int crownDemoStepMs(const QString &step) {
        if (step == QLatin1String("servers")) return 1600;
        if (step == QLatin1String("sites_vpn") || step == QLatin1String("dns_vpn")) return 900;
        return 450;
    }

}

namespace Crown::Ui {

    bool RepairDemo::Requested() {
        return !qEnvironmentVariable("CROWN_REPAIR_DEMO").isEmpty();
    }

    RepairDemo *RepairDemo::Attach(RepairPage *page, bool marked) {
        return new RepairDemo(page, marked);
    }

    RepairDemo::RepairDemo(RepairPage *page, bool marked) : QObject(page), m_page(page), m_timer(new QTimer(this)), m_scenarios(Scenarios()) {
        m_timer->setSingleShot(true);
        connect(m_timer, &QTimer::timeout, this, &RepairDemo::advance);
        connect(page, &RepairPage::startRequested, this, &RepairDemo::start);
        connect(page, &RepairPage::stopRequested, this, &RepairDemo::stop);
        connect(page, &RepairPage::exportRequested, this, [this] {
            Snackbar::Show(m_page, tr("This is a demonstration: the report is not saved"));
        });
        page->setDemonstration(true);
        if (marked) page->setNote(tr("Demonstration: the real checks come in the next version of Crown."));
        // A pinned outcome: "fixed", "cause_found", "unknown".
        const QString pinned = qEnvironmentVariable("CROWN_REPAIR_DEMO");
        for (int i = 0; i < m_scenarios.size(); i++) {
            if (m_scenarios[i].verdict.kind == pinned) {
                const auto scenario = m_scenarios[i];
                m_scenarios = {scenario};
                break;
            }
        }
        m_model = page->model();
    }

    QList<RepairDemo::Scenario> RepairDemo::Scenarios() {
        const auto ok = [](const char *step) { return crownDemoRow(step, "ok"); };
        QList<Scenario> scenarios;

        // «Исправили сами»: the TUN service was stopped, the run started it.
        Scenario fixed;
        auto service = crownDemoRow("service", "fixed", {QStringLiteral("service_stopped")});
        service.fix = QStringLiteral("service_started");
        fixed.results = {
            crownDemoRow("internet", "ok", {}, crownDemoReached(4, 4)),
            crownDemoRow("whitelists", "ok", {QStringLiteral("no_whitelists")}),
            ok("clock"),
            ok("other_vpn"),
            service,
            ok("proxy_port"),
            ok("firewall"),
            ok("dns_direct"),
            ok("subscription"),
            crownDemoServers("ok", {}, 12, 11, true),
            ok("dns_vpn"),
            crownDemoRow("sites_vpn", "ok", {}, {{QStringLiteral("latency_ms"), 182}}),
            crownDemoRow("ru_direct", "ok", {}, crownDemoReached(5, 5)),
        };
        fixed.verdict = Repair::Verdict{.kind = QStringLiteral("fixed"), .fixes = {{QStringLiteral("service"), QStringLiteral("service_started")}}};
        scenarios << fixed;

        // «Причина найдена»: the clock is 7 minutes slow, so no server answers and the checks through VPN do not run.
        Scenario cause;
        cause.results = {
            crownDemoRow("internet", "ok", {}, crownDemoReached(4, 4)),
            crownDemoRow("whitelists", "ok", {QStringLiteral("no_whitelists")}),
            crownDemoRow("clock", "fail", {QStringLiteral("clock_off")}, {{QStringLiteral("clock_offset_s"), -420}}),
            ok("other_vpn"),
            ok("service"),
            ok("proxy_port"),
            ok("firewall"),
            ok("dns_direct"),
            crownDemoRow("subscription", "warn", {QStringLiteral("subscription_ends_soon")}, {{QStringLiteral("days_left"), 3}}),
            crownDemoServers("fail", {QStringLiteral("no_server_answers")}, 12, 0, false),
            crownDemoSkipped("dns_vpn", "no_working_server"),
            crownDemoSkipped("sites_vpn", "no_working_server"),
            crownDemoRow("ru_direct", "ok", {}, crownDemoReached(5, 5)),
        };
        cause.verdict = Repair::Verdict{.kind = QStringLiteral("cause_found"), .cause = QStringLiteral("clock")};
        scenarios << cause;

        // «Причину определить не удалось»: servers answer, sites do not open through VPN, and another program's proxy.
        Scenario unknown;
        unknown.results = {
            crownDemoRow("internet", "ok", {}, crownDemoReached(4, 4)),
            crownDemoRow("whitelists", "ok", {QStringLiteral("no_whitelists")}),
            ok("clock"),
            ok("other_vpn"),
            ok("service"),
            crownDemoRow("proxy_port", "warn", {QStringLiteral("foreign_proxy")}),
            ok("firewall"),
            ok("dns_direct"),
            ok("subscription"),
            crownDemoServers("ok", {}, 12, 12, true),
            ok("dns_vpn"),
            crownDemoRow("sites_vpn", "fail", {QStringLiteral("vpn_sites_down")}),
            crownDemoRow("ru_direct", "ok", {}, crownDemoReached(5, 5)),
        };
        unknown.verdict = Repair::Verdict{.kind = QStringLiteral("unknown"), .nothingFound = false};
        scenarios << unknown;
        return scenarios;
    }

    void RepairDemo::start() {
        if (m_model.running || m_scenarios.isEmpty()) return;
        m_scenario = m_scenarios[m_next % m_scenarios.size()];
        m_next++;
        m_model = {};
        for (const auto &row : std::as_const(m_scenario.results)) m_model.steps << StepRow{.step = row.step};
        m_model.running = true;
        m_step = 0;
        m_model.current = m_model.steps.first().step;
        publish();
        m_timer->start(crownDemoStepMs(m_model.current));
    }

    void RepairDemo::advance() {
        if (!m_model.running || m_model.undoing || m_step < 0 || m_step >= m_model.steps.size()) return;
        m_model.steps[m_step] = m_scenario.results[m_step];
        m_step++;
        if (m_step < m_model.steps.size()) {
            m_model.current = m_model.steps[m_step].step;
            publish();
            m_timer->start(crownDemoStepMs(m_model.current));
            return;
        }
        m_model.current.clear();
        m_model.running = false;
        m_model.verdict = m_scenario.verdict;
        publish();
    }

    void RepairDemo::stop() {
        if (!m_model.running || m_model.undoing) return;
        m_timer->stop();
        bool undone = false;
        for (int i = 0; i < m_model.steps.size(); i++) {
            auto &row = m_model.steps[i];
            if (i >= m_step) {
                row = StepRow{.step = row.step, .status = QStringLiteral("skipped"), .skip = QStringLiteral("stopped")};
            } else if (row.status == QLatin1String("fixed")) {
                // The fix is put back: the status is the one before it.
                row.status = QStringLiteral("fail");
                row.undoneFix = row.fix;
                row.fix.clear();
                undone = true;
            }
        }
        m_model.current.clear();
        m_model.undoing = undone;
        publish();
        const int run = m_next;
        QTimer::singleShot(undone ? 1800 : 300, this, [this, run] {
            if (run != m_next || !m_model.running) return;
            m_model.running = false;
            m_model.undoing = false;
            m_model.stopped = true;
            publish();
        });
    }

    void RepairDemo::publish() {
        m_page->setModel(m_model);
    }

}
