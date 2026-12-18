#include "src/crown/ui/routing/RoutingPage.h"

#include <algorithm>

#include <QCoreApplication>
#include <QFileInfo>
#include <QGraphicsOpacityEffect>
#include <QHBoxLayout>
#include <QLabel>
#include <QPainter>
#include <QUrl>
#include <QVBoxLayout>

#include "include/ui/utils/ProcessIcon.h"
#include "include/engine/EngineEvents.h"
#include "src/crown/CrownSettings.h"
#include "src/crown/ui/settings/ConnectionMethod.h"
#include "src/crown/ui/settings/ProxyAddressRow.h"
#include "src/crown/connection/ConnectionModel.h"
#include "src/crown/modes/AutoMode.h"
#include "src/crown/modes/TrafficModes.h"
#include "src/crown/routing/RoutingSettings.h"
#include "src/crown/routing/RuleInput.h"
#include "src/crown/ui/modes/TrafficModeOption.h"
#include "src/crown/ui/routing/RoutingDialogs.h"
#include "src/crown/ui/theme/SimpleTheme.h"
#include "src/crown/ui/widgets/Buttons.h"
#include "src/crown/ui/widgets/Card.h"
#include "src/crown/ui/widgets/FlowLayout.h"
#include "src/crown/ui/widgets/Icons.h"
#include "src/crown/ui/widgets/Overlays.h"
#include "src/crown/ui/widgets/SettingsRow.h"
#include "src/crown/ui/widgets/Switch.h"

namespace {

    using Crown::Routing::Direction;
    using Crown::Routing::OwnRule;
    using Crown::Routing::RoutingSettings;

    // The mockup's .appico: a program's own icon, or the globe of a site, on a rounded square.
    class CrownRuleIcon : public QWidget {
    public:
        CrownRuleIcon(const QString &programPath, QWidget *parent)
            : QWidget(parent), m_path(programPath), m_network(Crown::Ui::RoutingDialogs::IsNetworkPath(programPath)) {
            setFixedSize(32, 32);
        }

    protected:
        void paintEvent(QPaintEvent *) override {
            const auto &c = Crown::Ui::Colors();
            QPainter p(this);
            p.setRenderHint(QPainter::Antialiasing);
            p.setPen(Qt::NoPen);
            p.setBrush(c.containerHighest);
            p.drawRoundedRect(QRectF(rect()), 8, 8);
            if (m_path.isEmpty()) Crown::Ui::Icons::Paint(p, QRectF(rect()).adjusted(7, 7, -7, -7), QStringLiteral("globe"), c.onSurface);
            else ProcessIcon::ForPath(m_network ? QString() : m_path).paint(&p, rect().adjusted(4, 4, -4, -4));
        }

    private:
        QString m_path;
        // Not looked up on the UI thread (RoutingDialogs::IsNetworkPath): the generic icon.
        bool m_network = false;
    };

    // The mockup's .badge.warn: «Файл не найден».
    class CrownWarnBadge : public QWidget {
    public:
        CrownWarnBadge(const QString &text, QWidget *parent) : QWidget(parent), m_text(text) {
            setAccessibleName(text);
            setSizePolicy(QSizePolicy::Fixed, QSizePolicy::Fixed);
        }

        QSize sizeHint() const override {
            const QFontMetrics fm(badgeFont());
            return {fm.horizontalAdvance(m_text) + 16, fm.height() + 4};
        }

    protected:
        void paintEvent(QPaintEvent *) override {
            const auto &c = Crown::Ui::Colors();
            QPainter p(this);
            p.setRenderHint(QPainter::Antialiasing);
            p.setPen(Qt::NoPen);
            p.setBrush(c.warningContainer);
            p.drawRoundedRect(QRectF(rect()), height() / 2.0, height() / 2.0);
            p.setFont(badgeFont());
            p.setPen(c.onWarningContainer);
            p.drawText(rect(), Qt::AlignCenter, m_text);
        }

    private:
        QFont badgeFont() const {
            QFont f = font();
            f.setPixelSize(11);
            f.setWeight(QFont::DemiBold);
            return f;
        }

        QString m_text;
    };

