#pragma once

#include "src/crown/ui/widgets/Card.h"

namespace Crown::Ui {

    // «Что идёт через VPN» on «Главная»: a stand-in that says «Умный» and does nothing yet. #41 fills it with the
    // traffic modes.
    class ModeCard : public Card {
        Q_OBJECT

    public:
        explicit ModeCard(QWidget *parent = nullptr);
    };

}
