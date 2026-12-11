#pragma once

#include "src/crown/ui/widgets/Card.h"

namespace Crown::Ui {

    // «Что идёт через VPN» on «Главная» (#41): the traffic mode in effect (the mockup's modeVals). «Белые списки» is amber
    // while the VPN is on or reconnecting; «Свои правила» when the routing comes from the classic interface. «Авто» (#33)
    // tells what the core's check found (AutoMode): «Авто · белые списки», amber, or «Авто · умный режим», and «Проверяем
    // сеть…» until then. A click opens the «Режим трафика» dialog.
    class ModeCard : public Card {
        Q_OBJECT

    public:
        explicit ModeCard(QWidget *parent = nullptr);

    protected:
        void showEvent(QShowEvent *event) override;

    private:
        void refresh();
    };

}
