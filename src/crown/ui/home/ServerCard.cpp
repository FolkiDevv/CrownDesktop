#include "src/crown/ui/home/ServerCard.h"

#include <QDateTime>
#include <QTimer>

#include "include/database/DatabaseManager.h"
#include "include/database/GroupsRepo.h"
#include "include/database/entities/Group.h"
#include "include/database/entities/Profile.h"
#include "include/engine/EngineEvents.h"
#include "src/crown/connection/ConnectionModel.h"
#include "src/crown/servers/Countries.h"
#include "src/crown/servers/CountryFromName.h"
#include "src/crown/servers/ServerCatalog.h"
#include "src/crown/servers/ServerChoice.h"
#include "src/crown/servers/ServerRounds.h"
#include "src/crown/ui/SimpleWindow.h"

namespace {

    // The fresh ping of a profile: > 0 ms, or a sentinel (see LatencyFreshness::Shown).
    int crownCardLatency(const Configs::Profile &profile) {
        return Crown::Servers::LatencyFreshness::Shown(profile.latency, profile.latency_at, QDateTime::currentSecsSinceEpoch());
    }

}

namespace Crown::Ui {

    ServerCard::ServerCard(QWidget *parent) : Card(parent), m_refreshTimer(new QTimer(this)) {
        connect(this, &Card::clicked, this, [this] {
            auto *window = qobject_cast<SimpleWindow *>(this->window());
            if (window == nullptr) return;
            window->showSection(ConnectionModel::instance()->hasServers() ? SimpleWindow::Section::Servers : SimpleWindow::Section::Add);
        });
        // Several of these come together (a choice reconnects); one refresh reads them all.
        m_refreshTimer->setSingleShot(true);
        m_refreshTimer->setInterval(50);
        connect(m_refreshTimer, &QTimer::timeout, this, &ServerCard::refresh);
        const auto later = [this] { m_refreshTimer->start(); };
        auto *model = ConnectionModel::instance();
        connect(model, &ConnectionModel::targetChanged, this, later);
        connect(model, &ConnectionModel::phaseChanged, this, later);
        auto *choice = Servers::ServerChoice::instance();
        connect(choice, &Servers::ServerChoice::changed, this, later);
        connect(choice, &Servers::ServerChoice::runningPickChanged, this, later);
        auto *events = Engine::EngineEvents::instance();
        connect(events, &Engine::EngineEvents::profilesChanged, this, later);
        connect(events, &Engine::EngineEvents::profilesRemoved, this, later);
        connect(events, &Engine::EngineEvents::groupsChanged, this, later);
        refresh();
    }

    void ServerCard::refresh() {
        const auto icon = QStringLiteral("globe");
        auto label = tr("Server");
        auto *model = ConnectionModel::instance();
        const auto profile = model->targetProfile();
        if (profile == nullptr) {
            setContent(icon, label, tr("No servers yet"), tr("Add one by a link from your VPN service"));
            return;
        }
        auto *choice = Servers::ServerChoice::instance();
        const auto phase = model->phase();
        const bool starting = phase == ConnectionModel::Phase::Connecting || phase == ConnectionModel::Phase::Reconnecting;
        const auto pingText = [](int latency) -> QString {
            if (latency > 0) return tr("%1 ms").arg(latency);
            if (latency == Servers::LatencyFreshness::kConnectOnly) return tr("Connects, no ping");
            if (Configs::Profile::IsUnavailable(latency)) return tr("No answer");
            return tr("Ping not measured yet");
        };

        // Off, the card names the choice of «Серверы» itself: its selector may not exist yet (made on the first
        // connection) or may have been deleted in the classic interface; connectNow() makes it either way.
        const bool off = phase == ConnectionModel::Phase::Off;
        const auto current = choice->current();
        const bool autoCard = off ? current.kind == Servers::Choice::Kind::Auto : choice->isAutoSelector(profile->id);
        const bool countryCard = off ? current.kind == Servers::Choice::Kind::Country
                                     : profile->id == choice->countryProfileId() && current.kind == Servers::Choice::Kind::Country;

        const auto active = autoCard || countryCard ? choice->runningPick() : profile;
        if (active && (phase == ConnectionModel::Phase::Protected || (off && !autoCard && !countryCard))) {
            const auto group = Configs::dataManager->groupsRepo->GetGroup(active->gid);
            if (group && group->url.trimmed().isEmpty()) label = tr("My server");
            else if (group && !off) {
                const auto name = group->name.simplified();
                if (!name.isEmpty()) label = tr("Server · %1").arg(name);
            }
        }

        if (autoCard) {
            if (starting) {
                setContent(icon, label, tr("Auto · checking the servers"), tr("Picking the fastest one"));
                return;
            }
            if (phase == ConnectionModel::Phase::Protected) {
                if (const auto pick = choice->runningPick(); pick != nullptr) {
                    const auto name = choice->displayName(pick);
                    // A stored ping says nothing once none of the servers answers (#192).
                    const int latency = model->autoExhausted() ? 0 : crownCardLatency(*pick);
                    setContent(icon, label, tr("Auto · %1").arg(name),
                               latency > 0 ? tr("%1 ms").arg(latency) : tr("The best working server"));
                    return;
                }
                setContent(icon, label, tr("Auto"), tr("The best working server"));
                return;
            }
            const int count = choice->autoServerCount(Servers::ServerCatalog::Load());
            setContent(icon, label, tr("Auto · best of %n", "", count), tr("We pick the fastest one when connecting"));
            return;
        }

        if (countryCard) {
            const auto name = Servers::Countries::Name(current.code);
            if (phase == ConnectionModel::Phase::Protected) {
                if (const auto pick = choice->runningPick(); pick != nullptr) {
                    const auto pickedName = Servers::CountryFromName::WithoutLeadingFlag(choice->displayName(pick));
                    // A stored ping says nothing once none of the servers answers (#192).
                    const int latency = model->autoExhausted() ? 0 : crownCardLatency(*pick);
                    setContent(icon, label, name,
                               latency > 0 ? QStringLiteral("%1 · %2").arg(pickedName, tr("%1 ms").arg(latency)) : pickedName);
                    return;
                }
            }
            // None of the country's servers answers: no ping, not even the best one stored (#192).
            if (model->autoExhausted()) {
                setContent(icon, label, name, tr("Best server of the country"));
                return;
            }
            int latency = 0;
            const auto snapshot = Servers::ServerCatalog::Load();
            if (const auto *row = snapshot.sections.findCountry(current.groupId, current.code); row != nullptr) {
                latency = row->bestLatency().value_or(0);
            }
            setContent(icon, label, name,
                       latency > 0 ? tr("Best server of the country · %1 ms").arg(latency) : tr("Best server of the country"));
            return;
        }

        setContent(icon, label, choice->displayName(profile), pingText(crownCardLatency(*profile)));
    }

    void ServerCard::showEvent(QShowEvent *event) {
        Card::showEvent(event);
        // Pings measured meanwhile («Серверы», the classic interface) come with no event of their own.
        refresh();
    }

}
