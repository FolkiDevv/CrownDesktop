#pragma once

#include <QObject>
#include <QString>
#include <QStringList>

class QTimer;

#include "src/crown/routing/RoutingModel.h"

namespace Crown::Routing {

    // The stored state of «Сервисы маршрутизации» and «Свои правила» (FolkiDevv/CrownDesktop#163), the API the section
    // «Маршрутизация» (#164) drives. The routing profile of «Умный» is built from it (TrafficModes), never the other way:
    // the profile is rebuilt whenever it changes.
    //
    // A change is stored first and then applied: with «Умный» or «Авто» in effect the managed profile is rewritten, and a
    // running VPN reconnects («Переподключение…»), as on a change of the mode. In «Белые списки» and «Свои правила» it
    // waits for the next application of «Умный» or «Авто». The setters return false with *error when they refused the
    // change and stored nothing; true with a non-empty *error when the change is stored but could not be applied now
    // (the classic interface's routing settings are open), and applies at the next application of the mode.
    //
    // Main thread only.
    class RoutingSettings : public QObject {
        Q_OBJECT

    public:
        static RoutingSettings *instance();

        // The core's list for this OS, as last answered (CrownGetRoutingServices); version 0 and empty before the first
        // answer. Its groups and services are in the list's order.
        ServiceList services() const;
        // The user's moved switches; ids missing from services() are kept but have no effect.
        Choices choices() const;
        // Where a service's switch is, its default when not moved; Vpn for an id the list does not have.
        Direction direction(const QString &serviceId) const;
        // The switch of a group: nullopt when its services are set differently («настроены по отдельности»).
        std::optional<Direction> groupDirection(const QString &groupId) const;

        // Moves the switches of the given services at once (a group's switch: all its services): one rebuild, one
        // reconnection. Refused when an id is not in services().
        bool setDirections(const Choices &changes, QString *error = nullptr);

        // «Свои правила» in the order added.
        QList<OwnRule> ownRules() const;
        // Adds a program by the path of its file. The path is taken in the spelling the core reports for it when they
        // differ only in case (ProcessRules::KnownSpelling): the core compares paths letter for letter. A program
        // already in the rules moves to the other list.
        bool addProgram(const QString &path, Direction direction, QString *error = nullptr);
        // Adds a site with its subdomains (CanonicalDomain); a site already in the rules moves to the other list.
        bool addDomain(const QString &domain, Direction direction, QString *error = nullptr);
        // «Выбрать заново»: the program rule `rule` takes another file, keeping its place and direction.
        bool replaceProgram(const OwnRule &rule, const QString &path, QString *error = nullptr);
        bool removeOwnRule(const OwnRule &rule, QString *error = nullptr);

        // For a program rule: the install folder the rule covers when the program's folder changes with updates (the
        // rule then matches every program in it, ProcessRules::FolderPattern); empty when it matches the file alone,
        // also when that folder would be too wide (a drive's root, Program Files, the user's profile folders).
        static QString CoveredFolder(const QString &path);
        // The process_path_regex of a program rule that covers its folder, else empty (the rule matches the path).
        static QString ProgramPattern(const QString &path);

        // IDs of the services whose rules the running core cannot apply now: a rule set of theirs has not downloaded yet
        // (CrownQueryRoutingState, ADR 0012). Their traffic goes by the rules after them until the core downloads it. Not
        // stored; empty while not connected.
        QStringList unavailableServices() const { return m_unavailable; }

        // Keeps the core's answer; true when the stored list changed. The profile of «Умный» follows it when the classic
        // interface did not change the profile (TrafficModes::syncSmartRoute), from the next connection.
        bool storeFromCore(const ServiceList &list);

        // Main thread, once at startup: asks the core for its list whenever the core's RPC comes up and every 15
        // minutes after (the core downloads a new one every 12 hours), and stores the answer. While connected it asks the
        // core for unavailableServices(): at the connection and every 15 seconds while any is unavailable.
        static void InstallSync();

        // crown.json keys (labels in telemetry/SnapshotLabels.cpp).
        static const QString ServicesKey;  // the core's last list, ServiceListToJson
        static const QString ChoicesKey;   // ChoicesToJson
        static const QString OwnRulesKey;  // OwnRulesToJson

    signals:
        // services() changed: a new answer of the core.
        void servicesChanged();
        // choices() changed.
        void choicesChanged();
        // ownRules() changed.
        void ownRulesChanged();
        // unavailableServices() changed.
        void availabilityChanged();

    private:
        explicit RoutingSettings(QObject *parent = nullptr);
        // Asks the core for the unavailable services when connected, else forgets them.
        void queryAvailability();
        void setUnavailable(const QStringList &ids);
        bool storeOwnRules(const QList<OwnRule> &rules, QString *error);
        // The program path to store, in the core's spelling; empty with *error when it is not one.
        static QString programPath(const QString &path, QString *error);
        // Applies the stored state to the profile of «Умный» (TrafficModes::ApplyRouting); a refusal goes to *error.
        static void apply(QString *error);

        QStringList m_unavailable;
        QTimer *m_availabilityPoll = nullptr;
        // Counts the queries, so an answer that a later phase overtook is dropped.
        quint64 m_availabilityQuery = 0;
    };

} // namespace Crown::Routing