    // «Временно не действует» of a service whose rule set did not download (ADR 0012), hidden until refreshAvailability.
    QWidget *crownUnavailableBadge(QWidget *parent) {
        auto *badge = new CrownWarnBadge(QCoreApplication::translate("Crown::Ui::RoutingPage", "Not applied for now"), parent);
        badge->setToolTip(QCoreApplication::translate("Crown::Ui::RoutingPage",
                                                      "The service's rule list did not download. Until it does, the service's traffic goes by "
                                                      "the other rules; Crown retries by itself, no reconnection needed."));
        badge->setVisible(false);
        return badge;
    }

    // A section header of the page (the mockup's .sec-h h3) and the hint under it (.hint2).
    QLabel *crownRoutingHint(const QString &text, QWidget *parent) {
        auto *label = Crown::Ui::MakeText(text, Crown::Ui::TextRole::Sub, parent);
        label->setContentsMargins(4, 0, 4, 8);
        return label;
    }

    // A program rule whose file is gone: the rule matches nothing any more. A rule on a folder that changes with updates
    // is gone with the folder, not with the version it was added for. Network paths are not looked up: that may hang.
    bool crownProgramMissing(const QString &path) {
        if (Crown::Ui::RoutingDialogs::IsNetworkPath(path)) return false;
        const QString folder = RoutingSettings::CoveredFolder(path);
        return !QFileInfo::exists(folder.isEmpty() ? path : folder);
    }

} // namespace

namespace Crown::Ui {

