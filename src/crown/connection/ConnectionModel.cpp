#include "src/crown/connection/ConnectionModel.h"

#include <QLocale>
#include <QTimer>

#include "include/database/DatabaseManager.h"
#include "include/database/ProfilesRepo.h"
#include "include/database/SettingsRepo.h"
#include "include/database/entities/Profile.h"
#include "include/engine/EngineEvents.h"
#include "include/engine/EngineHost.h"
#include "include/engine/connection/ConnectionManager.h"
#include "include/engine/services/StatsService.h"
#include "include/engine/supervisor/CoreSupervisor.h"
#include "include/engine/tests/TestRunner.h"
#include "include/global/Configs.hpp"
#include "include/stats/autoselector/AutoSelectorMonitor.hpp"
#include "src/crown/managed/ManagedProfiles.h"
#include "src/crown/servers/ServerChoice.h"

namespace Crown {

    ConnectionModel *ConnectionModel::instance() {
        // Never destroyed: the engine it listens to outlives the app object too.
        static auto *model = new ConnectionModel;
        return model;
    }

    ConnectionModel::ConnectionModel(QObject *parent) : QObject(parent), m_checkTimer(new QTimer(this)) {
        m_checkTimer->setSingleShot(true);
        connect(m_checkTimer, &QTimer::timeout, this, &ConnectionModel::runCheck);

        auto *host = Engine::host();
        auto *connection = host->connection();
        connect(connection, &Engine::ConnectionManager::connectionStateChanged, this, &ConnectionModel::onState);
        connect(connection, &Engine::ConnectionManager::startFinished, this,
                [this](quint64 serial, int, Engine::StartOutcome outcome, const QString &error) { onStartFinished(serial, outcome, error); });
        // Direct only (the engine's rule): the profile a start is building, whoever asked for it.
        connect(connection, &Engine::ConnectionManager::startDispatching, this, [this](quint64, int profileId) {
            m_startingId = profileId;
            // Any start (the boot start, the classic interface) replaces a choice made while off.
            m_selectedId = -1;
            emit targetChanged();
        }, Qt::DirectConnection);
        connect(connection, &Engine::ConnectionManager::statusChanged, this, &ConnectionModel::targetChanged);
        connect(host->stats(), &Engine::StatsService::trafficSampled, this, [this](const Stats::TrafficSample &sample) {
            if (!sample.coreRunning) return;
            // Everything that passed the core: the proxy lines and the direct one.
            m_down = sample.proxyDown + sample.directDown;
            m_up = sample.proxyUp + sample.directUp;
            m_hasRates = true;
            emit ratesChanged();
        });
        connect(host->stats(), &Engine::StatsService::trafficStopped, this, &ConnectionModel::clearRates);
        connect(host->supervisor(), &Engine::CoreSupervisor::coreExited, this, &ConnectionModel::onCoreExited);
        if (Stats::autoSelectorMonitor != nullptr) {
            // Emitted on the monitor's poll thread: queued to this object's.
            connect(Stats::autoSelectorMonitor, &Stats::AutoSelectorMonitor::updated, this, &ConnectionModel::refreshAutoExhausted,
                    Qt::QueuedConnection);
        }

        auto *events = Engine::EngineEvents::instance();
        connect(events, &Engine::EngineEvents::profilesChanged, this, &ConnectionModel::refreshServers);
        connect(events, &Engine::EngineEvents::profilesRemoved, this, &ConnectionModel::refreshServers);
        connect(events, &Engine::EngineEvents::groupsChanged, this, &ConnectionModel::refreshServers);
        connect(events, &Engine::EngineEvents::subscriptionFinished, this, &ConnectionModel::refreshServers);

        refreshServers();
        onState(connection->connectionState());
    }

    bool ConnectionModel::buttonStops() const {
        return m_phase == Phase::Connecting || m_phase == Phase::Protected || m_phase == Phase::Reconnecting;
    }

