#pragma once

#include <QPointer>

#include "src/crown/ui/pages/Page.h"

namespace Crown::Ui {

    class SettingsRow;
    class SettingsSection;
    class Switch;

    // «Настройки»: «Подключение», «Общие» (the theme), «Обновления», «Телеметрия» (only while telemetry is on),
    // «Поддержка», «Для опытных» («Расширенный режим» and, last, «Классический интерфейс»). Rows of the stage 1 tasks go into insertion points; see fillSlots() in SettingsPage.cpp
    // and src/crown/README.md.
    class SettingsPage : public Page {
        Q_OBJECT

    public:
        enum class Slot {
            Repair,            // #88, on top above the sections: «Что-то не работает?»
            TrafficMode,       // #41, first in «Подключение»
            ConnectionMethod,  // #38, «Подключение» after the traffic mode: the method and the switches
            Transfer,          // #38, «Общие» after the theme: «Перенос на другой компьютер»
            Updates,           // #38, «Обновления»
            AdvancedScreens,   // #39, «Для опытных» above «Классический интерфейс»; shown only in the advanced mode
            Telemetry,         // #106, #105: «Телеметрия» after «Обновления»; the section shows while a row of it does
            Support,           // #106: «Поддержка» before «Для опытных»: the log to support, the log to a file
        };

        explicit SettingsPage(QWidget *parent = nullptr);

        // Rows of one slot keep the order they were added in, whatever order the slots are filled in.
        void addRow(Slot slot, QWidget *row);
        // Scrolls to the group of a slot: the home screen's method chip opens the settings on «Способ подключения».
        void reveal(Slot slot);

        // «Расширенный режим», kept in CrownSettings; CrownSettings::changed(AdvancedModeKey) reports a change.
        static const QString AdvancedModeKey;
        static bool AdvancedMode();

    private:
        void fillSlots();
        void askClassic();
        void applyAdvancedMode(bool advanced);
        // «Телеметрия» has no rows of its own: it shows while one of its slot's rows does.
        void updateTelemetrySection();
        bool eventFilter(QObject *watched, QEvent *event) override;

        QWidget *m_repairSlot;
        SettingsSection *m_connection;
        SettingsSection *m_general;
        SettingsSection *m_updates;
        SettingsSection *m_telemetry;
        SettingsSection *m_support;
        SettingsSection *m_advanced;
        QWidget *m_trafficModeAnchor;
        QWidget *m_connectionMethodAnchor;
        QWidget *m_transferAnchor;
        QWidget *m_updatesAnchor;
        QWidget *m_telemetryAnchor;
        QWidget *m_supportAnchor;
        QList<QPointer<QWidget>> m_telemetryRows;
        SettingsRow *m_classicRow;
        Switch *m_advancedSwitch;
        QList<QPointer<QWidget>> m_advancedRows;
    };

}
