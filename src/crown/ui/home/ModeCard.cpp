#include "src/crown/ui/home/ModeCard.h"

#include "src/crown/connection/ConnectionModel.h"
#include "src/crown/modes/AutoMode.h"
#include "src/crown/modes/TrafficModes.h"
#include "src/crown/ui/SimpleWindow.h"
#include "src/crown/ui/routing/RoutingPage.h"

namespace Crown::Ui {

    ModeCard::ModeCard(QWidget *parent) : Card(parent) {
        connect(this, &Card::clicked, this, [this] {
            if (auto *window = qobject_cast<SimpleWindow *>(this->window())) {
                window->showSection(SimpleWindow::Section::Routing);
                window->routingPage()->openTab(RoutingPage::Tab::Mode);
            }
        });
        connect(TrafficModes::instance(), &TrafficModes::changed, this, &ModeCard::refresh);
        connect(ConnectionModel::instance(), &ConnectionModel::phaseChanged, this, &ModeCard::refresh);
        connect(AutoMode::instance(), &AutoMode::stateChanged, this, &ModeCard::refresh);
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
        QString title = TrafficModes::title(mode);
        QString subtitle;
        bool whitelists = mode == TrafficModes::Mode::Whitelist && live;
        switch (mode) {
            case TrafficModes::Mode::Auto: {
                // What the core's «Авто» found (the mockup's modeVals, Crown's ModeCard AUTO_*); the switch itself is
                // silent, only this card tells it (traffic-modes «Применение результата в режиме «Авто»»).
                if (phase == ConnectionModel::Phase::Off || phase == ConnectionModel::Phase::Disconnecting) {
                    subtitle = tr("The mode is chosen when you connect");
                    break;
                }
                switch (AutoMode::instance()->finding()) {
                    case AutoMode::Finding::Whitelist:
                        title = tr("Intelligence · Whitelists");
                        subtitle = tr("Whitelists found: all traffic through the VPN");
                        whitelists = true;
                        break;
                    case AutoMode::Finding::Normal:
                        title = tr("Intelligence · Standard");
                        subtitle = tr("Ordinary network: Russian sites go direct, the rest through the VPN");
                        break;
                    case AutoMode::Finding::NoInternet:
                        title = tr("Intelligence · Standard");
                        subtitle = tr("No internet in this network yet: checking again");
                        break;
                    case AutoMode::Finding::Checking:
                    case AutoMode::Finding::None:
                        subtitle = tr("Checking the network…");
                        break;
                }
                break;
            }
            case TrafficModes::Mode::Smart: subtitle = tr("Russian sites go direct, the rest through the VPN"); break;
            case TrafficModes::Mode::Whitelist: subtitle = tr("All traffic through the VPN except the local network"); break;
            case TrafficModes::Mode::Custom: subtitle = tr("Set in the classic interface"); break;
        }
        // The mockup's modeVals: the whitelist rules turn the card amber while they are in effect.
        if (const auto tone = whitelists ? Tone::Warning : Tone::Normal; tone != this->tone()) setTone(tone);
        setContent(QStringLiteral("route"), tr("Routing"), title, subtitle);
    }

}
