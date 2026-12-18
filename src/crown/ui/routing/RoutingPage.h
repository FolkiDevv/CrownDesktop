#pragma once

#include <QPointer>
#include <QSet>

#include "src/crown/routing/RoutingModel.h"
#include "src/crown/ui/pages/Page.h"

class QGraphicsOpacityEffect;
class QLabel;
class QVBoxLayout;

namespace Crown::Ui {

    class IconButton;
    class SegmentedButton;
    class SettingsGroup;
    class SettingsRow;
    class TrafficModeOption;

    // «Маршрутизация» (#164, the mockup's routingHTML, ADR 0007), the fourth section of the navigation:
    // - «Режим трафика»: «Интеллектуальный», «Стандартный», «Белые списки» as radio rows (TrafficModes::select);
    // - «Сервисы»: Routing::RoutingSettings::services() with a «Напрямую» / «Через VPN» switch each; a group opens to its
    //   services, and its own switch moves all of them («настроены по отдельности» while they differ);
    // - «Свои правила»: «Добавить программу», «Добавить сайт» (RoutingDialogs), the lists «Напрямую» and «Через VPN», a
    //   program whose file is gone marked «Файл не найден» with «Выбрать заново».
    // A service whose rules do not apply for now (a rule set did not download, ADR 0012) is marked «Временно не действует»,
    // and so is its group.
    // While services and own rules do not apply («Белые списки», «Авто» in a network with whitelists, routing of the
    // classic interface) the section says so and dims them.
    class RoutingPage : public Page {
        Q_OBJECT

    public:
        explicit RoutingPage(QWidget *parent = nullptr);
        struct RuleCounts {
            int direct = 0;
            int vpn = 0;
            int missing = 0;
        };
        static RuleCounts ruleCounts();
        static bool rulesPaused();
        enum class Tab { Mode, Services, OwnRules };
        void openTab(Tab tab) { selectTab(static_cast<int>(tab)); }

    protected:
        // Back to the section: the mode may have changed in the classic interface, and a program's file may be gone.
        void showEvent(QShowEvent *event) override;

    private:
        struct GroupView {
            QString id;
            // «Steam, Epic Games, Battle.net и ещё 9»
            QString names;
            // The group's subtitle from the list («магазин, вход и загрузки»).
            QString about;
            SettingsRow *row = nullptr;
            SegmentedButton *button = nullptr;
            IconButton *toggle = nullptr;
            // «Временно не действует», shown while a service of the group is unavailable.
            QWidget *badge = nullptr;
            QStringList ids;
            QList<SettingsRow *> children;
        };
        struct ServiceView {
            QString id;
            SegmentedButton *button = nullptr;
            QWidget *badge = nullptr;
        };

        void refreshSummary();
        void refreshModes();
        void refreshNotice();
        void rebuildServices();
        // The switches and the group subtitles, from the stored choices.
        void refreshServices();
        // The «Временно не действует» marks, from RoutingSettings::unavailableServices().
        void refreshAvailability();
        void rebuildOwnRules();
        void toggleGroup(const QString &groupId);
        void setDirections(const Routing::Choices &changes);
        QWidget *ownRuleRow(const Routing::OwnRule &rule, QWidget *parent);

        QList<TrafficModeOption *> m_modes;
        QLabel *m_summaryHeading;
        SettingsRow *m_scope;
        SettingsRow *m_vpn;
        SettingsRow *m_direct;
        SettingsRow *m_ruleSummary;
        QWidget *m_noticeSlot;
        QLabel *m_noticeText;
        QWidget *m_rules;
        QGraphicsOpacityEffect *m_dim;
        QVBoxLayout *m_servicesHost;
        QPointer<SettingsGroup> m_services;
        QList<GroupView> m_groups;
        QList<ServiceView> m_serviceViews;
        QSet<QString> m_expanded;
        Routing::ServiceList m_list;
        QVBoxLayout *m_ownHost;
        QPointer<QWidget> m_own;
    };

}
