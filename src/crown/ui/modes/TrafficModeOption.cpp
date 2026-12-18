#include "src/crown/ui/modes/TrafficModeOption.h"

#include <QHBoxLayout>
#include <QLabel>
#include <QPainter>
#include <QPainterPath>
#include <QVBoxLayout>

#include "src/crown/ui/theme/SimpleTheme.h"

namespace {

    // A rectangle with only the chosen outer corners rounded, as the rows of a settings group.
    QPainterPath crownModeRowShape(const QRectF &r, bool top, bool bottom) {
        constexpr qreal radius = 9;
        constexpr qreal small = 0;
        const qreal tr = top ? radius : small;
        const qreal br = bottom ? radius : small;
        QPainterPath path;
        path.moveTo(r.left() + tr, r.top());
        path.lineTo(r.right() - tr, r.top());
        path.quadTo(r.right(), r.top(), r.right(), r.top() + tr);
        path.lineTo(r.right(), r.bottom() - br);
        path.quadTo(r.right(), r.bottom(), r.right() - br, r.bottom());
        path.lineTo(r.left() + br, r.bottom());
        path.quadTo(r.left(), r.bottom(), r.left(), r.bottom() - br);
        path.lineTo(r.left(), r.top() + tr);
        path.quadTo(r.left(), r.top(), r.left() + tr, r.top());
        path.closeSubpath();
        return path;
    }

}

namespace Crown::Ui {

    TrafficModeOption::TrafficModeOption(const TrafficModes::Option &option, bool checked, QWidget *parent)
        : Pressable(parent), m_mode(option.mode), m_checked(checked) {
        auto *row = new QHBoxLayout(this);
        // The radio is painted in the left margin.
        row->setContentsMargins(46, 10, 14, 10);
        auto *texts = new QVBoxLayout;
        texts->setSpacing(1);
        texts->addWidget(MakeText(option.title, TextRole::Title, this));
        auto *description = MakeText(option.description, TextRole::Sub, this);
        description->setWordWrap(true);
        texts->addWidget(description);
        row->addLayout(texts, 1);
        setSizePolicy(QSizePolicy::Preferred, QSizePolicy::Minimum);
        setAccessibleName(option.title);
        setAccessibleDescription(option.description);
    }

    void TrafficModeOption::setChecked(bool checked) {
        if (checked == m_checked) return;
        m_checked = checked;
        update();
    }

    void TrafficModeOption::setRoundedCorners(bool top, bool bottom) {
        m_roundTop = top;
        m_roundBottom = bottom;
        update();
    }

    void TrafficModeOption::paintEvent(QPaintEvent *) {
        const auto &c = Colors();
        QPainter p(this);
        p.setRenderHint(QPainter::Antialiasing);
        p.setPen(QPen(c.outlineVariant, 1));
        p.setBrush(isHovered() || isPressed() ? c.containerHigh : m_checked ? c.container : c.containerLow);
        p.drawPath(crownModeRowShape(QRectF(rect()).adjusted(0.5, 0.5, -0.5, -0.5), m_roundTop, m_roundBottom));

        // The mockup's .radio: a 20 px ring, filled with a 10 px dot when chosen.
        const QPointF centre(14 + 10, height() / 2.0);
        p.setBrush(Qt::NoBrush);
        p.setPen(QPen(m_checked ? c.primary : c.outline, 2));
        p.drawEllipse(centre, 9, 9);
        if (m_checked) {
            p.setPen(Qt::NoPen);
            p.setBrush(c.primary);
            p.drawEllipse(centre, 5, 5);
        }
        if (isKeyboardFocused()) {
            p.setPen(QPen(c.primary, 2));
            p.setBrush(Qt::NoBrush);
            p.drawPath(crownModeRowShape(QRectF(rect()).adjusted(1, 1, -1, -1), m_roundTop, m_roundBottom));
        }
    }

}
