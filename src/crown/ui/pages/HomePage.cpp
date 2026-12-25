#include "src/crown/ui/pages/HomePage.h"

#include <QEvent>
#include <QGridLayout>
#include <QLabel>
#include <QResizeEvent>
#include <QScrollBar>
#include <QTimer>
#include <QVBoxLayout>

#include "include/engine/EngineEvents.h"
#include "src/crown/CrownSettings.h"
#include "src/crown/connection/ConnectionModel.h"
#include "src/crown/modes/AutoMode.h"
#include "src/crown/modes/TrafficModes.h"
#include "src/crown/routing/RoutingSettings.h"
#include "src/crown/ui/SimpleWindow.h"
#include "src/crown/ui/game/Game.h"
#include "src/crown/ui/game/Leaderboard.h"
#include "src/crown/ui/pages/SettingsPage.h"
#include "src/crown/ui/routing/RoutingPage.h"
#include "src/crown/ui/settings/ConnectionMethod.h"
#include "src/crown/ui/settings/ProxyAddressRow.h"
#include "src/crown/ui/home/ConnectPanel.h"
#include "src/crown/ui/home/ModeCard.h"
#include "src/crown/ui/home/ProblemBanner.h"
#include "src/crown/ui/home/RoutingNotice.h"
#include "src/crown/ui/home/ServerCard.h"
#include "src/crown/ui/home/SubscriptionNotice.h"
#include "src/crown/ui/home/WhitelistZoneCard.h"
#include "src/crown/ui/import/ImportViews.h"
#include "src/crown/ui/pages/Page.h"
#include "src/crown/ui/widgets/Overlays.h"
#include "src/crown/ui/widgets/Pressable.h"

namespace {

    // Quick access switches to a single column when the two shortcuts no longer fit.
    class CrownShortcuts : public QWidget {
    public:
        CrownShortcuts(QWidget *first, QWidget *second, QWidget *parent)
            : QWidget(parent), m_grid(new QGridLayout(this)), m_first(first), m_second(second) {
            m_grid->setContentsMargins(0, 0, 0, 0);
            m_grid->setSpacing(12);
            place(false);
        }

    protected:
        void resizeEvent(QResizeEvent *event) override {
            QWidget::resizeEvent(event);
            place(event->size().width() < 560);
        }

    private:
        void place(bool stacked) {
            if (stacked == m_stacked && m_grid->count() > 0) return;
            m_stacked = stacked;
            m_grid->removeWidget(m_first);
            m_grid->removeWidget(m_second);
            m_grid->addWidget(m_first, 0, 0);
            m_grid->addWidget(m_second, stacked ? 1 : 0, stacked ? 0 : 1);
            m_grid->setColumnStretch(0, 1);
            m_grid->setColumnStretch(1, stacked ? 0 : 1);
        }

        QGridLayout *m_grid;
        QWidget *m_first;
        QWidget *m_second;
        bool m_stacked = false;
    };

}

namespace Crown::Ui {