    ConnectionModel::Problem ConnectionModel::problem() const {
        // As HomeStatus.problem() in Crown for Android: a connected server that does not answer, or an auto selector none
        // of whose servers does; otherwise a loss, which a working connection hides again.
        if (m_phase == Phase::Protected) {
            return ServerHealth::NotResponding(m_failures, m_autoExhausted, m_serverProblemHidden) ? Problem::ServerNotResponding
                                                                                                   : Problem::None;
        }
        if (m_lost) return Problem::ConnectionLost;
        if (!m_startError.isEmpty() && m_phase == Phase::Off) return Problem::StartFailed;
        return Problem::None;
    }

    QString ConnectionModel::problemText() const {
        switch (problem()) {
            case Problem::ServerNotResponding: {
                if (m_failures >= kFailuresForBanner) return m_serverName;
                // An exhausted auto selector before its pick failed a check here: the server it runs now, if any.
                const auto checked = checkedProfile();
                return checked != nullptr ? checked->name : QString();
            }
            case Problem::StartFailed: return m_startError;
            default: return {};
        }
    }

    qint64 ConnectionModel::connectedMs() const {
        if (!m_since.isValid() || (m_phase != Phase::Protected && m_phase != Phase::Reconnecting)) return 0;
        return m_since.elapsed();
    }

    std::shared_ptr<Configs::Profile> ConnectionModel::targetProfile() const {
        auto *connection = Engine::host()->connection();
        if (auto running = connection->runningSnapshot(); running != nullptr) return running;
        const auto &profiles = Configs::dataManager->profilesRepo;
        if (m_startingId >= 0 && (m_phase == Phase::Connecting || m_phase == Phase::Reconnecting)) {
            if (auto profile = profiles->GetProfile(m_startingId); profile != nullptr) return profile;
        }
        // Crown's own selectors alone are no servers to connect to.
        if (!m_hasServers) return nullptr;
        // selectServer() while off («Починка» switches the server and puts it back): until a start, before the choice.
        if (m_selectedId >= 0) {
            if (auto profile = profiles->GetProfile(m_selectedId); profile != nullptr) return profile;
        }
        // The choice of «Серверы» (#40): «Авто», a country's selector or a server.
        if (const int chosen = Servers::ServerChoice::instance()->storedTarget(); chosen >= 0) {
            if (auto profile = profiles->GetProfile(chosen); profile != nullptr) return profile;
        }
        if (const int last = connection->resolveLastProfile(); last >= 0) {
            if (auto profile = profiles->GetProfile(last); profile != nullptr) return profile;
        }
        const int service = Managed::ServiceGroupId();
        for (const int id : profiles->GetAllProfileIds()) {
            if (auto profile = profiles->GetProfile(id); profile != nullptr && profile->gid != service) return profile;
        }
        return nullptr;
    }

    void ConnectionModel::toggle() {
        if (m_phase == Phase::Off) connectNow();
        else if (buttonStops()) disconnectNow();
    }

    void ConnectionModel::connectNow() {
        // A server selectServer() set while off goes first; then the choice of «Серверы», its managed selector made or put
        // back first; without one, what targetProfile() names.
        auto *choice = Servers::ServerChoice::instance();
        int targetId = -1;
        // A Crown selector goes through prepareTarget(), which puts it back if it was edited in the classic interface.
        if (m_selectedId >= 0 && !choice->isManagedSelector(m_selectedId) &&
            Configs::dataManager->profilesRepo->GetProfile(m_selectedId) != nullptr) {
            targetId = m_selectedId;
        }
        if (targetId < 0) targetId = choice->prepareTarget();
        if (targetId < 0) {
            const auto target = targetProfile();
            if (target == nullptr) return;
            targetId = target->id;
        }
        m_lost = false;
        m_startError.clear();
        m_failures = 0;
        m_serverProblemHidden = false;
        m_userStopping = false;
        m_reconnecting = false;
        emit problemChanged();
        start(targetId);
    }

    void ConnectionModel::start(int profileId) {
        auto *connection = Engine::host()->connection();
        m_startingId = profileId;
        m_selectedId = -1;
        m_pendingSerial = connection->nextStartSerial();
        // Unattended: its failure comes back through startFinished and shows in the window, not in Throne's dialogs.
        connection->start(Engine::StartRequest{profileId, false, m_pendingSerial});
        onState(connection->connectionState());
    }

