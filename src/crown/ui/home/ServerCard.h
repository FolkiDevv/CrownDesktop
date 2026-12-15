#pragma once

#include "src/crown/ui/widgets/Card.h"

class QTimer;

namespace Crown::Ui {

    // «Сервер» on «Главная» (#40): what Crown connects to, in the words of «Серверы». «Авто» — the best of N, then the
    // check while connecting, then the server it picked; a country — its name and, while connected, the server it
    // picked (otherwise its best server's ping); a server — its name and ping. A click opens «Серверы» («Добавить»
    // while there are none).
    class ServerCard : public Card {
        Q_OBJECT

    public:
        explicit ServerCard(QWidget *parent = nullptr);

    protected:
        void showEvent(QShowEvent *event) override;

    private:
        void refresh();

        QTimer *m_refreshTimer;
    };

}