    RoutingPage::RoutingPage(QWidget *parent) : Page(tr("Routing"), Placement::Left, parent) {
        column()->setSpacing(0);
        addTabs({tr("Mode"), tr("Services"), tr("Own rules")});

        // The mockup's .banner with the note that services and own rules do not apply now.
        m_noticeSlot = new QWidget(this);
        auto *noticeLayout = new QVBoxLayout(m_noticeSlot);
        noticeLayout->setContentsMargins(0, 4, 0, 12);
        auto *notice = new Card(m_noticeSlot);
        notice->setClickable(false);
        notice->setRadius(16);
        notice->setTone(Card::Tone::Warning);
        notice->contentLayout()->setContentsMargins(14, 12, 14, 12);
        notice->contentLayout()->setSpacing(12);
        notice->contentLayout()->addWidget(new LineIcon(QStringLiteral("info"), 22, notice), 0, Qt::AlignTop);
        m_noticeText = MakeText({}, TextRole::Body, notice);
        notice->contentLayout()->addWidget(m_noticeText, 1);
        noticeLayout->addWidget(notice);
        m_noticeSlot->hide();
        column()->addWidget(m_noticeSlot);

        auto *modeList = new QWidget(this);
        modeList->setAccessibleName(tr("Traffic mode"));
        auto *modeRows = new QVBoxLayout(modeList);
        modeRows->setContentsMargins(0, 0, 0, 0);
        modeRows->setSpacing(0);
        const auto options = TrafficModes::instance()->options();
        for (qsizetype i = 0; i < options.size(); ++i) {
            auto *option = new TrafficModeOption(options[i], false, modeList);
            option->setRoundedCorners(i == 0, i == options.size() - 1);
            modeRows->addWidget(option);
            m_modes << option;
            connect(option, &Pressable::clicked, this, [this, mode = options[i].mode] {
                // The current mode too: choosing it again applies routing changes that could not be applied before.
                auto *modes = TrafficModes::instance();
                QString error;
                if (!modes->select(mode, &error)) Snackbar::Show(this, error);
                else Snackbar::Show(this, tr("«%1» mode is on").arg(TrafficModes::title(mode)));
            });
        }
        modeRows->addSpacing(16);
        m_summaryHeading = MakeText({}, TextRole::Section, modeList);
        m_summaryHeading->setWordWrap(true);
        modeRows->addWidget(m_summaryHeading);
        modeRows->addSpacing(8);
        auto *summary = new SettingsGroup(modeList);
        m_scope = new SettingsRow({}, {}, summary);
        summary->addRow(m_scope);
        const auto shortcut = [this, summary](const QString &title, const QString &icon, Tab tab) {
            auto *row = new SettingsRow(title, {}, summary);
            row->setLeading(new LineIcon(icon, 19, row));
            row->setChevron(true);
            connect(row, &SettingsRow::clicked, this, [this, tab] { openTab(tab); });
            summary->addRow(row);
            return row;
        };
        m_vpn = shortcut(tr("Through VPN"), QStringLiteral("shield"), Tab::Services);
        m_direct = shortcut(tr("Direct"), QStringLiteral("globe"), Tab::Services);
        m_ruleSummary = shortcut(tr("Own rules"), QStringLiteral("sliders"), Tab::OwnRules);
        modeRows->addWidget(summary);
        column()->addWidget(modeList);

        // Services and own rules: dimmed while they do not apply, as the mockup's .dim.
        m_rules = new QWidget(this);
        auto *rules = new QVBoxLayout(m_rules);
        rules->setContentsMargins(0, 0, 0, 0);
        rules->setSpacing(0);
        auto *services = new QWidget(m_rules);
        rules->addWidget(services);
        auto *serviceLayout = new QVBoxLayout(services);
        serviceLayout->setContentsMargins(0, 0, 0, 0);
        serviceLayout->addWidget(crownRoutingHint(tr("Ready-made rules for popular services and games. The list updates by itself."), m_rules));
        m_servicesHost = new QVBoxLayout;
        m_servicesHost->setContentsMargins(0, 0, 0, 0);
        serviceLayout->addLayout(m_servicesHost);

        auto *own = new QWidget(m_rules);
        rules->addWidget(own);
        auto *ownLayout = new QVBoxLayout(own);
        ownLayout->setContentsMargins(0, 0, 0, 0);
        ownLayout->addWidget(crownRoutingHint(tr("For a program or a site that is not in the list. Own rules come before services."), m_rules));
        // One under the other when they do not fit side by side (the mockup's .ruleacts{flex-wrap:wrap}).
        auto *actionsRow = new QWidget(m_rules);
        auto *actions = new FlowLayout(actionsRow, 8);
        actions->setContentsMargins(4, 0, 4, 4);
        auto *addProgram = new TextButton(tr("Add a program"), TextButton::Style::Tonal, actionsRow);
        addProgram->setIconName(QStringLiteral("plus"));
        connect(addProgram, &Pressable::clicked, this, [this] { RoutingDialogs::AddProgram(this); });
        auto *addSite = new TextButton(tr("Add a site"), TextButton::Style::Tonal, actionsRow);
        addSite->setIconName(QStringLiteral("plus"));
        connect(addSite, &Pressable::clicked, this, [this] { RoutingDialogs::AddSite(this); });
        actions->addWidget(addProgram);
        actions->addWidget(addSite);
        ownLayout->addWidget(actionsRow);
        m_ownHost = new QVBoxLayout;
        m_ownHost->setContentsMargins(0, 0, 0, 0);
        ownLayout->addLayout(m_ownHost);
        column()->addWidget(m_rules);
        column()->addStretch(1);

        connect(this, &Page::tabChanged, this, [this, modeList, services, own](int index) {
            const auto tab = static_cast<Tab>(index);
            modeList->setVisible(tab == Tab::Mode);
            m_rules->setVisible(tab != Tab::Mode);
            services->setVisible(tab == Tab::Services);
            own->setVisible(tab == Tab::OwnRules);
        });
        openTab(Tab::Mode);

        m_dim = new QGraphicsOpacityEffect(m_rules);
        m_dim->setOpacity(0.5);
        m_dim->setEnabled(false);
        m_rules->setGraphicsEffect(m_dim);

        auto *settings = RoutingSettings::instance();
        connect(settings, &RoutingSettings::servicesChanged, this, &RoutingPage::refreshSummary);
        connect(settings, &RoutingSettings::choicesChanged, this, &RoutingPage::refreshSummary);
        connect(settings, &RoutingSettings::ownRulesChanged, this, &RoutingPage::refreshSummary);
        connect(settings, &RoutingSettings::availabilityChanged, this, &RoutingPage::refreshSummary);
        connect(ConnectionModel::instance(), &ConnectionModel::targetChanged, this, &RoutingPage::refreshSummary);
        connect(Engine::EngineEvents::instance(), &Engine::EngineEvents::settingsChanged, this, &RoutingPage::refreshSummary);
        connect(CrownSettings::instance(), &CrownSettings::changed, this, [this](const QString &key) {
            if (key == ConnectionMethod::Key) refreshSummary();
        });
        connect(settings, &RoutingSettings::servicesChanged, this, &RoutingPage::rebuildServices);
        connect(settings, &RoutingSettings::choicesChanged, this, &RoutingPage::refreshServices);
        connect(settings, &RoutingSettings::ownRulesChanged, this, &RoutingPage::rebuildOwnRules);
        connect(settings, &RoutingSettings::availabilityChanged, this, &RoutingPage::refreshAvailability);
        connect(TrafficModes::instance(), &TrafficModes::changed, this, [this] {
            refreshModes();
            refreshNotice();
        });
        connect(ConnectionModel::instance(), &ConnectionModel::phaseChanged, this, &RoutingPage::refreshNotice);
        connect(AutoMode::instance(), &AutoMode::stateChanged, this, &RoutingPage::refreshNotice);

        refreshModes();
        refreshNotice();
        rebuildServices();
        rebuildOwnRules();
    }

