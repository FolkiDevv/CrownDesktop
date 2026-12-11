#pragma once

#include "src/crown/ui/widgets/Card.h"

class QLabel;

namespace Crown::Ui {

    class TextButton;

    // The hint outside the whitelist zone on «Главная» (#33, traffic-modes «Подсказка вне зоны белых списков», Crown's
    // WhitelistZoneCard): «Вы вне зоны белых списков» while the core warns (AutoMode::zoneWarning) that a configuration
    // for whitelists runs in a network without them. Two actions, «Включить «Авто»» first as the recommended one, and
    // «Включить «Умный»»; no way to keep the configuration without the hint. It hides its insertion point while there is
    // no warning, as the problem banner does.
    class WhitelistZoneCard : public Card {
        Q_OBJECT

    public:
        explicit WhitelistZoneCard(QWidget *parent = nullptr);

    private:
        void refresh();
        void leave(bool autoMode);

        LineIcon *m_icon;
        QLabel *m_title;
        QLabel *m_text;
        TextButton *m_auto;
        TextButton *m_smart;
    };

}
