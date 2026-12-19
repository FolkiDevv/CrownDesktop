#include "src/crown/ui/SimpleWindow.h"

#include <QPointer>
#include <QApplication>
#include <QCloseEvent>
#include <QHBoxLayout>
#include <QStackedWidget>
#include <QStyleHints>
#include <QTimer>

#include "include/global/Configs.hpp"
#include "src/crown/autoselector/PollPacer.h"
#include "src/crown/repair/RepairRunner.h"
#include "src/crown/ui/CrownUi.h"
#include "src/crown/ui/NativeTitleBar.h"
#include "src/crown/ui/NavRail.h"
#include "src/crown/ui/pages/HomePage.h"
#include "src/crown/ui/pages/SettingsPage.h"
#include "src/crown/ui/pages/StubPages.h"
#include "src/crown/ui/repair/RepairDemo.h"
#include "src/crown/ui/repair/RepairPage.h"
#include "src/crown/ui/routing/RoutingPage.h"
#include "src/crown/ui/repair/RepairReportSave.h"
#include "src/crown/ui/servers/ServersPage.h"
#include "src/crown/ui/theme/SimpleTheme.h"
#include "src/crown/ui/tray/CrownTray.h"

namespace {

    // Below this window width the navigation becomes a column of icons.
    constexpr int crownCompactWidth = 681;

}

namespace Crown::Ui {

    SimpleWindow::SimpleWindow(QWidget *parent) : QWidget(parent) {
        setObjectName(QStringLiteral("CrownSimpleWindow"));
        setAttribute(Qt::WA_StyledBackground);
        // The product name for the language: «Корона» in Russian, "Crown" elsewhere (Crown::Brand).
        setWindowTitle(software_name);
        setMinimumSize(360, 480);
        // While this window is on screen the auto selector state is read every 2 s, not every 10 s.
        Crown::AutoSelector::Pacer()->Watch(this);
        resize(980, 680);

        auto *layout = new QHBoxLayout(this);
        layout->setContentsMargins(0, 0, 0, 0);
        layout->setSpacing(0);
        m_nav = new NavRail(this);
        layout->addWidget(m_nav);
        m_pages = new QStackedWidget(this);
        layout->addWidget(m_pages, 1);

        m_add = new AddPage(m_pages);
        m_home = new HomePage(m_pages);
        m_servers = new ServersPage(m_pages);
        m_routing = new RoutingPage(m_pages);
        m_settings = new SettingsPage(m_pages);
        // In the order of Section.
        m_pages->addWidget(m_add);
        m_pages->addWidget(m_home);
        m_pages->addWidget(m_servers);
        m_pages->addWidget(m_routing);
        m_pages->addWidget(m_settings);
        // Not a section: shown over one by showRepair().
        m_repair = new RepairPage(m_pages);
        m_pages->addWidget(m_repair);
        connect(m_repair, &RepairPage::backRequested, this, [this] { showSection(m_section); });
        // Not a section either: over the whole window, by startOnboarding().
        m_onboarding = new OnboardingPage(m_pages);
        m_pages->addWidget(m_onboarding);
        connect(m_onboarding, &OnboardingPage::finished, this, [this](bool openRouting) {
            m_nav->show();
            // Off the onboarding first: showSection() only remembers the section while it is on screen.
            m_pages->setCurrentIndex(static_cast<int>(Section::Home));
            showSection(openRouting ? Section::Routing : Section::Home);
        });
        // The run of «Починка» (#94) answers the screen; CROWN_REPAIR_DEMO plays the scripted demonstration instead, for
        // screenshots. «Сохранить отчёт» (#95) takes the results of the last run; a demonstration has none, and the report
        // says so.
        if (RepairDemo::Requested()) {
            RepairDemo::Attach(m_repair, false);
            RepairReportSave::Attach(m_repair, [] { return Repair::Report::Run{.demonstration = true}; });
        } else {
            const QPointer<Repair::RepairRunner> runner = Repair::RepairRunner::Attach(m_repair);
            RepairReportSave::Attach(m_repair, [runner] {
                Repair::Report::Run run;
                if (runner != nullptr) {
                    run.results = runner->results();
                    run.verdict = runner->verdict();
                    run.endedAtMs = runner->endedAtMs();
                }
                return run;
            });
        }
        m_nav->addItem(QStringLiteral("home"), tr("Home"));
        m_nav->addItem(QStringLiteral("globe"), tr("Servers"));
        m_nav->addItem(QStringLiteral("route"), tr("Routing"));
        m_nav->addItem(QStringLiteral("sliders"), tr("Settings"));
        connect(m_nav, &NavRail::subscriptionRequested, m_servers, &ServersPage::subscriptionMenu);
        connect(m_nav, &NavRail::repairRequested, this, &SimpleWindow::showRepair);
        connect(m_nav, &NavRail::currentChanged, this, [this](int index) { showSection(static_cast<Section>(index)); });

        connect(SimpleTheme::instance(), &SimpleTheme::changed, this, &SimpleWindow::applyTheme);
#if QT_VERSION >= QT_VERSION_CHECK(6, 5, 0)
        connect(QGuiApplication::styleHints(), &QStyleHints::colorSchemeChanged, this, [this] {
            QTimer::singleShot(0, this, [this] { ApplyDarkTitleBar(this, SimpleTheme::instance()->isDark()); });
        });
#endif
        applyTheme();
        showSection(Section::Home);
        // After an update from a version without «Маршрутизация»: its screen, once.
        OnboardingPage::BeginAtStart(this);
    }

