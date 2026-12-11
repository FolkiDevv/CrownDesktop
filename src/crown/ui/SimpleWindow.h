#pragma once

#include <QElapsedTimer>
#include <QWidget>

class QStackedWidget;

namespace Crown::Ui {

    class AddPage;
    class HomePage;
    class NavRail;
    class ServersPage;
    class RepairPage;
    class SettingsPage;

    // The window of the simple interface (ADR 0004): the system frame, the side navigation on the left, the page on the
    // right. The close button hides it to the tray; the app keeps running.
    class SimpleWindow : public QWidget {
        Q_OBJECT

    public:
        enum class Section { Add, Home, Servers, Settings };

        explicit SimpleWindow(QWidget *parent = nullptr);

        void showSection(Section section);
        Section section() const { return m_section; }

        HomePage *homePage() const { return m_home; }
        ServersPage *serversPage() const { return m_servers; }
        AddPage *addPage() const { return m_add; }
        SettingsPage *settingsPage() const { return m_settings; }
        RepairPage *repairPage() const { return m_repair; }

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
        AddPage *m_add;
        SettingsPage *m_settings;
        RepairPage *m_repair;
        Section m_section = Section::Home;
        QElapsedTimer m_sinceDeactivated;
        bool m_compact = false;
    };

}
