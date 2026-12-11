#pragma once

#include <QObject>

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

        // How often the status is read while the settings are on screen.
        static constexpr int StatusIntervalMs = 5000;

    private:
        TelemetrySettings() = default;
    };

}
