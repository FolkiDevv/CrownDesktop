#pragma once

#include "src/crown/ui/widgets/Card.h"

class QTimer;

namespace Crown::Ui {

    // «Сервер» on «Главная» (#40): what Crown connects to, in the words of «Серверы». «Авто» — the best of N, then the
    // check while connecting, then the server it picked; a country — its name and, while connected, the server it
    // picked (otherwise its best server's ping); a server — its name and ping. A click opens «Серверы» («Добавить»
    // while there are none). While «Авто» learns, the server it moved to says why.
    class ServerCard : public Card {
        Q_OBJECT

    public:
        explicit ServerCard(QWidget *parent = nullptr);

    protected:
        void showEvent(QShowEvent *event) override;

    private:
        void refresh();
        // Why the core moved «Авто» to the server it runs, for a while after it did (ADR 0014); empty when there is nothing
        // to say or «Авто» does not learn.
        QString why();

        QTimer *m_refreshTimer;
        QTimer *m_whyTimer;
        // The last switch the monitor told of.
        QString m_whySeen;
    };

}
