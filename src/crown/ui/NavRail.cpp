#include "src/crown/ui/NavRail.h"

#include <QHBoxLayout>
#include <QLabel>
#include <QPainter>
#include <QVBoxLayout>

#include "src/crown/ui/theme/SimpleTheme.h"
#include "src/crown/ui/widgets/Icons.h"
#include "src/crown/ui/widgets/Pressable.h"

namespace {

    constexpr int crownNavWide = 212;
    // The mockup's 96 px: «Маршрутизация» under its icon fits a compact item 84 px wide.
    constexpr int crownNavCompact = 96;
    constexpr int crownNavCompactItem = 84;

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

    // «Добавить» (a tonal FAB) or a destination of the rail.
    class NavItem : public Pressable {
    public:
        NavItem(const QString &icon, const QString &text, bool fab, QWidget *parent)
            : Pressable(parent), m_icon(icon), m_text(text), m_fab(fab) {
            setAccessibleName(text);
            setSizePolicy(fab ? QSizePolicy::Fixed : QSizePolicy::Expanding, QSizePolicy::Fixed);
        }

        void setSelected(bool selected) {
            m_selected = selected;
            update();
        }

        void setCompact(bool compact) {
            m_compact = compact;
            setToolTip(compact ? m_text : QString());
            updateGeometry();
            update();
        }

        QSize sizeHint() const override {
            if (m_fab) {
                if (m_compact) return {48, 48};
                return {14 + 22 + 10 + QFontMetrics(textFont()).horizontalAdvance(m_text) + 18, 48};
            }
            return m_compact ? QSize(crownNavCompactItem, 56) : QSize(crownNavWide - 24, 44);
        }

        QSize minimumSizeHint() const override { return m_fab || m_compact ? sizeHint() : QSize(44, 44); }

    protected:
        void paintEvent(QPaintEvent *) override {
            const auto &c = Colors();
            QPainter p(this);
            p.setRenderHint(QPainter::Antialiasing);
            QColor bg = Qt::transparent, fg = c.onSurfaceVariant;
            if (m_fab) {
                bg = c.primaryContainer;
                fg = c.onPrimaryContainer;
                if (isHovered() || isPressed()) bg = bg.darker(isPressed() ? 106 : 103);
            } else if (m_selected) {
                bg = c.secondaryContainer;
                fg = c.onSecondaryContainer;
            } else if (isHovered() || isPressed()) {
                bg = c.containerHigh;
            }
            const qreal radius = m_fab || m_compact ? 16 : height() / 2.0;
            p.setPen(Qt::NoPen);
            p.setBrush(bg);
            p.drawRoundedRect(QRectF(rect()), radius, radius);

            QFont f = textFont();
            if (m_compact && !m_fab) {
                // 11 px as in the mockup; a label wider than the item (a font with wider letters) shrinks to fit rather
                // than lose its end.
                f.setPixelSize(11);
                while (f.pixelSize() > 9 && QFontMetrics(f).horizontalAdvance(m_text) > width() - 4) f.setPixelSize(f.pixelSize() - 1);
                Icons::Paint(p, QRectF((width() - 22) / 2.0, 8, 22, 22), m_icon, fg);
                p.setFont(f);
                p.setPen(fg);
                p.drawText(QRect(0, 32, width(), height() - 34), Qt::AlignHCenter | Qt::AlignTop,
                           QFontMetrics(f).elidedText(m_text, Qt::ElideRight, width()));
            } else if (m_compact) {
                Icons::Paint(p, QRectF((width() - 22) / 2.0, (height() - 22) / 2.0, 22, 22), m_icon, fg);
            } else {
                const int left = m_fab ? 14 : 16;
                Icons::Paint(p, QRectF(left, (height() - 22) / 2.0, 22, 22), m_icon, fg);
                const int textX = left + 22 + (m_fab ? 10 : 12);
                p.setFont(f);
                p.setPen(fg);
                p.drawText(QRect(textX, 0, width() - textX - 8, height()), Qt::AlignVCenter | Qt::AlignLeft,
                           QFontMetrics(f).elidedText(m_text, Qt::ElideRight, width() - textX - 8));
            }
            paintFocusRing(p, rect(), radius);
        }

    private:
        QFont textFont() const {
            QFont f = font();
            f.setPixelSize(15);
            f.setWeight(m_fab || m_selected ? QFont::Bold : QFont::Medium);
            return f;
        }

        QString m_icon, m_text;
        bool m_fab;
        bool m_selected = false;
        bool m_compact = false;
    };

    NavRail::NavRail(QWidget *parent) : QWidget(parent), m_layout(new QVBoxLayout(this)) {
        setObjectName(QStringLiteral("CrownNavRail"));
        setAccessibleName(tr("Sections"));
        m_layout->setSpacing(4);
        auto *add = new NavItem(QStringLiteral("plus"), tr("Add"), true, this);
        m_items << add;
        m_layout->addWidget(add, 0, Qt::AlignLeft);
        m_layout->addSpacing(10);
        connect(add, &Pressable::clicked, this, [this] { emit currentChanged(0); });

        m_status = new QWidget(this);
        auto *statusLayout = new QHBoxLayout(m_status);
        statusLayout->setContentsMargins(8, 0, 8, 0);
        statusLayout->setSpacing(8);
        m_dot = new CrownNavDot(m_status);
        m_statusText = MakeText({}, TextRole::Label, m_status);
        m_statusText->setWordWrap(false);
        statusLayout->addWidget(m_dot, 0, Qt::AlignVCenter);
        statusLayout->addWidget(m_statusText, 1);
        m_status->hide();
        m_layout->addStretch(1);
        m_layout->addWidget(m_status);

        connect(SimpleTheme::instance(), &SimpleTheme::changed, this, [this] {
            update();
            m_dot->update();
        });
        setCompact(false);
    }

    int NavRail::addItem(const QString &icon, const QString &text) {
        auto *item = new NavItem(icon, text, false, this);
        const int index = int(m_items.size());
        m_items << item;
        // After «Добавить», its spacing and the destinations already added.
        m_layout->insertWidget(index + 1, item);
        connect(item, &Pressable::clicked, this, [this, index] { emit currentChanged(index); });
        item->setCompact(m_compact);
        return index;
    }

    void NavRail::setCurrent(int index) {
        for (int i = 1; i < m_items.size(); i++) m_items[i]->setSelected(i == index);
    }

    void NavRail::setCompact(bool compact) {
        m_compact = compact;
        if (compact) m_layout->setContentsMargins(6, 12, 6, 12);
        else m_layout->setContentsMargins(12, 14, 12, 14);
        for (auto *item : m_items) {
            item->setCompact(compact);
            m_layout->setAlignment(item, compact ? Qt::AlignHCenter : (item == m_items.first() ? Qt::AlignLeft : Qt::Alignment()));
        }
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
        p.fillRect(rect(), Colors().containerLow);
    }

}