    void RoutingPage::showEvent(QShowEvent *event) {
        Page::showEvent(event);
        TrafficModes::instance()->refresh();
        refreshSummary();
        rebuildOwnRules();
    }

    void RoutingPage::refreshModes() {
        const auto current = TrafficModes::instance()->current();
        for (auto *option : std::as_const(m_modes)) option->setChecked(option->mode() == current);
    }

    void RoutingPage::refreshNotice() {
        const auto mode = TrafficModes::instance()->current();
        const auto phase = ConnectionModel::instance()->phase();
        const bool live = phase == ConnectionModel::Phase::Protected || phase == ConnectionModel::Phase::Reconnecting;
        QString text;
        switch (mode) {
            case TrafficModes::Mode::Whitelist:
                text = tr("In «Whitelists» mode all traffic goes through the VPN. Services and own rules do not apply.");
                break;
            case TrafficModes::Mode::Auto:
                if (live && AutoMode::instance()->finding() == AutoMode::Finding::Whitelist) {
                    text = tr("This network has whitelists: all traffic goes through the VPN. Services and own rules apply again in an "
                              "ordinary network.");
                }
                break;
            case TrafficModes::Mode::Custom:
                text = tr("Routing is set in the classic interface now. Services and own rules start to apply when you choose a mode "
                          "on the Mode tab.");
                break;
            case TrafficModes::Mode::Smart: break;
        }
        m_noticeText->setText(text);
        m_noticeSlot->setVisible(!text.isEmpty());
        m_dim->setEnabled(!text.isEmpty());
        refreshSummary();
    }

    RoutingPage::RuleCounts RoutingPage::ruleCounts() {
        RuleCounts counts;
        const auto rules = RoutingSettings::instance()->ownRules();
        for (const auto &rule : rules) {
            if (rule.kind == OwnRule::Kind::Program && crownProgramMissing(rule.value)) ++counts.missing;
            else if (rule.direction == Direction::Direct) ++counts.direct;
            else ++counts.vpn;
        }
        return counts;
    }

    bool RoutingPage::rulesPaused() {
        const auto mode = TrafficModes::instance()->current();
        const auto phase = ConnectionModel::instance()->phase();
        const bool live = phase == ConnectionModel::Phase::Protected || phase == ConnectionModel::Phase::Reconnecting;
        return mode == TrafficModes::Mode::Whitelist || mode == TrafficModes::Mode::Custom ||
               (mode == TrafficModes::Mode::Auto && live && AutoMode::instance()->finding() == AutoMode::Finding::Whitelist);
    }

