#pragma once

#include <QElapsedTimer>
#include <QWidget>

#include "src/crown/ui/onboarding/OnboardingPage.h"

class QStackedWidget;

namespace Crown::Ui {

    class AddPage;
    class HomePage;
    class NavRail;
    class ServersPage;
    class RepairPage;
    class RoutingPage;
    class SettingsPage;

    // The window of the simple interface (ADR 0004): the system frame, the side navigation on the left, the page on the
    // right. The close button hides it to the tray; the app keeps running.
    class SimpleWindow : public QWidget {
        Q_OBJECT

    public:
        // In the order of the navigation. Routing: «Маршрутизация» (#164); showSection(Section::Routing) opens it.
        enum class Section { Add, Home, Servers, Routing, Settings };

        explicit SimpleWindow(QWidget *parent = nullptr);

        void showSection(Section section);
        Section section() const { return m_section; }

        HomePage *homePage() const { return m_home; }
        ServersPage *serversPage() const { return m_servers; }
        AddPage *addPage() const { return m_add; }
        RoutingPage *routingPage() const { return m_routing; }
        SettingsPage *settingsPage() const { return m_settings; }
        RepairPage *repairPage() const { return m_repair; }

        // The onboarding (#166) over the whole window, the navigation hidden: «Как подключаться?» and «Что идёт через VPN»
        // after the summary of the first subscription, or «Новый раздел «Маршрутизация»» after an update. While it is on
        // screen showSection() only remembers the section; its last button opens «Главная» or «Маршрутизация».
        void startOnboarding(OnboardingPage::Flow flow);
        bool onboardingShown() const;

        // «Починка» (#88) over the current section: from «Что-то не работает?» in «Настройки» and «Починить» in the home
        // problem banner. The navigation keeps that section; «Назад» or a section of the navigation leaves it.
        void showRepair();
        NavRail *navRail() const { return m_nav; }

        // The "show-main-window" hotkey: hides the window if the user was just in it, otherwise brings it up.
        void toggleFromTray();

    protected:
        void closeEvent(QCloseEvent *event) override;
        void resizeEvent(QResizeEvent *event) override;
        void changeEvent(QEvent *event) override;
        void showEvent(QShowEvent *event) override;

    private:
        void applyTheme();

        NavRail *m_nav;
        QStackedWidget *m_pages;
        HomePage *m_home;
        ServersPage *m_servers;
        RoutingPage *m_routing;
        AddPage *m_add;
        SettingsPage *m_settings;
        RepairPage *m_repair;
        OnboardingPage *m_onboarding;
        Section m_section = Section::Home;
        QElapsedTimer m_sinceDeactivated;
        bool m_compact = false;
        bool m_introHandled = false;
    };

}
