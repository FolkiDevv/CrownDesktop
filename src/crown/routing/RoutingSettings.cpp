#include "src/crown/routing/RoutingSettings.h"

#include <QDir>
#include <QStandardPaths>
#include <QTimer>
#include <QtDebug>

#include "include/api/RPC.h"
#include "include/configs/ProcessRules.h"
#include "include/crown/api/CrownApi.h"
#include "include/engine/EngineHost.h"
#include "include/engine/supervisor/CoreSupervisor.h"
#include "include/global/Utils.hpp"
#include "src/crown/CrownSettings.h"
#include "src/crown/connection/ConnectionModel.h"
#include "src/crown/modes/TrafficModes.h"

namespace {

    using namespace Crown::Routing;

    QString crownRoutingText(const std::optional<std::string> &value) {
        return QString::fromStdString(value.value_or(std::string()));
    }

    // The core's answer as the client keeps it. The core validated it (routing.Parse); ServiceListFromJson checks the
    // shape again when it is read back.
    ServiceList crownRoutingFromCore(const crown::GetRoutingServicesResponse &reply) {
        ServiceList list;
        list.version = reply.version.value_or(0);
        for (const auto &group : reply.groups) {
            list.groups << Group{crownRoutingText(group.id), crownRoutingText(group.title), crownRoutingText(group.subtitle)};
        }
        for (const auto &item : reply.services) {
            Service service;
            service.id = crownRoutingText(item.id);
            service.group = crownRoutingText(item.group);
            service.title = crownRoutingText(item.title);
            service.subtitle = crownRoutingText(item.subtitle);
            service.defaultDirection = ParseDirection(crownRoutingText(item.default_direction)).value_or(Direction::Vpn);
            for (const auto &ruleItem : item.rules) {
                ServiceRule rule;
                for (const auto &set : ruleItem.rule_sets) rule.ruleSets << RuleSet{crownRoutingText(set.list_name), crownRoutingText(set.url)};
                for (const auto &name : ruleItem.process_names) rule.processNames << QString::fromStdString(name);
                if (const QString fixed = crownRoutingText(ruleItem.fixed_direction); !fixed.isEmpty()) rule.fixed = ParseDirection(fixed);
                service.rules << rule;
            }
            list.services << service;
        }
        // Through the stored form, so what is kept is exactly what is read back.
        return ServiceListFromJson(ServiceListToJson(list));
    }

    // Folders that hold the programs of many apps: a folder rule there would catch all of them.
    QStringList crownBroadFolders() {
        QStringList dirs;
        for (const auto location : {QStandardPaths::HomeLocation, QStandardPaths::DesktopLocation, QStandardPaths::DownloadLocation,
                                    QStandardPaths::DocumentsLocation, QStandardPaths::TempLocation}) {
            dirs << QStandardPaths::writableLocation(location);
        }
        const QString home = dirs.first();
        const auto under = [](const QString &dir, const char *child) { return dir.isEmpty() ? QString() : dir + u'/' + QLatin1String(child); };
#ifdef Q_OS_WIN
        const QString local = qEnvironmentVariable("LOCALAPPDATA");
        dirs << qEnvironmentVariable("APPDATA") << local << under(local, "Programs") << under(home, "AppData") << under(home, "AppData/LocalLow")
             << qEnvironmentVariable("PUBLIC");
#else
        dirs << QStringLiteral("/usr/local") << QStringLiteral("/Users/Shared");
#endif
        for (auto &dir : dirs) {
            // One spelling for the comparison: no doubled or trailing separators, the OS's own separators.
            if (!dir.isEmpty()) dir = QDir::toNativeSeparators(QDir::cleanPath(QDir::fromNativeSeparators(dir)));
        }
        return dirs;
    }

    // The same rule for the core: one program path, or one folder pattern.
    QString crownProgramMatcher(const QString &path) {
        const QString pattern = RoutingSettings::ProgramPattern(path);
        return pattern.isEmpty() ? path : pattern;
    }

    // Asks the core on a worker thread (the call blocks) and stores the answer on the main thread.
    void crownFetchRoutingServices() {
        runOnNewThread([] {
            bool rpcOK = false;
            QString error;
            const auto reply = Crown::API::GetRoutingServices(::API::defaultClient, &rpcOK, &error);
            if (!rpcOK) {
                qInfo() << "crown routing: the core did not answer the list of services:" << error;
                return;
            }
            const auto list = crownRoutingFromCore(reply);
            runOnUiThread([list] {
                if (list.version <= 0 || list.services.isEmpty()) {
                    qWarning() << "crown routing: the core answered an empty list of services; kept the last one";
                    return;
                }
                if (RoutingSettings::instance()->storeFromCore(list)) {
                    qInfo() << "crown routing: list of services version" << list.version << "from the core," << list.services.size() << "services";
                }
            });
        });
    }

} // namespace

