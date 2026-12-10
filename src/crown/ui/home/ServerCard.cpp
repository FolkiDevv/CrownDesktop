#include "src/crown/ui/home/ServerCard.h"

#include "include/database/entities/Profile.h"
#include "src/crown/connection/ConnectionModel.h"
#include "src/crown/ui/SimpleWindow.h"

namespace Crown::Ui {

    ServerCard::ServerCard(QWidget *parent) : Card(parent) {
        connect(this, &Card::clicked, this, [this] {
            auto *window = qobject_cast<SimpleWindow *>(this->window());
            if (window == nullptr) return;
            window->showSection(ConnectionModel::instance()->hasServers() ? SimpleWindow::Section::Servers : SimpleWindow::Section::Add);
        });
        connect(ConnectionModel::instance(), &ConnectionModel::targetChanged, this, &ServerCard::refresh);
        refresh();
    }

    void ServerCard::refresh() {
        const auto profile = ConnectionModel::instance()->targetProfile();
        if (profile == nullptr) {
            setContent(QStringLiteral("spark"), tr("Server"), tr("No servers yet"), tr("Add one by a link from your VPN service"));
            return;
        }
        QString ping;
        if (profile->latency > 0) ping = tr("%1 ms").arg(profile->latency);
        else if (profile->latency == Configs::kLatencyConnectOnly) ping = tr("Connects, no ping");
        else if (profile->IsUnavailable()) ping = tr("No answer");
        else ping = tr("Ping not measured yet");
        setContent(QStringLiteral("spark"), tr("Server"), profile->name, ping);
    }

}
