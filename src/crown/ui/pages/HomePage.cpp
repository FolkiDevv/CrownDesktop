#include "src/crown/ui/pages/HomePage.h"

#include <QGridLayout>
#include <QLabel>
#include <QResizeEvent>
#include <QVBoxLayout>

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

    // The server and mode cards: side by side, one under the other when the column gets narrow (the mockup's .cards).
    class CrownHomeCardsRow : public QWidget {
    public:
        CrownHomeCardsRow(QWidget *first, QWidget *second, QWidget *parent)
            : QWidget(parent), m_grid(new QGridLayout(this)), m_first(first), m_second(second) {
            m_grid->setContentsMargins(0, 0, 0, 0);
            m_grid->setSpacing(12);
            // As tall as the taller card: the cards stretch to the row (setSlot). Not Fixed, which would cap the row at
            // its height for the wide width and cut off the wrapped texts of a narrow window; the page's closing
            // stretch keeps it from growing taller than its cards.
            setSizePolicy(QSizePolicy::Preferred, QSizePolicy::Preferred);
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
        m_cards = new CrownHomeCardsRow(m_serverCard, m_modeCard, m_home);
        column->addWidget(m_connect);
        column->addWidget(m_problem);
        column->addWidget(m_whitelistZone);
        column->addWidget(m_routingNotice);
        column->addWidget(m_messages);
        column->addWidget(m_cards);
        column->addStretch(1);

        m_welcomeContent = new ContentSlot(m_welcome);
        m_welcome->column()->addWidget(m_welcomeContent);
        m_welcome->column()->addStretch(1);

        addWidget(m_home);
        addWidget(m_welcome);
        setCurrentWidget(m_home);
        fillSlots();
        updateStub();
    }

    // Insertion points of the home screen. Each task replaces only the "(free)" line under its own header, so parallel
    // PRs never touch the same lines; the headers stay as they are.
    void HomePage::fillSlots() {
        // #36 Connect button: the round button, the state under it, the connection method chip.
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
        // Side by side, the two cards are one height (the mockup's .cards grid): a card of a fixed height would keep
        // its own, lower than a neighbour with a two-line subtitle.
        if (content != nullptr && (slot == Slot::ServerCard || slot == Slot::ModeCard)) {
            content->setSizePolicy(content->sizePolicy().horizontalPolicy(), QSizePolicy::Preferred);
        }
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
