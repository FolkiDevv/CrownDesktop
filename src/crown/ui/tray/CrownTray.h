#pragma once

#include <functional>

#include <QHash>
#include <QIcon>
#include <QObject>
#include <QString>

#include "src/crown/modes/TrafficModes.h"
#include "src/crown/ui/tray/TrayLook.h"

class QAction;
class QMenu;
class QTimer;
#ifdef Q_OS_MAC
class TrayIcon;
#else
class QSystemTrayIcon;
#endif

namespace Crown::Servers {
    struct Choice;
}

namespace Crown::Ui {

    class TaskbarTheme;

    // Crown's tray icon of the simple interface (ADR 0004, #42): the main way to control Crown. The icon (#169: the bare
    // crown in the colour of the connection method, TrayLook) and its tooltip follow ConnectionModel; the left click opens the window, the right click the menu: status, the connect
    // action, the «Сервер ›» and «Режим трафика ›» submenus and «Добавить из буфера обмена» (#45), «Открыть Crown»,
    // «Выход». With «Авто» (#33) the mode item says what its check found, and the hint outside the whitelist zone brings
    // its two actions into the menu and a notification with sound, again every 15 minutes while it holds. Throne's tray
    // icon is hidden while this one is shown, and the other way round (CrownUi's ApplyTrays).
    class CrownTray : public QObject {
        Q_OBJECT

    public:
        using State = TrayLook::State;

        // Connecting: the crown and its dim copy take turns this often.
        static constexpr int kBlinkMs = 500;

        explicit CrownTray(QObject *parent = nullptr);

        void setVisible(bool visible);
        bool isVisible() const;

        // The window was closed to the tray: the first time ever, the OS notification «Crown работает в трее».
        void windowClosedToTray();

        // An OS notification from the tray icon; a click on it runs onClick (none when empty). Not on macOS yet: the
        // status item there shows no notifications.
        void showNotification(const QString &title, const QString &text, const std::function<void()> &onClick = {});

        State state() const { return m_state; }
        // The method whose colour the icon shows: the one the connection applies.
        ConnectionMethod::Method method() const { return m_method; }
        // The status line: the menu's first item and the tooltip.
        QString statusText() const;

        // The flag in CrownSettings that the «Crown работает в трее» notification was shown.
        static const QString HintShownKey;

        // The hint outside the whitelist zone repeats this often while it holds.
        static constexpr int kZoneRepeatMs = 15 * 60 * 1000;

    signals:
        // macOS: a click on the Dock icon, or opening Crown again from Finder. Creating this tray took the Dock
        // clicks over from Throne's tray icon (one reflection delegate per app).
        void dockIconClicked();

    private:
        void refresh();
        // The current server choice and traffic mode beside the submenu items.
        void refreshSubmenuItems();
        // The submenus are built as they open, from the choices and pings known then; they run no checks.
        void fillServerMenu();
        void fillModeMenu();
        void onConnectAction();
        void chooseServer(const Servers::Choice &choice);
        void chooseMode(TrafficModes::Mode mode);
        void pasteClipboard();
        // «Режим трафика · …»: the mode, and with «Авто» what its check found.
        static QString modeText();
        void onZoneWarning();
        void notifyZoneWarning();
        void leaveWhitelists(bool autoMode);
        // A choice the tray could not apply: the window opens with the reason in a snackbar.
        static void showError(const QString &text);
        // The server part of «Защищено · …»: «Авто · Германия» while «Авто» runs, otherwise the choice's name.
        static QString serverText();
        // The icon of a look in every size of TrayLook::Sizes(); dim: the blink's faint frame.
        QIcon iconFor(const TrayLook::Look &look, bool dim);
        // The look of the state, the method and the taskbar's theme, on the icon; starts or stops the blink.
        void applyLook();

#ifdef Q_OS_MAC
        // NSStatusItem: QSystemTrayIcon of Qt 6.11.2 and older aborts on macOS 27.
        TrayIcon *m_icon;
#else
        QSystemTrayIcon *m_icon;
#endif
        QMenu *m_menu;
        QAction *m_status;
        QAction *m_connect;
        QMenu *m_serverMenu;
        QMenu *m_modeMenu;
        QAction *m_zoneSeparator = nullptr;
        QAction *m_zoneTitle;
        QAction *m_zoneAuto;
        QAction *m_zoneSmart;
        QTimer *m_zoneRepeat;
        // The warning last notified ("<use>:<network>"), empty while none.
        QString m_zoneShown;
        QString m_toolTip;
        State m_state = State::Off;
        ConnectionMethod::Method m_method = ConnectionMethod::Method::Tun;
        TrayLook::Look m_look;
        bool m_lookSet = false;
        TaskbarTheme *m_taskbar;
        QTimer *m_blink;
        // The blink's faint frame is on the icon.
        bool m_blinkDim = false;
        // The icons drawn so far, by look: a few, and the blink sets one every half second.
        QHash<QString, QIcon> m_icons;
        // What a click on the last notification does.
        std::function<void()> m_onMessageClicked;
    };

}