    HomePage::HomePage(QWidget *parent)
        : QStackedWidget(parent),
          m_home(new Page({}, Page::Placement::CentreFillHeight, this)),
          m_welcome(new Page({}, Page::Placement::Centre, this)),
          m_game(new Runner::Game(m_home)),
          m_board(new Runner::Leaderboard(m_game, this)) {
        auto *column = m_home->column();
        m_stub = new QWidget(m_home);
        auto *stubLayout = new QVBoxLayout(m_stub);
        stubLayout->setContentsMargins(0, 0, 0, 0);
        stubLayout->setSpacing(6);
        stubLayout->addWidget(MakeText(tr("Home"), TextRole::Page, m_stub));
        stubLayout->addWidget(MakeText(tr("The connect button, the server and the traffic mode will appear here."), TextRole::Sub, m_stub));
        column->addWidget(m_stub);

        m_connect = new ContentSlot(m_home);
        m_problem = new ContentSlot(m_home);
        m_whitelistZone = new ContentSlot(m_home);
        m_routingNotice = new ContentSlot(m_home);
        m_messages = new ContentSlot(m_home);
        m_serverCard = new ContentSlot(m_home);
        m_modeCard = new ContentSlot(m_home);
        m_cards = new QWidget(m_home);
        auto *parameters = new QVBoxLayout(m_cards);
        parameters->setContentsMargins(0, 0, 0, 0);
        parameters->setSpacing(0);
        auto *heading = MakeText(tr("Connection settings"), TextRole::Section, m_cards);
        heading->setWordWrap(true);
        parameters->addWidget(heading);
        parameters->addSpacing(10);
        parameters->addWidget(m_serverCard);
        m_method = new Card(m_cards);
        parameters->addWidget(m_method);
        parameters->addWidget(m_modeCard);
        connect(m_method, &Card::clicked, this, &HomePage::openMethodSettings);
        column->addWidget(m_connect);
        column->addWidget(m_problem);
        column->addWidget(m_whitelistZone);
        column->addWidget(m_routingNotice);
        column->addWidget(m_messages);
        column->addWidget(m_cards);
        auto *quick = MakeText(tr("Quick access"), TextRole::Section, m_home);
        quick->setContentsMargins(0, 8, 0, 0);
        column->addWidget(quick);
        m_proxy = new Card(m_home);
        m_rules = new Card(m_home);
        auto *shortcuts = new CrownShortcuts(m_proxy, m_rules, m_home);
        column->addWidget(shortcuts);
        connect(m_proxy, &Card::clicked, this, [this] {
            if (ProxyAddressRow::CurrentAddress().isEmpty()) openProxySettings();
            else showProxyMenu(m_proxy);
        });
        connect(m_rules, &Card::clicked, this, [this] {
            if (auto *shell = qobject_cast<SimpleWindow *>(window())) {
                shell->showSection(SimpleWindow::Section::Routing);
                shell->routingPage()->openTab(RoutingPage::Tab::OwnRules);
            }
        });
        m_home->installEventFilter(this);
        connect(Routing::RoutingSettings::instance(), &Routing::RoutingSettings::ownRulesChanged, this, [this] {
            if (m_home->isVisible()) refreshRuleCounts();
        });
        connect(TrafficModes::instance(), &TrafficModes::changed, this, &HomePage::refreshRuleStatus);
        connect(AutoMode::instance(), &AutoMode::stateChanged, this, &HomePage::refreshRuleStatus);
        connect(ConnectionModel::instance(), &ConnectionModel::phaseChanged, this, &HomePage::refreshRuleStatus);
        connect(ConnectionModel::instance(), &ConnectionModel::targetChanged, this, &HomePage::refreshMethod);
        connect(ConnectionModel::instance(), &ConnectionModel::phaseChanged, this, &HomePage::refreshMethod);
        connect(Engine::EngineEvents::instance(), &Engine::EngineEvents::settingsChanged, this, &HomePage::refreshMethod);
        connect(CrownSettings::instance(), &CrownSettings::changed, this, [this](const QString &key) {
            if (key == ConnectionMethod::Key) refreshMethod();
        });
        refreshMethod();
        refreshRuleStatus();
        const int spacer = column->count();
        column->addStretch(1);
        column->addWidget(m_game);
        connect(m_game, &Runner::Game::expandedChanged, this, [this, quick, shortcuts, column, spacer](bool expanded) {
            quick->setVisible(!expanded);
            shortcuts->setVisible(!expanded);
            updateStub();
            column->setStretch(spacer, expanded ? 0 : 1);
            column->setStretch(spacer + 1, expanded ? 1 : 0);
            QTimer::singleShot(0, this, [this] {
                auto *scroll = m_home->verticalScrollBar();
                scroll->setValue(m_game->expanded() ? scroll->maximum() : 0);
            });
        });
        auto updateConnection = [this] {
            m_game->setConnected(ConnectionModel::instance()->phase() == ConnectionModel::Phase::Protected);
        };
        connect(ConnectionModel::instance(), &ConnectionModel::phaseChanged, this, updateConnection);
        updateConnection();
        connect(m_game, &Runner::Game::leaderboardRequested, this, [this] {
            m_game->pause();
            setCurrentWidget(m_board);
            m_board->open();
        });
        connect(m_board, &Runner::Leaderboard::backRequested, this, &HomePage::closeLeaderboard);

        m_welcomeContent = new ContentSlot(m_welcome);
        m_welcome->column()->addWidget(m_welcomeContent);
        m_welcome->column()->addStretch(1);

        addWidget(m_home);
        addWidget(m_welcome);
        addWidget(m_board);
        setCurrentWidget(m_home);
        fillSlots();
        // Content slots are populated last. Follow the visual order around the two fixed shortcuts.
        QWidget::setTabOrder(m_serverCard->content(), m_method);
        QWidget::setTabOrder(m_method, m_modeCard->content());
        QWidget::setTabOrder(m_modeCard->content(), m_proxy);
        QWidget::setTabOrder(m_proxy, m_rules);
        QWidget::setTabOrder(m_rules, m_game);
        updateStub();
    }