    void RoutingPage::refreshSummary() {
        const auto mode = TrafficModes::instance()->current();
        const bool live = ConnectionModel::instance()->phase() == ConnectionModel::Phase::Protected;
        const bool paused = rulesPaused();
        const auto finding = AutoMode::instance()->finding();
        const bool pending = mode == TrafficModes::Mode::Auto &&
                             (!live || finding == AutoMode::Finding::None || finding == AutoMode::Finding::Checking);
        m_summaryHeading->setText(live ? tr("How traffic is routed") : tr("After connecting"));
        if (pending) {
            m_scope->setTitle(live ? tr("Checking the network…") : tr("The mode is chosen when you connect"));
        } else {
            const auto detected = paused ? TrafficModes::Mode::Whitelist : TrafficModes::Mode::Smart;
            m_scope->setTitle(TrafficModes::title(mode == TrafficModes::Mode::Auto ? detected : mode));
        }
        switch (ConnectionMethod::Effective()) {
            case ConnectionMethod::Method::Tun: m_scope->setSubtitle(tr("All apps")); break;
            case ConnectionMethod::Method::SystemProxy: m_scope->setSubtitle(tr("Apps using the system proxy")); break;
            case ConnectionMethod::Method::ProxyOnly: {
                const auto address = ProxyAddressRow::CurrentAddress();
                m_scope->setSubtitle(address.isEmpty() ? tr("Proxy port disabled") : tr("Apps using proxy %1").arg(address));
                break;
            }
        }
        m_direct->setVisible(!paused && !pending);
        m_vpn->setVisible(!paused && !pending);
        if (!paused && !pending) {
            auto *settings = RoutingSettings::instance();
            const auto list = Routing::DisplayServices(settings->services());
            const auto choices = settings->choices();
            const auto unavailable = settings->unavailableServices();
            const auto describe = [](const QStringList &names) {
                if (names.isEmpty()) return tr("No services");
                const auto first = names.mid(0, 3).join(QStringLiteral(" · "));
                return names.size() > 3 ? tr("%1 and %2 more").arg(first).arg(names.size() - 3) : first;
            };
            m_direct->setSubtitle(describe(Routing::ServiceSummary(list, choices, unavailable, Direction::Direct)));
            m_vpn->setSubtitle(describe(Routing::ServiceSummary(list, choices, unavailable, Direction::Vpn)));
        }
        const auto counts = ruleCounts();
        m_ruleSummary->setTitle(tr("Own rules · %1").arg(counts.vpn + counts.direct + counts.missing));
        auto detail = tr("Through VPN %1 · direct %2").arg(counts.vpn).arg(counts.direct);
        if (counts.missing) detail += tr(" · inactive %1").arg(counts.missing);
        m_ruleSummary->setSubtitle(paused ? tr("Paused in this mode") : detail);
    }

    void RoutingPage::rebuildServices() {
        // Later, not now: this may run from a click inside the old rows.
        if (m_services != nullptr) {
            m_services->hide();
            m_services->deleteLater();
        }
        m_groups.clear();
        m_serviceViews.clear();
        m_list = Routing::DisplayServices(RoutingSettings::instance()->services());
        auto *group = new SettingsGroup(m_rules);
        m_servicesHost->addWidget(group);
        m_services = group;
        if (m_list.services.isEmpty()) {
            const QString text = tr("The list appears once Crown's core has started.");
            auto *row = new SettingsRow({}, text, group);
            row->setAccessibleName(text);
            group->addRow(row);
            return;
        }

        const auto addSwitch = [this](SettingsRow *row, const QString &id, const QString &name) {
            auto *trailing = new QWidget(row);
            auto *trailingLayout = new FlowLayout(trailing);
            trailingLayout->setPlacement(FlowLayout::Placement::Right);
            trailingLayout->setContentsMargins(0, 0, 0, 0);
            trailingLayout->setSpacing(8);
            auto *badge = crownUnavailableBadge(trailing);
            auto *button = RoutingDialogs::DirectionSwitch(trailing, name, Direction::Vpn);
            connect(button, &SegmentedButton::currentChanged, this, [this, id](const QString &key) {
                if (const auto direction = Routing::ParseDirection(key)) setDirections({{id, *direction}});
            });
            trailingLayout->addWidget(badge);
            trailingLayout->addWidget(button);
            row->setTrailing(trailing);
            m_serviceViews << ServiceView{id, button, badge};
        };

        QSet<QString> grouped;
        for (const auto &groupInfo : std::as_const(m_list.groups)) {
            const QStringList ids = m_list.servicesOf(groupInfo.id);
            if (ids.isEmpty()) continue;
            GroupView view;
            view.id = groupInfo.id;
            view.ids = ids;
            view.about = groupInfo.subtitle;
            QStringList titles;
            for (const auto &id : ids.mid(0, 3)) titles << m_list.service(id)->title;
            view.names = titles.join(QStringLiteral(", "));
            if (ids.size() > 3) view.names = tr("%1 and %2 more").arg(view.names).arg(ids.size() - 3);

            view.row = new SettingsRow(groupInfo.title, view.names, group);
            auto *trailing = new QWidget(view.row);
            // A press between the switch and the arrow is not a press on the row.
            trailing->setAttribute(Qt::WA_NoMousePropagation);
            auto *trailingLayout = new FlowLayout(trailing);
            trailingLayout->setPlacement(FlowLayout::Placement::Right);
            trailingLayout->setContentsMargins(0, 0, 0, 0);
            trailingLayout->setSpacing(4);
            view.button = RoutingDialogs::DirectionSwitch(trailing, groupInfo.title, Direction::Vpn);
            connect(view.button, &SegmentedButton::currentChanged, this, [this, ids](const QString &key) {
                const auto direction = Routing::ParseDirection(key);
                if (!direction) return;
                Routing::Choices changes;
                for (const auto &id : ids) changes.insert(id, *direction);
                setDirections(changes);
            });
            view.toggle = new IconButton(QStringLiteral("chevD"), {}, IconButton::Style::Standard, trailing);
            connect(view.toggle, &Pressable::clicked, this, [this, id = groupInfo.id] { toggleGroup(id); });
            view.badge = crownUnavailableBadge(trailing);
            trailingLayout->addWidget(view.badge);
            trailingLayout->addWidget(view.button);
            trailingLayout->addWidget(view.toggle);
            view.row->setTrailing(trailing);
            // The row opens the group, as its arrow does.
            view.row->setClickable(true);
            connect(view.row, &SettingsRow::clicked, this, [this, id = groupInfo.id] { toggleGroup(id); });
            group->addRow(view.row);

            const bool open = m_expanded.contains(groupInfo.id);
            for (const auto &id : ids) {
                const auto *service = m_list.service(id);
                QStringList processes;
                for (const auto &rule : service->rules) processes << rule.processNames;
                // A game shows its process name, as the mockup's third field.
                auto *child = new SettingsRow(service->title, processes.isEmpty() ? service->subtitle : processes.join(QStringLiteral(", ")), group);
                child->setNested(true);
                if (!processes.isEmpty()) child->setSubtitleRole(TextRole::Path);
                addSwitch(child, id, service->title);
                child->setVisible(open);
                group->addRow(child);
                view.children << child;
                grouped.insert(id);
            }
            m_groups << view;
            // Its arrow and accessible name.
            toggleGroup(QString());
        }
        for (const auto &service : std::as_const(m_list.services)) {
            if (grouped.contains(service.id)) continue;
            auto *row = new SettingsRow(service.title, service.subtitle, group);
            addSwitch(row, service.id, service.title);
            group->addRow(row);
        }
        refreshServices();
        refreshAvailability();
    }