    void SimpleWindow::showSection(Section section) {
        m_section = section;
        // The tray, a notification: the window comes up with the onboarding still on it.
        if (onboardingShown()) return;
        if (m_pages->currentWidget() == m_repair) m_repair->leave();
        if (section == Section::Home) m_home->closeLeaderboard();
        m_pages->setCurrentIndex(static_cast<int>(section));
        m_nav->setCurrent(static_cast<int>(section));
    }

    void SimpleWindow::showRepair() {
        if (m_pages->currentWidget() == m_repair || onboardingShown()) return;
        m_pages->setCurrentWidget(m_repair);
        m_nav->setCurrent(-1);
        m_repair->enter();
    }

    void SimpleWindow::startOnboarding(OnboardingPage::Flow flow) {
        if (m_pages->currentWidget() == m_repair) m_repair->leave();
        m_nav->hide();
        m_pages->setCurrentWidget(m_onboarding);
        m_onboarding->start(flow);
    }

    bool SimpleWindow::onboardingShown() const {
        return m_pages->currentWidget() == m_onboarding;
    }

    void SimpleWindow::applyTheme() {
        setStyleSheet(SimpleTheme::instance()->styleSheet());
        ApplyDarkTitleBar(this, SimpleTheme::instance()->isDark());
        // Custom-painted widgets read the colours at paint time.
        for (auto *w : findChildren<QWidget *>()) w->update();
    }

    void SimpleWindow::toggleFromTray() {
        // The tray click itself deactivates the window first, so "just active" counts as active.
        constexpr qint64 recentlyActiveMs = 350;
        const bool wasRecentlyActive =
            isActiveWindow() || (m_sinceDeactivated.isValid() && m_sinceDeactivated.elapsed() <= recentlyActiveMs);
        if (isVisible() && !isMinimized() && wasRecentlyActive) HideWindow(this);
        else ActivateWindow(this);
    }

    void SimpleWindow::closeEvent(QCloseEvent *event) {
        event->ignore();
        // Without a tray icon there is no way back to a hidden window, so closing quits, as in the classic interface.
        if (!TrayVisible()) {
            QTimer::singleShot(0, this, [] { QuitApp(); });
            return;
        }
        HideWindow(this);
        if (auto *tray = Tray()) tray->windowClosedToTray();
    }

    void SimpleWindow::resizeEvent(QResizeEvent *event) {
        QWidget::resizeEvent(event);
        const bool compact = width() < crownCompactWidth;
        if (compact == m_compact && m_nav->isCompact() == compact) return;
        m_compact = compact;
        m_nav->setCompact(compact);
        m_home->setCompact(compact);
        m_servers->setCompact(compact);
        m_routing->setCompact(compact);
        m_add->setCompact(compact);
        m_settings->setCompact(compact);
        m_repair->setCompact(compact);
        m_onboarding->setCompact(compact);
    }

    void SimpleWindow::changeEvent(QEvent *event) {
        if (event->type() == QEvent::ActivationChange && !isActiveWindow()) m_sinceDeactivated.start();
        QWidget::changeEvent(event);
    }

    void SimpleWindow::showEvent(QShowEvent *event) {
        QWidget::showEvent(event);
        ApplyDarkTitleBar(this, SimpleTheme::instance()->isDark());
        // A tray-only start gets its opportunity on the first actual show.
        // Consume it synchronously, before a hide/restore can intervene.
        if (!m_introHandled) {
            m_introHandled = true;
            m_home->showIntro();
        }
    }

}
