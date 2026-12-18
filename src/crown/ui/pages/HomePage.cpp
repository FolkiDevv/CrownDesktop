#include "src/crown/ui/pages/HomePage.h"

#include <QGridLayout>
#include <QLabel>
#include <QResizeEvent>
#include <QVBoxLayout>

#include "include/database/DatabaseManager.h"
#include "include/database/SettingsRepo.h"
#include "include/engine/EngineEvents.h"
#include "src/crown/CrownSettings.h"
#include "src/crown/connection/ConnectionModel.h"
#include "src/crown/routing/RoutingSettings.h"
#include "src/crown/ui/SimpleWindow.h"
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

    // Throne's mode as it is, and the choice when neither is on: «Только прокси» (#165), or TUN not applied yet (no rights so
    // far: the next connect asks).
    Crown::Ui::ConnectionMethod::Method crownHomeMethod() {
        const auto &settings = Configs::dataManager->settingsRepo;
        if (settings->spmode_vpn) return Crown::Ui::ConnectionMethod::Method::Tun;
        if (settings->spmode_system_proxy) return Crown::Ui::ConnectionMethod::Method::SystemProxy;
        return Crown::Ui::ConnectionMethod::Current();
    }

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
          m_home(new Page({}, Page::Placement::Centre, this)),
          m_welcome(new Page({}, Page::Placement::Centre, this)) {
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
        heading->setContentsMargins(0, 6, 0, 10);
        parameters->addWidget(heading);
        parameters->addWidget(m_serverCard);
        m_method = new Card(m_cards);
        parameters->addWidget(m_method);
        parameters->addWidget(m_modeCard);
        connect(m_method, &Card::clicked, this, [this] {
            if (crownHomeMethod() == ConnectionMethod::Method::ProxyOnly && !ProxyAddressRow::CurrentAddress().isEmpty()) {
                showProxyMenu(m_method);
            } else {
                openMethodSettings();
            }
        });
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
        column->addWidget(new CrownShortcuts(m_proxy, m_rules, m_home));
        connect(m_proxy, &Card::clicked, this, [this] {
            if (ProxyAddressRow::CurrentAddress().isEmpty()) openMethodSettings();
            else showProxyMenu(m_proxy);
        });
        connect(m_rules, &Card::clicked, this, [this] {
            if (auto *shell = qobject_cast<SimpleWindow *>(window())) {
                shell->showSection(SimpleWindow::Section::Routing);
                shell->routingPage()->openTab(RoutingPage::Tab::OwnRules);
            }
        });
        connect(Routing::RoutingSettings::instance(), &Routing::RoutingSettings::ownRulesChanged, this, &HomePage::refreshRules);
        connect(ConnectionModel::instance(), &ConnectionModel::targetChanged, this, &HomePage::refreshMethod);
        connect(ConnectionModel::instance(), &ConnectionModel::phaseChanged, this, &HomePage::refreshMethod);
        connect(Engine::EngineEvents::instance(), &Engine::EngineEvents::settingsChanged, this, &HomePage::refreshMethod);
        connect(CrownSettings::instance(), &CrownSettings::changed, this, [this](const QString &key) {
            if (key == ConnectionMethod::Key) refreshMethod();
        });
        refreshMethod();
        refreshRules();
        column->addStretch(1);

        m_welcomeContent = new ContentSlot(m_welcome);
        m_welcome->column()->addWidget(m_welcomeContent);
        m_welcome->column()->addStretch(1);

        addWidget(m_home);
        addWidget(m_welcome);
        setCurrentWidget(m_home);
        fillSlots();
        // Content slots are populated last. Follow the visual order around the two fixed shortcuts.
        QWidget::setTabOrder(m_serverCard->content(), m_method);
        QWidget::setTabOrder(m_method, m_modeCard->content());
        QWidget::setTabOrder(m_modeCard->content(), m_proxy);
        QWidget::setTabOrder(m_proxy, m_rules);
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

    void HomePage::refreshRules() {
        const auto count = Routing::RoutingSettings::instance()->ownRules().size();
        m_rules->setContent(QStringLiteral("sliders"), {}, tr("Own rules"),
                            count ? tr("Rules: %1").arg(count) : tr("Add a program or a site"));
    }

    void HomePage::refreshMethod() {
        const QString address = ProxyAddressRow::CurrentAddress();
        const auto proxyTip = address.isEmpty() ? tr("The local proxy is turned off in the classic interface's settings")
                            : ProxyAddressRow::OpenToNetwork()
                                ? tr("Local proxy, HTTP and SOCKS5: copy a link. The port is open to the local network.")
                                : tr("Local proxy, HTTP and SOCKS5: copy a link");
        m_proxy->setToolTip(proxyTip);
        m_proxy->setContent(QStringLiteral("link"), {}, tr("Local proxy"), address.isEmpty() ? tr("Port turned off") : address);
        const auto label = tr("Connection method");
        m_method->setToolTip(label);
        switch (crownHomeMethod()) {
            case ConnectionMethod::Method::Tun:
                m_method->setContent(QStringLiteral("monitor"), label, tr("Whole computer (TUN)"), tr("Rules for all programs"));
                break;
            case ConnectionMethod::Method::SystemProxy:
                m_method->setContent(QStringLiteral("globe"), label, tr("System proxy"), tr("Programs using the system proxy"));
                break;
            case ConnectionMethod::Method::ProxyOnly:
                m_method->setContent(address.isEmpty() ? QStringLiteral("warn") : QStringLiteral("plug"), label,
                                     tr("Proxy only"), address.isEmpty() ? tr("Port turned off") : address);
                m_method->setToolTip(proxyTip);
                break;
        }
    }

    void HomePage::showProxyMenu(QWidget *anchor) {
        ProxyAddressRow::ShowCopyMenu(anchor, {PopupMenu::Item{tr("Connection settings"), [this] { openMethodSettings(); }}});
    }

    void HomePage::openMethodSettings() {
        if (auto *shell = qobject_cast<SimpleWindow *>(window())) {
            shell->showSection(SimpleWindow::Section::Settings);
            shell->settingsPage()->reveal(SettingsPage::Slot::ConnectionMethod);
        }
    }

    void HomePage::showWelcome(bool welcome) {
        setCurrentWidget(welcome ? m_welcome : m_home);
    }

    void HomePage::setCompact(bool compact) {
        m_home->setCompact(compact);
        m_welcome->setCompact(compact);
    }

    void HomePage::updateStub() {
        const bool empty = m_connect->content() == nullptr && m_problem->content() == nullptr && m_messages->content() == nullptr &&
                           m_serverCard->content() == nullptr && m_modeCard->content() == nullptr;
        m_stub->setVisible(empty);
        m_cards->setVisible(m_serverCard->content() != nullptr || m_modeCard->content() != nullptr);
    }

}
