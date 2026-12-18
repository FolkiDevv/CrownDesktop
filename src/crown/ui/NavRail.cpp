#include "src/crown/ui/NavRail.h"

#include <QHBoxLayout>
#include <QLabel>
#include <QPainter>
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
        QWidget::setTabOrder(m_add, m_repair);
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
        m_status->setVisible(!text.isEmpty());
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