    void ConnectionModel::disconnectNow() {
        m_userStopping = true;
        m_reconnecting = false;
        m_pendingSerial = 0;
        m_startError.clear();
        m_lost = false;
        m_failures = 0;
        m_serverProblemHidden = false;
        // A stop during a start cancels it: the engine holds the stop until the start ends, then stops what it started.
        Engine::host()->connection()->stop(Engine::StopOptions{.manual = true, .interactive = false});
        onState(Engine::host()->connection()->connectionState());
        emit problemChanged();
    }

    void ConnectionModel::reconnect(int profileId) {
        if (profileId < 0) return;
        m_reconnecting = m_phase == Phase::Protected || m_phase == Phase::Reconnecting;
        m_userStopping = false;
        m_startError.clear();
        // Another server: its own checks (the time goes on).
        m_failures = 0;
        m_serverProblemHidden = false;
        start(profileId);
    }

    bool ConnectionModel::reconnectThrough(const std::function<bool(quint64 serial)> &restart) {
        auto *connection = Engine::host()->connection();
        const bool live = m_phase == Phase::Protected || m_phase == Phase::Reconnecting;
        const auto running = targetProfile();
        const quint64 serial = connection->nextStartSerial();
        const quint64 previousSerial = m_pendingSerial;
        const bool previousReconnecting = m_reconnecting;
        const bool previousStopping = m_userStopping;
        const QString previousError = m_startError;
        const int previousStartingId = m_startingId;
        // Set before the call: the engine may report the start, or its failure, from inside it.
        m_pendingSerial = serial;
        m_reconnecting = live;
        m_userStopping = false;
        m_startError.clear();
        if (running != nullptr) m_startingId = running->id;
        if (!restart(serial)) {
            m_pendingSerial = previousSerial;
            m_reconnecting = previousReconnecting;
            m_userStopping = previousStopping;
            m_startError = previousError;
            m_startingId = previousStartingId;
            return false;
        }
        onState(connection->connectionState());
        return true;
    }

    void ConnectionModel::selectServer(int profileId) {
        if (profileId < 0) return;
        if (m_phase != Phase::Off && m_phase != Phase::Disconnecting) {
            reconnect(profileId);
            return;
        }
        m_selectedId = profileId;
        // remember_id is the resume target: an engine with remember_enable starts it at launch. Only one that is set
        // follows the choice (the connection a killed client was running goes back to the old server); a stopped one
        // (-1) stays stopped.
        auto *settings = Configs::dataManager->settingsRepo.get();
        if (settings->remember_id >= 0 && settings->remember_id != profileId) {
            settings->remember_id = profileId;
            settings->Save();
        }
        emit targetChanged();
    }

    void ConnectionModel::dismissProblem() {
        switch (problem()) {
            case Problem::ServerNotResponding: m_serverProblemHidden = true; break;
            case Problem::StartFailed: m_startError.clear(); break;
            case Problem::ConnectionLost: m_lost = false; break;
            case Problem::None: return;
        }
        emit problemChanged();
    }

    void ConnectionModel::setHomeVisible(bool visible) {
        if (visible == m_homeVisible) return;
        m_homeVisible = visible;
        updateChecks();
    }

    void ConnectionModel::onState(Engine::ConnectionState state) {
        m_state = state;
        Phase next = m_phase;
        switch (state) {
            case Engine::ConnectionState::Idle:
                // A start of ours can wait while the engine stays idle: an auto-selector's ranking, an arming kill
                // switch, a core that is (re)starting. It is still connecting, and the button cancels it.
                if (m_pendingSerial != 0 && !m_userStopping) {
                    next = m_reconnecting ? Phase::Reconnecting : Phase::Connecting;
                    break;
                }
                next = Phase::Off;
                m_userStopping = false;
                m_reconnecting = false;
                break;
            case Engine::ConnectionState::Connecting:
                next = m_userStopping ? Phase::Disconnecting : m_reconnecting ? Phase::Reconnecting : Phase::Connecting;
                break;
            case Engine::ConnectionState::Running:
                // reconnect() whose start the engine still holds (ranking, kill switch): the old profile runs meanwhile.
                if (m_pendingSerial != 0 && m_reconnecting && !m_userStopping) {
                    next = Phase::Reconnecting;
                    break;
                }
                next = m_userStopping ? Phase::Disconnecting : Phase::Protected;
                if (!m_userStopping) {
                    m_reconnecting = false;
                    m_lost = false;
                    m_startError.clear();
                }
                break;
            case Engine::ConnectionState::Stopping:
                next = m_userStopping ? Phase::Disconnecting : m_reconnecting ? Phase::Reconnecting : Phase::Disconnecting;
                break;
        }
        setPhase(next);
    }