    // Insertion points of the home screen. Each task replaces only the "(free)" line under its own header, so parallel
    // PRs never touch the same lines; the headers stay as they are.
    void HomePage::fillSlots() {
        // #36 Connection status, rates and primary action.
        setSlot(Slot::ConnectButton, new ConnectPanel(this));
        // #36 The banner of a server that stopped answering, above the cards.
        setSlot(Slot::ProblemBanner, new ProblemBanner(this));
        // #33 The hint outside the whitelist zone, under the problem banner.
        setSlot(Slot::WhitelistZone, new WhitelistZoneCard(this));
        // #191 A service's rules that do not apply for now (a rule set did not download), under the whitelist hint.
        setSlot(Slot::RoutingNotice, new RoutingNotice(this));
        // #44 Subscription messages above the cards, under the problem banner.
        setSlot(Slot::Messages, new SubscriptionNotice(this));
        // #40 Server card.
        setSlot(Slot::ServerCard, new ServerCard(this));
        // #41 Traffic mode card.
        setSlot(Slot::ModeCard, new ModeCard(this));
        // #37 «Добро пожаловать» without servers; the task also decides when to call showWelcome().
        setSlot(Slot::Welcome, new WelcomePane(this));
    }

    void HomePage::setSlot(Slot slot, QWidget *content) {
        switch (slot) {
            case Slot::ConnectButton: m_connect->setContent(content); break;
            case Slot::ProblemBanner: m_problem->setContent(content); break;
            case Slot::WhitelistZone: m_whitelistZone->setContent(content); break;
            case Slot::RoutingNotice: m_routingNotice->setContent(content); break;
            case Slot::Messages: m_messages->setContent(content); break;
            case Slot::ServerCard: m_serverCard->setContent(content); break;
            case Slot::ModeCard: m_modeCard->setContent(content); break;
            case Slot::Welcome: m_welcomeContent->setContent(content); break;
        }
        updateStub();
    }

    bool HomePage::eventFilter(QObject *watched, QEvent *event) {
        // Recheck files on return, including the transition from the welcome pane.
        if (watched == m_home && event->type() == QEvent::Show) refreshRuleCounts();
        return QStackedWidget::eventFilter(watched, event);
    }

    void HomePage::refreshRuleCounts() {
        const auto rules = RoutingPage::summarizeRules(Routing::RoutingSettings::instance()->ownRules());
        m_readyRules = rules.ready();
        m_totalRules = rules.total();
        refreshRuleStatus();
    }