namespace Crown::Routing {

    const QString RoutingSettings::ServicesKey = QStringLiteral("routing_services");
    const QString RoutingSettings::ChoicesKey = QStringLiteral("routing_service_choices");
    const QString RoutingSettings::OwnRulesKey = QStringLiteral("routing_own_rules");

    RoutingSettings *RoutingSettings::instance() {
        static auto *settings = new RoutingSettings(CrownSettings::instance());
        return settings;
    }

    RoutingSettings::RoutingSettings(QObject *parent) : QObject(parent) {}

    ServiceList RoutingSettings::services() const {
        return ServiceListFromJson(CrownSettings::instance()->value(ServicesKey).toObject());
    }

    Choices RoutingSettings::choices() const {
        return ChoicesFromJson(CrownSettings::instance()->value(ChoicesKey));
    }

    Direction RoutingSettings::direction(const QString &serviceId) const {
        const auto list = services();
        const auto *service = list.service(serviceId);
        return service != nullptr ? DirectionOf(*service, choices()) : Direction::Vpn;
    }

    std::optional<Direction> RoutingSettings::groupDirection(const QString &groupId) const {
        return GroupDirection(services(), groupId, choices());
    }

    bool RoutingSettings::setDirections(const Choices &changes, QString *error) {
        const auto list = services();
        for (auto it = changes.cbegin(); it != changes.cend(); ++it) {
            if (list.service(it.key()) == nullptr) {
                if (error != nullptr) *error = tr("This service is no longer in the list.");
                return false;
            }
        }
        Choices next = choices();
        for (auto it = changes.cbegin(); it != changes.cend(); ++it) next.insert(it.key(), it.value());
        if (next == choices()) return true;
        CrownSettings::instance()->setValue(ChoicesKey, ChoicesToJson(next));
        emit choicesChanged();
        apply(error);
        return true;
    }

    QList<OwnRule> RoutingSettings::ownRules() const {
        return OwnRulesFromJson(CrownSettings::instance()->value(OwnRulesKey));
    }

    QString RoutingSettings::programPath(const QString &path, QString *error) {
        QString value = path.trimmed();
#ifdef Q_OS_WIN
        value = QDir::toNativeSeparators(value);
#endif
        if (!IsProgramPath(value)) {
            if (error != nullptr) *error = tr("Choose the program's file.");
            return {};
        }
        // The core compares paths letter for letter, case included.
        if (const QString known = Configs::ProcessRules::KnownSpelling(QStringLiteral("process_path"), value); !known.isEmpty() && IsProgramPath(known)) {
            value = known;
        }
        return value;
    }

    bool RoutingSettings::storeOwnRules(const QList<OwnRule> &rules, QString *error) {
        if (rules.size() > kMaxOwnRules) {
            if (error != nullptr) *error = tr("There are too many own rules. Remove some first.");
            return false;
        }
        if (rules == ownRules()) return true;
        CrownSettings::instance()->setValue(OwnRulesKey, OwnRulesToJson(rules));
        emit ownRulesChanged();
        apply(error);
        return true;
    }

    bool RoutingSettings::addProgram(const QString &path, Direction direction, QString *error) {
        const QString value = programPath(path, error);
        if (value.isEmpty()) return false;
        auto rules = ownRules();
        // Another version of a program in a covered folder is the same rule: it takes the new path and direction.
        const QString matcher = crownProgramMatcher(value);
        for (auto &rule : rules) {
            if (rule.kind == OwnRule::Kind::Program && crownProgramMatcher(rule.value) == matcher) {
                rule.value = value;
                rule.direction = direction;
                return storeOwnRules(rules, error);
            }
        }
        rules << OwnRule{OwnRule::Kind::Program, direction, value};
        return storeOwnRules(rules, error);
    }

    bool RoutingSettings::addDomain(const QString &domain, Direction direction, QString *error) {
        const QString value = CanonicalDomain(domain);
        if (value.isEmpty()) {
            if (error != nullptr) *error = tr("Enter a site's address, such as example.com.");
            return false;
        }
        auto rules = ownRules();
        for (auto &rule : rules) {
            if (rule.kind == OwnRule::Kind::Domain && rule.value == value) {
                rule.direction = direction;
                return storeOwnRules(rules, error);
            }
        }
        rules << OwnRule{OwnRule::Kind::Domain, direction, value};
        return storeOwnRules(rules, error);
    }