    void ConnectionModel::setPhase(Phase phase) {
        const Phase previous = m_phase;
        if (phase == previous) {
            emit problemChanged();
            return;
        }
        // Only a connection that was up can be lost; a start that fails is a start error.
        const bool wasUp = previous == Phase::Protected || previous == Phase::Reconnecting;
        const bool up = phase == Phase::Protected || phase == Phase::Reconnecting;
        if (wasUp && !up && !m_userStopping) m_droppedAt.start();
        if (phase == Phase::Off || phase == Phase::Protected) m_startingId = -1;
        if (phase == Phase::Protected && previous != Phase::Reconnecting) {
            // A fresh connection: its own time, its own checks.
            m_since.start();
            m_failures = 0;
            m_serverProblemHidden = false;
        }
        if (phase == Phase::Off) {
            m_since.invalidate();
            m_failures = 0;
            m_serverProblemHidden = false;
        }
        m_phase = phase;
        // Read now, not at the monitor's next poll: a connection that ends drops it, a protected one may have it already.
        m_autoExhausted = false;
        m_exhaustedGate.reset();
        refreshAutoExhausted();
        updateChecks();
        emit phaseChanged();
        emit problemChanged();
        emit targetChanged();
    }

    void ConnectionModel::onStartFinished(quint64 serial, Engine::StartOutcome outcome, const QString &error) {
        const bool ours = serial != 0 && serial == m_pendingSerial;
        if (ours) m_pendingSerial = 0;
        switch (outcome) {
            case Engine::StartOutcome::Started:
            case Engine::StartOutcome::Superseded:
            case Engine::StartOutcome::Exiting:
                break;
            case Engine::StartOutcome::Busy:
                // A start refused while another one or a stop runs: that one decides what the screen shows, unless
                // the screen ends up off with nothing to say why.
                onState(Engine::host()->connection()->connectionState());
                if (m_phase == Phase::Off) {
                    m_startError = startErrorText(outcome, error);
                    emit problemChanged();
                }
                return;
            default:
                m_reconnecting = false;
                m_startError = startErrorText(outcome, error);
                break;
        }
        onState(Engine::host()->connection()->connectionState());
    }

    void ConnectionModel::onCoreExited() {
        // The engine runs its crash stop before it reports the exit, so the connection has usually just dropped.
        const bool live = m_phase == Phase::Protected || m_phase == Phase::Reconnecting;
        const bool justDropped = m_droppedAt.isValid() && m_droppedAt.elapsed() < kLossWindowMs;
        if (m_userStopping || (!live && !justDropped)) return;
        m_lost = true;
        m_droppedAt.invalidate();
        emit problemChanged();
    }

    void ConnectionModel::refreshServers() {
        // Any profile outside Crown's service group (Crown::Managed): the managed selectors are not the user's servers.
        const auto &profiles = Configs::dataManager->profilesRepo;
        const int service = Managed::ServiceGroupId();
        bool has = false;
        for (const int id : profiles->GetAllProfileIds()) {
            const auto profile = profiles->GetProfile(id);
            if (profile != nullptr && profile->gid != service) {
                has = true;
                break;
            }
        }
        m_hasServers = has;
        emit targetChanged();
    }

    void ConnectionModel::updateChecks() {
        // With the window hidden too while an auto selector reports none of its servers answering (counted or not): the
        // first check that answers ends the tray's problem, not the selector's next recheck round, and a check that fails
        // again brings it back (#192).
        const bool wanted = m_phase == Phase::Protected && (m_homeVisible || m_exhaustedGate.reported());
        if (!wanted) {
            if (m_checksRunning) {
                m_checksRunning = false;
                m_checkTimer->stop();
                // A check still running reports to a generation nobody waits for.
                ++m_checkGen;
            }
            return;
        }
        if (m_checksRunning) return;
        m_checksRunning = true;
        m_checkTimer->start(kFirstCheckMs);
    }

