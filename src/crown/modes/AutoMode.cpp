#include "src/crown/modes/AutoMode.h"

#include <QCoreApplication>
#include <QJsonArray>
#include <QJsonObject>
#include <QMutex>
#include <QPointer>
#include <QRegularExpression>
#include <QSemaphore>
#include <QThreadPool>
#include <QTimer>

#include <utility>

#include "include/api/RPC.h"
#include "include/configs/ConfigBuild.h"
#include "include/configs/RouteRuleOrigin.h"
#include "include/configs/generate_internal.h"
#include "include/database/entities/Profile.h"
#include "include/database/entities/RouteProfile.h"
#include "include/global/Utils.hpp"
#include "include/crown/api/CrownApi.h"
#include "src/crown/CheckConfig.h"
#include "src/crown/CrownSettings.h"
#include "src/crown/autoselector/PollPacer.h"
#include "src/crown/connection/ConnectionModel.h"
#include "src/crown/modes/TrafficModes.h"

namespace {

    struct CrownAutoInputsStore {
        QMutex mu;
        Crown::AutoMode::Inputs inputs;
    };

    CrownAutoInputsStore &crownAutoInputs() {
        static CrownAutoInputsStore store;
        return store;
    }

    // The calls that change the watcher go one after the other, in the order the user made the choices: a check must
    // reach the core after the mode it was asked for. Never destroyed: a call may still run at exit.
    QThreadPool *crownAutoSerial() {
        static auto *pool = [] {
            auto *p = new QThreadPool;
            p->setMaxThreadCount(1);
            p->setExpiryTimeout(-1);
            return p;
        }();
        return pool;
    }

    QString crownAutoCoreMode(Crown::TrafficModes::Mode mode) {
        switch (mode) {
            case Crown::TrafficModes::Mode::Auto: return QStringLiteral("auto");
            case Crown::TrafficModes::Mode::Smart: return QStringLiteral("smart");
            case Crown::TrafficModes::Mode::Whitelist: return QStringLiteral("whitelist");
            case Crown::TrafficModes::Mode::Custom: return {};
        }
        return {};
    }

    // A plain server for whitelists (traffic-modes «Проверка сети при настройках для белых списков»): not an
    // auto-selector, whose «Авто» follows the network by itself, and named by the core's tier filter of the servers for
    // whitelists (CrownGetCheckConfig). Main thread.
    bool crownAutoPlainWhitelistServerOf(const std::shared_ptr<Configs::Profile> &profile) {
        if (profile == nullptr || profile->outbound == nullptr || profile->AutoSelector() != nullptr) return false;
        static QString compiledFor;
        static QRegularExpression pattern;
        const auto text = Crown::CheckConfig::WhitelistTierPattern();
        if (text.isEmpty()) return false;
        if (text != compiledFor) {
            compiledFor = text;
            pattern = QRegularExpression(text, QRegularExpression::CaseInsensitiveOption);
        }
        return pattern.isValid() && pattern.match(profile->outbound->name.trimmed()).hasMatch();
    }

    void crownAutoLog(const QString &line) {
        MW_show_log(QStringLiteral("[Crown] ") + line);
    }

    // Blocking; any thread. The mode goes first: a check the session starts with is discarded under another mode.
    void crownAutoSendMode(const Crown::AutoMode::Inputs &inputs) {
        bool ok = false;
        QString error;
        Crown::API::SetTrafficMode(::API::defaultClient, &ok, inputs.mode, inputs.revision, inputs.whitelistServerSelected, &error);
        if (!ok) crownAutoLog(QStringLiteral("The core did not take the traffic mode (%1)").arg(error));
    }

    void crownAutoSendSession(bool active) {
        bool ok = false;
        QString error;
        Crown::API::SetSession(::API::defaultClient, &ok, active, &error);
        if (!ok) crownAutoLog(QStringLiteral("The core did not take the «Auto» session (%1)").arg(error));
    }

}

namespace Crown {

    AutoMode *AutoMode::instance() {
        // Never destroyed, as the traffic modes it follows.
        static auto *mode = new AutoMode;
        return mode;
    }

