#pragma once

#include <QObject>

class QWidget;

namespace Crown::Ui {

    class SettingsRow;

    // «Изменения администратора» (#105, spec remote-changes «История «Изменения администратора»», as
    // S/settings/RemoteHistoryScreen.kt of FolkiDevv/Crown): what the administrator changed on this computer, newest
    // first, from CrownTelemetryRemoteHistory: when, «Администратор», the settings and actions, the outcome. Opened from
    // the «Телеметрия» section of the settings and from the notification «Настройки изменены администратором».
    class RemoteHistory : public QObject {
        Q_OBJECT

    public:
        // Main thread, from Crown::Ui::Install: the notifications of Crown::Telemetry::RemoteChanges go to the tray.
        static void Install();

        // The row of the «Телеметрия» section. Shown while telemetry is on (CrownTelemetryStatus) or the history holds
        // a change.
        static SettingsRow *MakeRow(QWidget *parent);

        // Opens the history in the window that holds inWindow, once it is read from the core.
        static void Open(QWidget *inWindow);

        // The notification's click: the simple window, on «Настройки», with the history open.
        static void OpenFromNotification();
    };

}