    ServerHealth::SelectorState ConnectionModel::selectorState() {
        ServerHealth::SelectorState state;
        auto *monitor = Stats::autoSelectorMonitor;
        if (monitor == nullptr || !monitor->Active()) return state;
        const auto view = monitor->Snapshot();
        state.valid = view.valid;
        state.selectorId = view.profileID;
        state.selectedId = view.selectedProfileID;
        state.suspended = view.suspended;
        state.exhaustedSinceMs = view.exhaustedSinceMs;
        return state;
    }

    std::shared_ptr<Configs::Profile> ConnectionModel::checkedProfile() const {
        const auto running = Engine::host()->connection()->runningSnapshot();
        if (running == nullptr) return nullptr;
        const bool selector = running->type == QStringLiteral("autoselector");
        if (!selector) return running;
        // Crown's selectors: the pick the home screen shows, the whitelist rules' copy of «Авто» included.
        auto *choice = Servers::ServerChoice::instance();
        const auto pick = choice->isManagedSelector(running->id) ? choice->runningPick() : nullptr;
        const int id = ServerHealth::CheckedId(running->id, true, pick != nullptr ? pick->id : -1, selectorState());
        if (pick != nullptr && pick->id == id) return pick;
        return id >= 0 ? Configs::dataManager->profilesRepo->GetProfile(id) : nullptr;
    }

    void ConnectionModel::refreshAutoExhausted() {
        bool reported = false;
        if (m_phase == Phase::Protected) {
            const auto running = Engine::host()->connection()->runningSnapshot();
            reported = running != nullptr && ServerHealth::Exhausted(selectorState(), running->id);
        }
        const bool wasReported = m_exhaustedGate.reported();
        const bool exhausted = m_exhaustedGate.report(reported);
        bool changed = exhausted != m_autoExhausted;
        m_autoExhausted = exhausted;
        // The selector found a working server (or holds the network down) while the window is hidden: the failures the
        // hidden checks counted say nothing any more, and no check runs that could clear them.
        if (wasReported && !reported && !m_homeVisible && m_failures > 0) {
            m_failures = 0;
            changed = true;
        }
        // The banner names the pick, which the selector may change while none of its servers answers.
        const auto checked = m_autoExhausted ? checkedProfile() : nullptr;
        const int pickId = checked != nullptr ? checked->id : -1;
        if (m_autoExhausted && pickId != m_exhaustedPickId) changed = true;
        m_exhaustedPickId = pickId;
        updateChecks();
        if (!changed) return;
        emit problemChanged();
        // The home screen's server card shows no ping of a server that does not answer.
        emit targetChanged();
    }

    void ConnectionModel::runCheck() {
        if (!m_checksRunning) return;
        // The running server, or the pick of a running auto selector: the engine does not URL-test a selector. One without
        // a pick yet is checked again a little later.
        const auto checked = checkedProfile();
        if (checked == nullptr) {
            m_checkTimer->start(kCheckRetryMs);
            return;
        }
        const quint64 gen = ++m_checkGen;
        const int profileId = checked->id;
        // Written by the result hook on the main thread; read once the session ended, on the main thread as well.
        auto latency = std::make_shared<std::optional<int>>();
        auto onResult = [latency, profileId](const std::shared_ptr<Configs::Profile> &profile) {
            if (profile != nullptr && profile->id == profileId) *latency = profile->latency;
        };
        // onFinished runs on a test thread, after every result hook ran on the main thread.
        auto onFinished = [this, gen, profileId, latency] {
            QMetaObject::invokeMethod(this, [this, gen, profileId, latency] { onCheckDone(gen, profileId, *latency); }, Qt::QueuedConnection);
        };
        // A URL test of the running server through the engine's TestRunner, unattended: a busy session (a test the user
        // runs) just skips this check.
        Engine::host()->tests()->runUrlTests({profileId}, onFinished, false, onResult);
    }

