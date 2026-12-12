#pragma once

#include <QObject>
#include <QPointer>

class QDialog;
class QWidget;

namespace Crown::Ui {

    class SettingsPage;

    // The screens of the classic interface that «Расширенный режим» opens over the simple window (FolkiDevv/Crown's
    // ClassicScreens.kt): Throne's settings dialogs, and Crown's own windows for the log and the connections, which in
    // Throne live inside MainWindow. Nothing here shows MainWindow.
    //
    // Throne's settings dialogs share one slot (dialog_is_using) with MainWindow and its command palette, so at most one
    // is open at a time; a second click raises the open one. MainWindow::getActionsForShortcut and setDialogInUse are
    // private: MainWindow names this class a friend (hook in include/ui/mainwindow.h).
    class ClassicScreens : public QObject {
        Q_OBJECT

    public:
        enum class Screen {
            Routes,       // DialogManageRoutes
            Dns,          // DialogManageRoutes, the DNS tab
            Network,      // DialogVPNSettings
            Core,         // DialogBasicSettings, the Core tab
            Log,          // LogWindow
            Connections,  // ConnectionsWindow
            Hotkeys,      // DialogIntegration
            AllSettings,  // DialogBasicSettings
        };

        // The eight rows, in the mockup's order (ADV), into SettingsPage::Slot::AdvancedScreens.
        static void AddRows(SettingsPage *page);

        // Opens the screen, or raises it when it is already open. A Throne dialog waits until another one is closed.
        static void Open(Screen screen);

        // Closes every screen opened from the simple interface: OpenClassic(), so none stays over a hidden window.
        static void CloseAll();

    private:
        explicit ClassicScreens(QObject *parent = nullptr);
        static ClassicScreens *instance();

        QDialog *createDialog(Screen screen);
        void openDialog(Screen screen);
        void openWindow(Screen screen);
        // Shows a window of its own over the simple window: no QWidget parent, so the simple window's style sheet stays
        // out of it, but owned by it (transient parent) and centred on it.
        static void showOver(QWidget *window);

        // The open Throne dialog and Crown's two windows; null when closed.
        QPointer<QDialog> m_dialog;
        QPointer<QWidget> m_log;
        QPointer<QWidget> m_connections;
    };

}
