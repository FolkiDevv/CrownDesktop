#pragma once

#include "src/crown/ui/widgets/Card.h"

class QLabel;

namespace Crown::Ui {

    class BannerAction;

    // The problem banner of «Главная» (the mockup's .banner), from Crown::ConnectionModel::problem():
    // - «Сервер … перестал отвечать»: «Сменить сервер» opens «Серверы», «Скрыть» hides it;
    // - «Соединение потеряно»: «Подключить снова»;
    // - «Не удалось подключиться» with the start error: «Повторить», «Скрыть».
    // «Починить» (stage 3 of #1) has its place in the actions but stays hidden. The banner hides its insertion point
    // while there is no problem, so the column keeps no gap for it.
    class ProblemBanner : public Card {
        Q_OBJECT

    public:
        explicit ProblemBanner(QWidget *parent = nullptr);

    private:
        void refresh();

        LineIcon *m_icon;
        QLabel *m_title;
        QLabel *m_text;
        BannerAction *m_repair;
        BannerAction *m_primary;
        BannerAction *m_dismiss;
    };

}
