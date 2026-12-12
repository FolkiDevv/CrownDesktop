#pragma once

#include <QPointer>
#include <QWidget>

class QGridLayout;

namespace Crown::Ui {

    class HomePage;
    class Page;

    // «Добавить» (#37): the four ways to add (the clipboard, a QR code on the screen, a link, a file) and the hint that a
    // file can be dropped on the window. Fills the page's column; attaches the window's Importer.
    void FillAddPage(Page *page);

    // «Добро пожаловать» on «Главная» while there is no server at all: the same four ways and «Где взять ссылку?». It
    // switches the home page between itself and the home screen as servers come and go.
    class WelcomePane : public QWidget {
        Q_OBJECT

    public:
        explicit WelcomePane(HomePage *home);

    private:
        void scheduleRefresh();
        void refresh();

        QPointer<HomePage> m_home;
        bool m_refreshScheduled = false;
    };

}
