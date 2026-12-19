#include "src/crown/ui/NavRail.h"

#include <QHBoxLayout>
#include <memory>

#include "include/database/DatabaseManager.h"
#include "include/database/GroupsRepo.h"
#include "include/database/entities/Group.h"
#include "include/engine/EngineEvents.h"
#include "src/crown/managed/ManagedProfiles.h"
#include "src/crown/subscriptions/SubscriptionTexts.h"
#include "src/crown/telemetry/TelemetryClient.h"
#include <QLabel>
#include <QTextDocument>
#include <QPainter>
#include <QTimer>
#include <QVBoxLayout>

#include "src/crown/ui/theme/SimpleTheme.h"
#include "src/crown/ui/widgets/Icons.h"
#include "src/crown/ui/widgets/Pressable.h"

namespace {

    constexpr int crownNavWide = 201;
    constexpr int crownNavCompact = 60;

    class CrownNavDot : public QWidget {
    public:
        explicit CrownNavDot(QWidget *parent) : QWidget(parent) { setFixedSize(8, 8); }
        Crown::Ui::NavRail::StatusTone tone = Crown::Ui::NavRail::StatusTone::Off;

    protected:
        void paintEvent(QPaintEvent *) override {
            const auto &c = Crown::Ui::Colors();
            QPainter p(this);
            p.setRenderHint(QPainter::Antialiasing);
            p.setPen(Qt::NoPen);
            switch (tone) {
                case Crown::Ui::NavRail::StatusTone::Off: p.setBrush(c.outline); break;
                case Crown::Ui::NavRail::StatusTone::On: p.setBrush(c.primary); break;
                case Crown::Ui::NavRail::StatusTone::Warning: p.setBrush(c.warning); break;
            }
            p.drawEllipse(QRectF(rect()));
        }
    };

}

namespace Crown::Ui {

    class PlanButton : public Pressable {
    public:
        explicit PlanButton(QWidget *parent) : Pressable(parent) {
            setSizePolicy(QSizePolicy::Expanding, QSizePolicy::Fixed);
        }

        void setPlan(int id, const QString &url, const QString &name, const QString &traffic, double share) {
            if (groupId != id || groupUrl != url) cancelPress();
            groupId = id;
            groupUrl = url;
            m_name = name;
            m_traffic = traffic;
            m_share = share;
            const auto description = m_name + QStringLiteral(" · ") + m_traffic;
            setAccessibleName(description);
            setToolTip(Qt::convertFromPlainText(description, Qt::WhiteSpaceNormal));
            setVisible(id >= 0);
            update();
        }

        void setCompact(bool compact) {
            m_compact = compact;
            updateGeometry();
            update();
        }

        QSize sizeHint() const override { return {40, m_compact ? 42 : 74}; }
        int groupId = -1;
        QString groupUrl;

    protected:
        void paintEvent(QPaintEvent *) override {
            const auto &c = Colors();
            QPainter p(this);
            p.setRenderHint(QPainter::Antialiasing);
            p.setPen(QPen(c.outlineVariant, 1));
            p.setBrush(isHovered() || isPressed() ? c.containerHigh : c.surface);
            p.drawRoundedRect(QRectF(rect()).adjusted(0.5, 0.5, -0.5, -0.5), 8, 8);
            Icons::Paint(p, m_compact ? QRectF((width() - 18) / 2, 10, 18, 18) : QRectF(width() - 27, 8, 18, 18),
                         QStringLiteral("more"), c.onSurface);
            if (m_share >= 0) {
                const QRectF bar(10, m_compact ? 30 : 34, width() - 20, 4);
                p.setPen(Qt::NoPen);
                p.setBrush(c.containerHighest);
                p.drawRoundedRect(bar, 2, 2);
                p.setBrush(c.primary);
                p.drawRoundedRect(QRectF(bar.topLeft(), QSizeF(bar.width() * m_share, 4)), 2, 2);
            }
            if (!m_compact) {
                QFont f = font();
                f.setPixelSize(14);
                f.setWeight(QFont::DemiBold);
                p.setFont(f);
                p.setPen(c.onSurface);
                p.drawText(QRect(10, 5, width() - 40, 24), Qt::AlignVCenter,
                           p.fontMetrics().elidedText(m_name, Qt::ElideRight, width() - 40));
                f.setPixelSize(12);
                f.setWeight(QFont::Normal);
                p.setFont(f);
                p.setPen(c.onSurfaceVariant);
                p.drawText(QRect(10, 40, width() - 20, 30), Qt::AlignVCenter | Qt::TextWordWrap, m_traffic);
            }
            paintFocusRing(p, rect(), 8);
        }

    private:
        bool m_compact = false;
        QString m_name, m_traffic;
        double m_share = -1;
    };

