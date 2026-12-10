#pragma once

#include "src/crown/ui/widgets/Card.h"

namespace Crown::Ui {

    // «Сервер» on «Главная»: the profile Crown::ConnectionModel connects to (the running one, else the next to start)
    // and its ping; a click opens «Серверы». A stand-in that #40 fills with «Авто» and the countries.
    class ServerCard : public Card {
        Q_OBJECT

    public:
        explicit ServerCard(QWidget *parent = nullptr);

    private:
        void refresh();
    };

}
