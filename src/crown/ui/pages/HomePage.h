#pragma once

#include <QStackedWidget>

namespace Crown::Ui {

    class Card;
    class ContentSlot;
    class Page;
    namespace Runner {
        class Game;
        class Leaderboard;
    }

    // «Главная»: a stack of the welcome screen (no servers yet, #37) and the home screen. The home screen is made of
    // insertion points that the stage 1 tasks fill; see fillSlots() in HomePage.cpp and src/crown/README.md.
    class HomePage : public QStackedWidget {
        Q_OBJECT

    public:
        enum class Slot { ConnectButton, ProblemBanner, WhitelistZone, RoutingNotice, Messages, ServerCard, ModeCard, Welcome };

        explicit HomePage(QWidget *parent = nullptr);

        // Puts a task's widget into its place; nullptr empties it. Takes ownership.
        void setSlot(Slot slot, QWidget *content);
        // «Добро пожаловать» instead of the home screen (#37 decides when).
        void showWelcome(bool welcome);
        void setCompact(bool compact);
        void showIntro();
        void closeLeaderboard();

    private:
        bool eventFilter(QObject *watched, QEvent *event) override;
        void fillSlots();
        void updateStub();
        void refreshMethod();
        void openMethodSettings();
        void openProxySettings();
        void showProxyMenu(QWidget *anchor);
        void refreshRuleCounts();
        void refreshRuleStatus();

        Page *m_home;
        Page *m_welcome;
        Runner::Game *m_game;
        Runner::Leaderboard *m_board;
        QWidget *m_stub;
        ContentSlot *m_connect;
        ContentSlot *m_problem;
        ContentSlot *m_whitelistZone;
        ContentSlot *m_routingNotice;
        ContentSlot *m_messages;
        ContentSlot *m_serverCard;
        ContentSlot *m_modeCard;
        ContentSlot *m_welcomeContent;
        QWidget *m_cards;
        Card *m_method;
        Card *m_proxy;
        Card *m_rules;
        int m_readyRules = 0;
        int m_totalRules = 0;
    };

}
