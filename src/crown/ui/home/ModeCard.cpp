#include "src/crown/ui/home/ModeCard.h"

namespace Crown::Ui {

    ModeCard::ModeCard(QWidget *parent) : Card(parent) {
        setClickable(false);
        setContent(QStringLiteral("route"), tr("What goes through VPN"), tr("Smart"), {}, false);
    }

}