    void ConnectionModel::onCheckDone(quint64 gen, int profileId, std::optional<int> latency) {
        if (gen != m_checkGen || !m_checksRunning) return;
        const int failuresBefore = m_failures;
        const bool hiddenBefore = m_serverProblemHidden;
        const bool exhaustedBefore = m_autoExhausted;
        if (latency.has_value()) {
            if (*latency > 0) {
                m_failures = 0;
                m_serverProblemHidden = false;
                // The server answers: an auto selector's report of none answering ends here, not at its next recheck
                // round, which may be minutes away.
                m_exhaustedGate.answered();
                m_autoExhausted = m_exhaustedGate.counts();
            } else if (Configs::Profile::IsUnavailable(*latency)) {
                ++m_failures;
                // Down again within the same report of the selector.
                m_exhaustedGate.failed();
                m_autoExhausted = m_exhaustedGate.counts();
                if (const auto profile = Configs::dataManager->profilesRepo->GetProfile(profileId); profile != nullptr) {
                    m_serverName = profile->name;
                }
            }
            // kLatencyConnectOnly: an endpoint whose tunnel is up failed the probe, which says nothing either way.
            emit targetChanged();
        }
        if (m_failures != failuresBefore || m_serverProblemHidden != hiddenBefore || m_autoExhausted != exhaustedBefore) {
            emit problemChanged();
        }
        m_checkTimer->start(m_failures > 0 ? kCheckRetryMs : kCheckIntervalMs);
    }

    void ConnectionModel::clearRates() {
        if (!m_hasRates) return;
        m_hasRates = false;
        m_down = 0;
        m_up = 0;
        emit ratesChanged();
    }

    QString ConnectionModel::formatDuration(qint64 ms) {
        const qint64 total = qMax<qint64>(0, ms / 1000);
        const qint64 h = total / 3600;
        const qint64 m = total % 3600 / 60;
        const qint64 s = total % 60;
        if (h > 0) {
            return QStringLiteral("%1:%2:%3").arg(h).arg(m, 2, 10, QLatin1Char('0')).arg(s, 2, 10, QLatin1Char('0'));
        }
        return QStringLiteral("%1:%2").arg(m).arg(s, 2, 10, QLatin1Char('0'));
    }

    QString ConnectionModel::formatRate(double bytesPerSecond) {
        const double rate = qMax(0.0, bytesPerSecond);
        const QLocale locale;
        if (rate >= 1024.0 * 1024.0) {
            return tr("%1 MB/s").arg(locale.toString(rate / (1024.0 * 1024.0), 'f', 1));
        }
        if (rate >= 1024.0) return tr("%1 KB/s").arg(locale.toString(qRound(rate / 1024.0)));
        return tr("%1 B/s").arg(locale.toString(qRound(rate)));
    }

    QString ConnectionModel::startErrorText(Engine::StartOutcome outcome, const QString &error) {
        if (outcome == Engine::StartOutcome::TunFailed && Configs::KnownAdmin() == false &&
            !Configs::dataManager->settingsRepo->disable_privilege_req) {
            return tr("TUN needs administrator rights, and Crown's core does not have them now. Try again: Crown will ask for them.");
        }
        if (!error.trimmed().isEmpty()) return error.trimmed();
        switch (outcome) {
            case Engine::StartOutcome::NotFound: return tr("The server was not found. Choose another one.");
            case Engine::StartOutcome::GroupUnavailable: return tr("The server's group is not available.");
            case Engine::StartOutcome::KillSwitchInactive: return tr("The kill switch is not active, so Crown cannot connect.");
            case Engine::StartOutcome::CoreUnavailable: return tr("Crown's core does not answer. Try again in a few seconds.");
            case Engine::StartOutcome::Busy: return tr("Another connection is starting or stopping. Try again in a few seconds.");
            case Engine::StartOutcome::ExtraCoreBlocked: return tr("The kill switch did not let the server's extra core through.");
            case Engine::StartOutcome::GeoAssetsMissing: return tr("The routing rule files are missing.");
            default: return tr("Crown could not connect.");
        }
    }

}