    void HomePage::refreshRuleStatus() {
        const bool live = ConnectionModel::instance()->phase() == ConnectionModel::Phase::Protected;
        const auto detail = RoutingPage::rulesPaused() ? tr("Paused")
                          : !m_totalRules ? tr("Add a program or a site")
                          : live ? tr("%1 of %2 active").arg(m_readyRules).arg(m_totalRules)
                                 : tr("%1 of %2 ready").arg(m_readyRules).arg(m_totalRules);
        m_rules->setContent(QStringLiteral("sliders"), {}, tr("Own rules"), detail);
    }

    void HomePage::refreshMethod() {
        const QString address = ProxyAddressRow::CurrentAddress();
        const auto proxyTip = address.isEmpty() ? ProxyAddressRow::DisabledReason()
                            : ProxyAddressRow::OpenToNetwork()
                                ? tr("Local proxy, HTTP and SOCKS5: copy a link. The port is open to the local network.")
                                : tr("Local proxy, HTTP and SOCKS5: copy a link");
        m_proxy->setToolTip(proxyTip);
        m_proxy->setContent(QStringLiteral("link"), {}, tr("Local proxy"), address.isEmpty() ? tr("Port turned off") : address);
        const auto label = tr("Connection method");
        m_method->setToolTip(label);
        switch (ConnectionMethod::Effective()) {
            case ConnectionMethod::Method::Tun:
                m_method->setContent(QStringLiteral("monitor"), label, tr("Whole computer · TUN"), tr("Rules for all programs"));
                break;
            case ConnectionMethod::Method::SystemProxy:
                m_method->setContent(QStringLiteral("globe"), label, tr("System proxy"), tr("Programs using the system proxy"));
                break;
            case ConnectionMethod::Method::ProxyOnly:
                m_method->setContent(address.isEmpty() ? QStringLiteral("warn") : QStringLiteral("plug"), label,
                                     address.isEmpty() ? tr("Proxy only") : tr("Proxy only · %1").arg(address),
                                     address.isEmpty() ? tr("Port turned off") : tr("Only apps configured with this address"));
                if (address.isEmpty()) m_method->setToolTip(proxyTip);
                break;
        }
    }

    void HomePage::showProxyMenu(QWidget *anchor) {
        ProxyAddressRow::ShowCopyMenu(anchor, {PopupMenu::Item{tr("Local proxy"), [this] { openProxySettings(); }}});
    }

    void HomePage::openProxySettings() {
        if (auto *shell = qobject_cast<SimpleWindow *>(window())) {
            shell->showSection(SimpleWindow::Section::Settings);
            shell->settingsPage()->reveal(SettingsPage::Slot::LocalProxy);
        }
    }

    void HomePage::openMethodSettings() {
        if (auto *shell = qobject_cast<SimpleWindow *>(window())) {
            shell->showSection(SimpleWindow::Section::Settings);
            shell->settingsPage()->reveal(SettingsPage::Slot::ConnectionMethod);
        }
    }

    void HomePage::showWelcome(bool welcome) {
        if (!welcome && currentWidget() == m_board) return;
        setCurrentWidget(welcome ? m_welcome : m_home);
    }

    void HomePage::showIntro() {
        m_game->showIntro(m_connect->findChild<ConnectButton *>());
    }

    void HomePage::closeLeaderboard() {
        if (currentWidget() != m_board) return;
        setCurrentWidget(m_home);
        if (isVisible()) m_game->setFocus();
    }

    void HomePage::setCompact(bool compact) {
        m_home->setCompact(compact);
        m_welcome->setCompact(compact);
        m_board->setCompact(compact);
    }

    void HomePage::updateStub() {
        const bool empty = m_connect->content() == nullptr && m_problem->content() == nullptr && m_messages->content() == nullptr &&
                           m_serverCard->content() == nullptr && m_modeCard->content() == nullptr;
        m_stub->setVisible(empty);
        m_cards->setVisible(!m_game->expanded() && (m_serverCard->content() != nullptr || m_modeCard->content() != nullptr));
    }

}
