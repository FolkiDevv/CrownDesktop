#pragma once

#include <QIcon>
#include <QObject>
#include <QString>

class QAction;
class QMenu;
#ifdef Q_OS_MAC
class TrayIcon;
#else
class QSystemTrayIcon;
#endif

namespace Crown::Ui {

    // Crown's tray icon of the simple interface (ADR 0004, #42): the main way to control Crown. The icon and its
    // tooltip follow ConnectionModel; the left click opens the window, the right click the menu: status, the connect
    // action, «Открыть Crown», «Выход». Throne's tray icon is hidden while this one is shown, and the other way round
    // (CrownUi's ApplyTrays). The «Сервер» and «Режим трафика» submenus and «Добавить из буфера обмена» are #45.
    class CrownTray : public QObject {
        Q_OBJECT

    public:
        enum class State { Off, Connecting, Protected, Problem };

        explicit CrownTray(QObject *parent = nullptr);

        void setVisible(bool visible);
        bool isVisible() const;

        // The window was closed to the tray: the first time ever, the OS notification «Crown работает в трее».
        void windowClosedToTray();

        State state() const { return m_state; }
        // The status line: the menu's first item and the tooltip.
        QString statusText() const;

        // The flag in CrownSettings that the «Crown работает в трее» notification was shown.
        static const QString HintShownKey;

    signals:
        // macOS: a click on the Dock icon, or opening Crown again from Finder. Creating this tray took the Dock
        // clicks over from Throne's tray icon (one reflection delegate per app).
        void dockIconClicked();

    private:
        void refresh();
        void onConnectAction();
        static QIcon iconFor(State state);

#ifdef Q_OS_MAC
        // NSStatusItem: QSystemTrayIcon of Qt 6.11.2 and older aborts on macOS 27.
        TrayIcon *m_icon;
#else
        QSystemTrayIcon *m_icon;
#endif
        QMenu *m_menu;
        QAction *m_status;
        QAction *m_connect;
        QString m_toolTip;
        State m_state = State::Off;
        bool m_stateSet = false;
    };

}