    bool RoutingSettings::replaceProgram(const OwnRule &rule, const QString &path, QString *error) {
        const QString value = programPath(path, error);
        if (value.isEmpty()) return false;
        auto rules = ownRules();
        const auto at = rules.indexOf(rule);
        if (rule.kind != OwnRule::Kind::Program || at < 0) {
            if (error != nullptr) *error = tr("This rule is no longer in the list.");
            return false;
        }
        rules[at].value = value;
        // The new file may already have a rule of its own (its path or its folder): the one chosen again takes its place.
        const QString matcher = crownProgramMatcher(value);
        for (qsizetype i = rules.size() - 1; i >= 0; --i) {
            if (i != at && rules[i].kind == OwnRule::Kind::Program && crownProgramMatcher(rules[i].value) == matcher) rules.removeAt(i);
        }
        return storeOwnRules(rules, error);
    }

    bool RoutingSettings::removeOwnRule(const OwnRule &rule, QString *error) {
        auto rules = ownRules();
        if (!rules.removeOne(rule)) return true;
        return storeOwnRules(rules, error);
    }

    QString RoutingSettings::CoveredFolder(const QString &path) {
        if (!Configs::ProcessRules::HasVersionedFolder(path)) return {};
        QString folder;
        Configs::ProcessRules::FolderPattern(path, &folder);
        if (Configs::ProcessRules::IsSharedFolder(folder) || !IsNarrowFolder(folder, crownBroadFolders())) return {};
        return folder;
    }

    QString RoutingSettings::ProgramPattern(const QString &path) {
        return CoveredFolder(path).isEmpty() ? QString() : Configs::ProcessRules::FolderPattern(path);
    }

    bool RoutingSettings::storeFromCore(const ServiceList &list) {
        if (list == services()) return false;
        CrownSettings::instance()->setValue(ServicesKey, ServiceListToJson(list));
        emit servicesChanged();
        // Not a choice of the user: no reconnection, the running core keeps its config until the next connection.
        TrafficModes::instance()->syncSmartRoute();
        return true;
    }

    void RoutingSettings::apply(QString *error) {
        QString why;
        if (!TrafficModes::instance()->applyRouting(&why) && error != nullptr) *error = why;
    }

    void RoutingSettings::InstallSync() {
        auto *settings = instance();
        if (auto *supervisor = Engine::host()->supervisor(); supervisor != nullptr) {
            QObject::connect(supervisor, &Engine::CoreSupervisor::rpcConnected, settings, [] { crownFetchRoutingServices(); });
        }
        auto *timer = new QTimer(settings);
        timer->setInterval(15 * 60 * 1000);
        QObject::connect(timer, &QTimer::timeout, settings, [] { crownFetchRoutingServices(); });
        timer->start();

        // The core retries a set from a minute after the start; a look every 15 s shows its arrival soon enough.
        settings->m_availabilityPoll = new QTimer(settings);
        settings->m_availabilityPoll->setInterval(15 * 1000);
        QObject::connect(settings->m_availabilityPoll, &QTimer::timeout, settings, &RoutingSettings::queryAvailability);
        QObject::connect(ConnectionModel::instance(), &ConnectionModel::phaseChanged, settings, &RoutingSettings::queryAvailability);
        settings->queryAvailability();
    }

    void RoutingSettings::queryAvailability() {
        const quint64 query = ++m_availabilityQuery;
        if (ConnectionModel::instance()->phase() != ConnectionModel::Phase::Protected) {
            m_availabilityPoll->stop();
            setUnavailable({});
            return;
        }
        runOnNewThread([query] {
            bool rpcOK = false;
            QString error;
            const auto reply = Crown::API::QueryRoutingState(::API::defaultClient, &rpcOK, &error);
            QStringList ids;
            for (const auto &id : reply.unavailable_services) ids << QString::fromStdString(id);
            if (!rpcOK) qInfo() << "crown routing: the core did not answer the routing state:" << error;
            runOnUiThread([query, rpcOK, ids] {
                auto *settings = instance();
                // A later phase or query overtook this one.
                if (query != settings->m_availabilityQuery) return;
                // No answer: keep what was known and ask again at the next tick.
                if (rpcOK) settings->setUnavailable(ids);
                if (rpcOK && ids.isEmpty()) settings->m_availabilityPoll->stop();
                else if (!settings->m_availabilityPoll->isActive()) settings->m_availabilityPoll->start();
            });
        });
    }

    void RoutingSettings::setUnavailable(const QStringList &ids) {
        if (ids == m_unavailable) return;
        if (!ids.isEmpty()) qInfo() << "crown routing: rules not applied for now, a rule set did not download:" << ids;
        else if (!m_unavailable.isEmpty()) qInfo() << "crown routing: every service's rules apply again";
        m_unavailable = ids;
        emit availabilityChanged();
    }

} // namespace Crown::Routing