    AutoMode::AutoMode(QObject *parent) : QObject(parent), m_pollTimer(new QTimer(this)) {
        m_pollTimer->setSingleShot(true);
        connect(m_pollTimer, &QTimer::timeout, this, &AutoMode::poll);
        auto *modes = TrafficModes::instance();
        auto *model = ConnectionModel::instance();
        // A mode or a server chosen anywhere (the classic interface too) reaches the core; only the user's own choices
        // here ask for a check (afterChoice).
        connect(modes, &TrafficModes::changed, this, [this] { pushInputs(false); });
        connect(model, &ConnectionModel::targetChanged, this, [this] { pushInputs(false); });
        connect(model, &ConnectionModel::phaseChanged, this, &AutoMode::onPhase);
        // New keywords of servers for whitelists may make the chosen server one, or stop it being one. The keywords' own
        // cache hooks the same signal on its first read: read them now, so it runs ahead of this.
        Crown::CheckConfig::WlKeywords();
        connect(CrownSettings::instance(), &CrownSettings::changed, this, [this](const QString &key) {
            if (key == Crown::CheckConfig::SettingsKey) pushInputs(false);
        });
        pushInputs(false);
        onPhase();
    }

    bool AutoMode::PlainWhitelistServer(const std::shared_ptr<Configs::Profile> &profile) {
        return crownAutoPlainWhitelistServerOf(profile);
    }

    AutoMode::Inputs AutoMode::CurrentInputs() {
        auto &store = crownAutoInputs();
        QMutexLocker lock(&store.mu);
        return store.inputs;
    }

    void AutoMode::pushInputs(bool userChoice) {
        Inputs next;
        next.mode = crownAutoCoreMode(TrafficModes::instance()->current());
        next.whitelistServerSelected = PlainWhitelistServer(ConnectionModel::instance()->targetProfile());
        next.smartRouteId = TrafficModes::SmartRouteId();
        bool send = false;
        {
            auto &store = crownAutoInputs();
            QMutexLocker lock(&store.mu);
            const auto &current = store.inputs;
            send = next.mode != current.mode || next.whitelistServerSelected != current.whitelistServerSelected;
            // A new choice of the user discards a check started under the one before, even of the same mode.
            next.revision = current.revision + (send || userChoice ? 1 : 0);
            send = send || userChoice;
            store.inputs = next;
        }
        if (!send) return;
        crownAutoSerial()->start([next] { crownAutoSendMode(next); });
    }

    void AutoMode::StartSession(const char *when) {
        // In the queue of the other calls, and waited for: a SetSession(false) of the previous connection or an older mode
        // still queued must not reach the core after this start's.
        QSemaphore sent;
        const QString moment = QLatin1String(when);
        crownAutoSerial()->start([&sent, moment] {
            crownAutoSendMode(CurrentInputs());
            bool ok = false;
            QString error;
            Crown::API::SetSession(::API::defaultClient, &ok, true, &error);
            if (!ok) crownAutoLog(QStringLiteral("The core did not start the «Auto» session %1 (%2)").arg(moment, error));
            sent.release();
        });
        sent.acquire();
    }

    int AutoMode::OverlayRouteIndex(const QList<Configs::RouteRuleOrigin> &origins, int routeRules) {
        if (origins.isEmpty() || origins.size() != routeRules) return -1;
        using Kind = Configs::RouteRuleOriginKind;
        int head = 0;
        for (int i = 0; i < origins.size(); ++i) {
            switch (origins[i].kind) {
                case Kind::ProfileRule:
                case Kind::RawRule:
                case Kind::AdBlock:
                    return i;
                case Kind::L3Bridge:
                    // The L3 bridge's direct twin of the profile rule after it (generate_route withL3BridgeTwins): the
                    // overlay goes ahead of the pair.
                    if (i + 1 < origins.size() && (origins[i + 1].kind == Kind::ProfileRule || origins[i + 1].kind == Kind::RawRule ||
                                                   origins[i + 1].kind == Kind::AdBlock)) {
                        return i;
                    }
                    break;
                case Kind::XrayBridge:
                case Kind::ExtraCore:
                case Kind::SystemDns:
                case Kind::Sniff:
                case Kind::Resolve:
                case Kind::DnsHijack:
                case Kind::DnsInboundReject:
                    // The generator's head rules: they stay ahead of the overlay.
                    if (head == i) head = i + 1;
                    break;
                default:
                    break;
            }
        }
        // A profile without rules of its own: right after the head rules.
        return head;
    }

    int AutoMode::OverlayDnsIndex(int profileDnsRuleIndex, int dnsRules) {
        if (dnsRules < 0) return -1;
        // A custom DNS object has no mark: its rules stay ahead.
        const int index = profileDnsRuleIndex < 0 ? dnsRules : profileDnsRuleIndex;
        return index <= dnsRules ? index : -1;
    }

