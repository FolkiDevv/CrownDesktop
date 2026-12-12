#pragma once

#include <QObject>

#include "src/crown/telemetry/SupportLog.h"

class QWidget;

namespace Crown::Ui {

    class SettingsPage;

    // #106: the «Телеметрия» section (what is sent, the state of sending; shown only while telemetry is on) and the
    // «Поддержка» section («Отправить журнал в поддержку» while telemetry is on, «Сохранить журнал» always). The state
    // comes from CrownTelemetryStatus, read off the main thread every few seconds while the settings are on screen. The
    // log itself: Crown::Telemetry::SupportLog.
    class TelemetrySettings : public QObject {
        Q_OBJECT

    public:
        static void AddRows(SettingsPage *page);
        // The answer to a send to support, in a dialog over parent's window: the number with «Скопировать», or why it did
        // not go. The send of «Настройки» shows it there, the report of «Починка» (#109) there.
        static void ShowSendResult(QWidget *parent, const Crown::Telemetry::SupportLog::Result &result);

        // How often the status is read while the settings are on screen.
        static constexpr int StatusIntervalMs = 5000;

    private:
        TelemetrySettings() = default;
    };

}
