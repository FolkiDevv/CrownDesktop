#pragma once

#include <QList>
#include <QObject>

#include "src/crown/repair/RepairScreenModel.h"

class QWidget;

namespace Crown::Ui {

    // The buttons of «Починка» for what only the user may change (connection-repair "Системные настройки только по
    // действию пользователя"): a section of the system settings, the TUN service, «Серверы». Each runs only on a click.
    // A button whose target this system does not have is not shown.
    class RepairActions : public QObject {
        Q_OBJECT

    public:
        enum class Action {
            DateSettings,    // «Открыть настройки даты и времени»
            NetworkSettings, // «Открыть параметры сети»
            VpnSettings,     // «Открыть параметры VPN»
            ProxySettings,   // «Открыть параметры прокси»
            InstallService,  // «Установить службу»: the TUN service install of «Настройки» (#38)
            Firewall,        // «Открыть брандмауэр»
            Servers,         // «Открыть «Серверы»»
        };

        static QString Label(Action action);
        // Whether this system has the target: the settings section, a settings app on Linux, the service install.
        static bool Available(Action action);
        // Opens the target. inWindow: any widget of the simple window.
        static void Run(Action action, QWidget *inWindow);

        // The buttons under a finished check: only where it found something the user has to change.
        static QList<Action> ForStep(const Repair::StepRow &row);
        // The main button of a cause, if the user can do something about it from here.
        static QList<Action> ForCause(const Repair::Verdict &verdict, const QList<Repair::StepRow> &steps);
    };

}