    class NavItem : public Pressable {
    public:
        NavItem(const QString &icon, const QString &text, bool action, QWidget *parent)
            : Pressable(parent), m_icon(icon), m_text(text), m_action(action) {
            setAccessibleName(text);
            setSizePolicy(QSizePolicy::Expanding, QSizePolicy::Fixed);
        }

        void setSelected(bool selected) {
            m_selected = selected;
            update();
        }

        void setCompact(bool compact) {
            m_compact = compact;
            setToolTip(m_text);
            updateGeometry();
            update();
        }

        QSize sizeHint() const override {
            return {m_compact ? 48 : crownNavWide - 24, m_action ? 37 : 42};
        }

        QSize minimumSizeHint() const override { return {40, sizeHint().height()}; }

    protected:
        void paintEvent(QPaintEvent *) override {
            const auto &c = Colors();
            QPainter p(this);
            p.setRenderHint(QPainter::Antialiasing);
            const QColor fg = m_selected ? c.onSecondaryContainer : m_action ? c.onSurface : c.onSurfaceVariant;
            const QColor bg = m_selected ? c.secondaryContainer : isHovered() || isPressed() ? c.containerHigh : QColor(Qt::transparent);
            p.setPen(m_action ? QPen(c.outlineVariant, 1) : QPen(Qt::NoPen));
            p.setBrush(bg);
            p.drawRoundedRect(QRectF(rect()).adjusted(0.5, 0.5, -0.5, -0.5), 8, 8);
            if (m_selected) {
                p.setPen(Qt::NoPen);
                p.setBrush(c.primary);
                p.drawRoundedRect(QRectF(0, (height() - 20) / 2.0, 3, 20), 1.5, 1.5);
            }
            p.setFont(textFont());
            const QFontMetrics fm(p.font());
            const int left = m_compact ? (width() - 19) / 2
                                       : m_action ? qMax(8, (width() - 29 - fm.horizontalAdvance(m_text)) / 2) : 11;
            Icons::Paint(p, QRectF(left, (height() - 19) / 2.0, 19, 19), m_icon, fg);
            if (!m_compact) {
                p.setPen(fg);
                const QRect area(left + 29, 0, width() - left - 36, height());
                p.drawText(area, Qt::AlignVCenter | Qt::AlignLeft, fm.elidedText(m_text, Qt::ElideRight, area.width()));
            }
            paintFocusRing(p, rect(), 8);
        }

    private:
        QFont textFont() const {
            QFont f = font();
            f.setPixelSize(14);
            f.setWeight(m_selected ? QFont::DemiBold : QFont::Medium);
            return f;
        }

        QString m_icon, m_text;
        bool m_action;
        bool m_selected = false;
        bool m_compact = false;
    };

    NavRail::NavRail(QWidget *parent) : QWidget(parent), m_layout(new QVBoxLayout(this)) {
        setObjectName(QStringLiteral("CrownNavRail"));
        setAccessibleName(tr("Sections"));
        m_layout->setSpacing(5);
        m_add = new NavItem(QStringLiteral("plus"), tr("Add"), true, this);
        m_layout->addSpacing(9);
        m_layout->addWidget(m_add);
        connect(m_add, &Pressable::clicked, this, [this] { emit currentChanged(0); });

        m_status = new QWidget(this);
        auto *statusLayout = new QHBoxLayout(m_status);
        statusLayout->setContentsMargins(8, 0, 8, 0);
        statusLayout->setSpacing(8);
        m_dot = new CrownNavDot(m_status);
        m_statusText = MakeText({}, TextRole::Label, m_status);
        m_statusText->setWordWrap(true);
        statusLayout->addWidget(m_dot, 0, Qt::AlignVCenter);
        statusLayout->addWidget(m_statusText, 1);
        m_status->hide();
        m_layout->addStretch(1);
        m_layout->addWidget(m_status);
        m_plan = new PlanButton(this);
        m_layout->addWidget(m_plan);
        // A bulk update emits several events per group. Bound the delay even if events keep coming.
        auto *planTimer = new QTimer(this);
        planTimer->setSingleShot(true);
        planTimer->setInterval(100);
        connect(planTimer, &QTimer::timeout, this, &NavRail::refreshPlan);
        const auto schedulePlan = [planTimer] {
            if (!planTimer->isActive()) planTimer->start();
        };
        // The entire plan is a menu button, including keyboard activation and right-click.
        const auto openPlanMenu = [this, planTimer] {
            const int id = m_plan->groupId;
            const auto url = m_plan->groupUrl;
            if (planTimer->isActive()) {
                planTimer->stop();
                refreshPlan();
            }
            // Never redirect a click on a deleted or superseded plan to its replacement.
            if (id >= 0 && id == m_plan->groupId && url == m_plan->groupUrl) emit subscriptionRequested(id, m_plan);
        };
        m_plan->setContextMenuPolicy(Qt::CustomContextMenu);
        connect(m_plan, &Pressable::clicked, this, openPlanMenu);
        connect(m_plan, &QWidget::customContextMenuRequested, this, openPlanMenu);
        auto *events = Engine::EngineEvents::instance();
        connect(events, &Engine::EngineEvents::groupsChanged, this, schedulePlan);
        connect(events, &Engine::EngineEvents::subscriptionFinished, this, schedulePlan);
        connect(events, &Engine::EngineEvents::subscriptionGroupChanged, this, schedulePlan);
        connect(Telemetry::TelemetryClient::instance(), &Telemetry::TelemetryClient::ownSubscriptionsChanged,
                this, schedulePlan);
        refreshPlan();
        m_repair = new NavItem(QStringLiteral("wrench"), tr("Repair"), false, this);
        m_layout->addWidget(m_repair);
        connect(m_repair, &Pressable::clicked, this, &NavRail::repairRequested);

        connect(SimpleTheme::instance(), &SimpleTheme::changed, this, [this] {
            update();
            m_dot->update();
        });
        setCompact(false);
    }

