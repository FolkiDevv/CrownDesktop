#include "src/crown/ui/home/ModeCard.h"

#include "src/crown/connection/ConnectionModel.h"
#include "src/crown/modes/TrafficModes.h"
#include "src/crown/ui/modes/TrafficModeDialog.h"

namespace Crown::Ui {

    ModeCard::ModeCard(QWidget *parent) : Card(parent) {
        connect(this, &Card::clicked, this, [this] { TrafficModeDialog::Open(this); });
        connect(TrafficModes::instance(), &TrafficModes::changed, this, &ModeCard::refresh);
        connect(ConnectionModel::instance(), &ConnectionModel::phaseChanged, this, &ModeCard::refresh);
        refresh();
    }

    void ModeCard::showEvent(QShowEvent *event) {
        Card::showEvent(event);
        // Back from the classic interface, whose routing menu reports nothing.
        TrafficModes::instance()->refresh();
    }

    void ModeCard::refresh() {
        const auto mode = TrafficModes::instance()->current();
        const auto phase = ConnectionModel::instance()->phase();
        const bool live = phase == ConnectionModel::Phase::Protected || phase == ConnectionModel::Phase::Reconnecting;
        QString subtitle;
        switch (mode) {
            case TrafficModes::Mode::Smart: subtitle = tr("Russian sites go direct, the rest through the VPN"); break;
            case TrafficModes::Mode::Whitelist: subtitle = tr("All traffic through the VPN except the local network"); break;
            case TrafficModes::Mode::Custom: subtitle = tr("Set in the classic interface"); break;
        }
        // The mockup's modeVals: «Белые списки» turns amber while it is in effect.
        if (const auto tone = mode == TrafficModes::Mode::Whitelist && live ? Tone::Warning : Tone::Normal; tone != this->tone()) setTone(tone);
        setContent(QStringLiteral("route"), tr("What goes through VPN"), TrafficModes::title(mode), subtitle);
    }

}