    bool AutoMode::PrepareStart(crown::PrepareStartRequest &request, const Configs::BuildConfigResult &result) {
        const auto inputs = CurrentInputs();
        // Again: a Stop between the start of the build and this Start (a switch, a reload) ended the session.
        StartSession("at the start");
        // The managed «Умный» carries the overlay whatever the mode (Crown's AutoRegime.overlayFor): «Авто» ↔ «Умный» then
        // switches the clash mode of the running core instead of rebuilding.
        if (inputs.smartRouteId < 0 || result.routeId != inputs.smartRouteId) return false;
        const auto route = result.coreConfig.value(QStringLiteral("route")).toObject();
        const auto dns = result.coreConfig.value(QStringLiteral("dns")).toObject();
        const int routeIndex = OverlayRouteIndex(result.routeRuleOrigins, static_cast<int>(route.value(QStringLiteral("rules")).toArray().size()));
        const int dnsIndex = OverlayDnsIndex(result.profileDnsRuleIndex, static_cast<int>(dns.value(QStringLiteral("rules")).toArray().size()));
        if (routeIndex < 0 || dnsIndex < 0) {
            crownAutoLog(QStringLiteral("No place for the whitelist rules in this config (route %1, DNS %2): «Auto» cannot switch it").arg(routeIndex).arg(dnsIndex));
            return false;
        }
        namespace tags = Configs::gen::tags;
        request.overlay = true;
        request.overlay_route_index = routeIndex;
        request.overlay_dns_index = dnsIndex;
        request.overlay_remote_dns_disable_ipv6 = Configs::RouteDns::OfRoute(result.routeId).remote_dns_disable_ipv6;
        crown::OverlayTags overlayTags;
        overlayTags.direct = tags::direct;
        overlayTags.proxy = tags::proxy;
        overlayTags.dns_remote = tags::dnsRemote;
        overlayTags.dns_local = tags::dnsLocal;
        overlayTags.dns_direct = tags::dnsDirect;
        request.overlay_tags = overlayTags;
        return true;
    }

    void AutoMode::NoteOverlay(Configs::BuildConfigResult &result, int routeIndex) {
        if (routeIndex < 0 || routeIndex > result.routeRuleOrigins.size()) return;
        // As Crown's RouteRuleOrigin(PROFILE_RULE, -1, overlay.name): the route tester names both rules after it.
        const auto name = QCoreApplication::translate("Crown::AutoMode", "Whitelists");
        const Configs::RouteRuleOrigin origin{Configs::RouteRuleOriginKind::ProfileRule, -1, name};
        result.routeRuleOrigins.insert(routeIndex, origin);
        result.routeRuleOrigins.insert(routeIndex, origin);
    }

    void AutoMode::afterChoice(bool chooseAuto) {
        m_checkPending = m_checkPending || chooseAuto;
        if (m_choicePending) return;
        m_choicePending = true;
        // After the choice settled: select() and choose() emit their signals and may call this twice.
        QTimer::singleShot(0, this, &AutoMode::flushChoice);
    }

    void AutoMode::flushChoice() {
        const bool chooseAuto = std::exchange(m_checkPending, false);
        m_choicePending = false;
        pushInputs(true);
        const auto inputs = CurrentInputs();
        // «Авто», or a configuration for whitelists: checks run for it in any mode (traffic-modes «Проверка сети при
        // настройках для белых списков»). Without a session the core checks at the next one.
        const bool whitelists = inputs.mode == QLatin1String("whitelist") || inputs.whitelistServerSelected;
        if (chooseAuto || whitelists) {
            const QString reason = chooseAuto ? QStringLiteral("auto chosen") : QStringLiteral("whitelist configuration chosen");
            crownAutoSerial()->start([reason] {
                bool ok = false;
                QString error;
                Crown::API::CheckNetwork(::API::defaultClient, &ok, reason, &error);
                if (!ok) crownAutoLog(QStringLiteral("The core did not take the network check (%1)").arg(error));
            });
        }
        // The card and the tray follow the new choice at once, the hint goes away with it.
        schedulePoll(300);
    }

    bool AutoMode::leaveWhitelists(bool autoMode, QString *error) {
        return TrafficModes::instance()->select(autoMode ? TrafficModes::Mode::Auto : TrafficModes::Mode::Smart, error, true);
    }