    int NavRail::addItem(const QString &icon, const QString &text) {
        auto *item = new NavItem(icon, text, false, this);
        m_layout->insertWidget(int(m_sections.size()), item);
        m_sections << item;
        // The Add page occupies index zero in SimpleWindow, but its action is never selected.
        const int index = int(m_sections.size());
        QWidget::setTabOrder(item, m_add);
        QWidget::setTabOrder(m_add, m_plan);
        QWidget::setTabOrder(m_plan, m_repair);
        connect(item, &Pressable::clicked, this, [this, index] { emit currentChanged(index); });
        item->setCompact(m_compact);
        return index;
    }

    void NavRail::setCurrent(int index) {
        m_repair->setSelected(index < 0);
        for (int i = 0; i < m_sections.size(); ++i) m_sections[i]->setSelected(i + 1 == index);
    }

    void NavRail::setCompact(bool compact) {
        m_compact = compact;
        if (compact) m_layout->setContentsMargins(6, 12, 6, 12);
        else m_layout->setContentsMargins(12, 14, 12, 14);
        for (auto *item : m_sections) item->setCompact(compact);
        m_plan->setCompact(compact);
        m_add->setCompact(compact);
        m_repair->setCompact(compact);
        m_statusText->setVisible(!compact);
        m_status->layout()->setAlignment(m_dot, compact ? Qt::AlignCenter : Qt::AlignVCenter);
        setFixedWidth(compact ? crownNavCompact : crownNavWide);
    }

    void NavRail::setStatus(const QString &text, StatusTone tone) {
        static_cast<CrownNavDot *>(m_dot)->tone = tone;
        m_dot->update();
        m_statusText->setText(text);
        m_status->setToolTip(text);
        updateStatusVisibility();
    }

    void NavRail::updateStatusVisibility() {
        m_status->setVisible(m_plan->isHidden() && !m_statusText->text().isEmpty());
    }

    void NavRail::refreshPlan() {
        const auto &repo = Configs::dataManager->groupsRepo;
        const int service = Managed::ServiceGroupId();
        std::shared_ptr<Configs::Group> plan;
        for (const int id : repo->GetGroupsTabOrder()) {
            const auto group = repo->GetGroup(id);
            if (!group || id == service || group->archive || group->url.trimmed().isEmpty()) continue;
            if (!plan) plan = group;
            if (Telemetry::TelemetryClient::instance()->isOwnSubscription(group->url.trimmed())) {
                plan = group;
                break;
            }
        }
        if (plan) {
            const auto traffic = Subscriptions::Texts::Traffic(plan->sub_info);
            const auto name = plan->name.simplified();
            m_plan->setPlan(plan->id, plan->url.trimmed(), name.isEmpty() ? tr("Subscription") : name,
                            traffic.isEmpty() ? tr("Quota not reported") : traffic, Subscriptions::Texts::LeftShare(plan->sub_info));
        } else {
            m_plan->setPlan(-1, {}, {}, {}, -1);
        }
        updateStatusVisibility();
    }

    QSize NavRail::sizeHint() const {
        return {m_compact ? crownNavCompact : crownNavWide, QWidget::sizeHint().height()};
    }

    void NavRail::paintEvent(QPaintEvent *) {
        QPainter p(this);
        p.fillRect(rect(), Colors().containerLowest);
        p.fillRect(width() - 1, 0, 1, height(), Colors().outlineVariant);
    }

}