    void RoutingPage::refreshAvailability() {
        const QStringList unavailable = RoutingSettings::instance()->unavailableServices();
        for (const auto &view : std::as_const(m_serviceViews)) view.badge->setVisible(unavailable.contains(view.id));
        for (const auto &view : std::as_const(m_groups)) {
            view.badge->setVisible(std::any_of(view.ids.cbegin(), view.ids.cend(), [&](const QString &id) { return unavailable.contains(id); }));
        }
    }

    void RoutingPage::refreshServices() {
        const auto choices = RoutingSettings::instance()->choices();
        for (const auto &view : std::as_const(m_serviceViews)) {
            if (const auto *service = m_list.service(view.id)) view.button->setCurrent(Routing::DirectionKey(Routing::DirectionOf(*service, choices)));
        }
        for (const auto &view : std::as_const(m_groups)) {
            const auto direction = Routing::GroupDirection(m_list, view.id, choices);
            view.button->setCurrent(direction ? Routing::DirectionKey(*direction) : QString());
            QString subtitle = view.names;
            const QString about = direction ? view.about : tr("set individually");
            if (!about.isEmpty()) subtitle += QStringLiteral(" · ") + about;
            view.row->setSubtitle(subtitle);
        }
    }

    void RoutingPage::toggleGroup(const QString &groupId) {
        if (!groupId.isEmpty()) {
            if (m_expanded.contains(groupId)) m_expanded.remove(groupId);
            else m_expanded.insert(groupId);
        }
        for (const auto &view : std::as_const(m_groups)) {
            const bool open = m_expanded.contains(view.id);
            if (view.id == groupId) {
                for (auto *child : view.children) child->setVisible(open);
            }
            view.toggle->setIconName(open ? QStringLiteral("chevU") : QStringLiteral("chevD"));
            const QString title = view.row->accessibleName();
            view.toggle->setAccessibleName(open ? tr("Hide the list: %1").arg(title) : tr("Show the list: %1").arg(title));
        }
    }