    void AutoMode::onPhase() {
        const auto phase = ConnectionModel::instance()->phase();
        const bool on = phase != ConnectionModel::Phase::Off;
        const bool wasOn = m_wasOn;
        if (!on && wasOn) {
            // The disconnect or a failed start: Stop and a failed Start end the session in the core, but a start that
            // never reached the core (a build error, a busy engine) did not.
            crownAutoSerial()->start([] { crownAutoSendSession(false); });
        }
        m_wasOn = on;
        if (!on) {
            m_pollTimer->stop();
            // Always at the end of a connection, also after a failed poll: the hint outside the zone ends with it.
            const bool had = m_hasState;
            m_hasState = false;
            m_state = {};
            if (had || wasOn) emit stateChanged();
            return;
        }
        // The first answer of a running connection is news even with the revision of the reconnect's last answer: the
        // tray decides on it whether the hint outside the zone ended.
        if (phase == ConnectionModel::Phase::Protected) m_freshConnection = true;
        schedulePoll(0);
    }

    void AutoMode::schedulePoll(int delayMs) {
        if (ConnectionModel::instance()->phase() == ConnectionModel::Phase::Off) return;
        if (m_pollTimer->isActive() && m_pollTimer->remainingTime() <= delayMs) return;
        m_pollTimer->start(delayMs);
    }

    void AutoMode::poll() {
        if (m_polling) return;
        m_polling = true;
        const bool connected = ConnectionModel::instance()->phase() == ConnectionModel::Phase::Protected;
        runOnNewThread([guard = QPointer<AutoMode>(this), connected] {
            bool ok = false;
            const auto state = Crown::API::QueryAutoState(::API::defaultClient, &ok);
            runOnUiThread([guard, ok, state, connected] {
                if (guard) guard->applyState(ok, state, connected);
            });
        });
    }

    void AutoMode::applyState(bool ok, const crown::AutoState &state, bool connected) {
        m_polling = false;
        auto *model = ConnectionModel::instance();
        const auto phase = model->phase();
        if (phase == ConnectionModel::Phase::Off) return;
        const bool fresh = phase == ConnectionModel::Phase::Protected && m_freshConnection;
        if (fresh && !connected) {
            // Asked before the Start ended (the core was not attached yet): ask the running connection again.
            schedulePoll(0);
            return;
        }
        if (fresh) m_freshConnection = false;
        const bool had = m_hasState;
        const bool changed = fresh || ok != had || (ok && state.revision.value_or(0) != m_state.revision.value_or(0));
        m_hasState = ok;
        m_state = ok ? state : crown::AutoState{};
        if (changed) emit stateChanged();
        const bool busy = phase == ConnectionModel::Phase::Connecting || phase == ConnectionModel::Phase::Reconnecting;
        const bool fast = AutoSelector::Pacer()->OnScreen() || busy || m_state.checking.value_or(false);
        schedulePoll(fast ? kFastPollMs : kSlowPollMs);
    }

    AutoMode::Finding AutoMode::finding() const {
        if (!m_hasState || !m_state.session.value_or(false)) return Finding::None;
        if (m_state.whitelist_rules.value_or(false) || m_state.wanted_mode.value_or(std::string()) == "whitelist") return Finding::Whitelist;
        if (m_state.checking.value_or(false)) return Finding::Checking;
        const auto verdict = m_state.verdict.value_or(std::string());
        if (verdict == "normal") return Finding::Normal;
        if (verdict == "no_internet") return Finding::NoInternet;
        // Nothing found in this network yet: the session's check is on its way.
        return Finding::Checking;
    }

    AutoMode::ZoneWarning AutoMode::zoneWarning() const {
        if (!m_hasState || !m_state.warn.value_or(false)) return ZoneWarning::None;
        const auto use = m_state.zone_use.value_or(std::string());
        if (use == "mode") return ZoneWarning::Mode;
        if (use == "server") return ZoneWarning::Server;
        return ZoneWarning::None;
    }

    QString AutoMode::whitelistSelector() const {
        if (!m_hasState || !m_state.session.value_or(false) || !m_state.whitelist_rules.value_or(false)) return {};
        return QString::fromStdString(m_state.whitelist_selector.value_or(std::string()));
    }

    quint64 AutoMode::zoneNetwork() const {
        return zoneWarning() == ZoneWarning::None ? 0 : m_state.network.value_or(0);
    }

}