    void RoutingPage::setDirections(const Routing::Choices &changes) {
        QString error;
        const bool stored = RoutingSettings::instance()->setDirections(changes, &error);
        RoutingDialogs::Report(this, stored, error);
        // A refused change puts the switches back.
        if (!stored) refreshServices();
    }

    void RoutingPage::rebuildOwnRules() {
        if (m_own != nullptr) {
            m_own->hide();
            m_own->deleteLater();
        }
        auto *own = new QWidget(m_rules);
        auto *layout = new QVBoxLayout(own);
        layout->setContentsMargins(0, 0, 0, 0);
        layout->setSpacing(0);
        const auto rules = RoutingSettings::instance()->ownRules();
        const struct {
            Direction direction;
            QString title;
            QString hint;
        } lists[] = {
            {Direction::Direct, tr("Direct"), tr("past the VPN")},
            {Direction::Vpn, tr("Through VPN"), tr("always through it")},
        };
        for (const auto &list : lists) {
            // The mockup's .subh: «Напрямую · мимо VPN».
            auto *header = MakeText({}, TextRole::Sub, own);
            header->setTextFormat(Qt::RichText);
            header->setText(QStringLiteral("<b>%1</b> · %2").arg(list.title.toHtmlEscaped(), list.hint.toHtmlEscaped()));
            header->setAccessibleName(list.title);
            header->setContentsMargins(4, 12, 4, 6);
            layout->addWidget(header);
            auto *group = new SettingsGroup(own);
            for (const auto &rule : rules) {
                if (rule.direction == list.direction) group->addRow(ownRuleRow(rule, group));
            }
            if (group->findChildren<SettingsRow *>(QString(), Qt::FindDirectChildrenOnly).isEmpty()) {
                const QString empty = tr("Nothing here yet");
                auto *row = new SettingsRow({}, empty, group);
                row->setAccessibleName(QStringLiteral("%1: %2").arg(list.title, empty));
                group->addRow(row);
            }
            layout->addWidget(group);
        }
        m_ownHost->addWidget(own);
        m_own = own;
    }

    QWidget *RoutingPage::ownRuleRow(const Routing::OwnRule &rule, QWidget *parent) {
        const bool program = rule.kind == OwnRule::Kind::Program;
        QString title, subtitle;
        if (program) {
            title = Routing::ProgramTitle(rule.value);
            const QString folder = RoutingSettings::CoveredFolder(rule.value);
            subtitle = folder.isEmpty() ? RoutingDialogs::Breakable(rule.value) : tr("The whole folder %1").arg(RoutingDialogs::Breakable(folder));
        } else {
            title = QUrl::fromAce(rule.value.toLatin1());
            subtitle = tr("The site and its subdomains");
        }
        auto *row = new SettingsRow(BreakableText(title, 10), BreakableText(subtitle, 10), parent);
        if (program) row->setSubtitleRole(TextRole::Path);
        row->setLeading(new CrownRuleIcon(program ? rule.value : QString(), row));

        auto *trailing = new QWidget(row);
        // «Файл не найден», «Выбрать снова» and the cross wrap in a narrow window instead of running off its edge.
        auto *layout = new FlowLayout(trailing, 8);
        layout->setPlacement(FlowLayout::Placement::Right);
        if (program && crownProgramMissing(rule.value)) {
            layout->addWidget(new CrownWarnBadge(tr("File not found"), trailing));
            auto *again = new TextButton(tr("Choose again"), TextButton::Style::Text, trailing);
            again->setAccessibleName(tr("Choose again: %1").arg(title));
            connect(again, &Pressable::clicked, this, [this, rule] { RoutingDialogs::ChooseAgain(this, rule); });
            layout->addWidget(again);
        }
        auto *remove = new IconButton(QStringLiteral("x"), tr("Delete the rule: %1").arg(title), IconButton::Style::Standard, trailing);
        connect(remove, &Pressable::clicked, this, [this, rule] {
            QString error;
            const bool stored = RoutingSettings::instance()->removeOwnRule(rule, &error);
            RoutingDialogs::Report(this, stored, error, tr("Rule deleted"));
        });
        layout->addWidget(remove);
        row->setTrailing(trailing);
        return row;
    }

}
