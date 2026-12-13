#include "src/crown/ui/widgets/Switch.h"

#include <QFocusEvent>
#include <QKeyEvent>
#include <QMouseEvent>
#include <QPainter>
#include <QPainterPath>
#include <QVariantAnimation>

#include "src/crown/ui/theme/SimpleTheme.h"
#include "src/crown/ui/widgets/Icons.h"
#include "src/crown/ui/widgets/WrapLines.h"

namespace {

    QColor crownSwitchMix(const QColor &a, const QColor &b, qreal t) {
        return QColor::fromRgbF(a.redF() + (b.redF() - a.redF()) * t, a.greenF() + (b.greenF() - a.greenF()) * t,
                                a.blueF() + (b.blueF() - a.blueF()) * t, a.alphaF() + (b.alphaF() - a.alphaF()) * t);
    }

    QFont crownSegmentFont(QFont font) {
        font.setPixelSize(13);
        font.setWeight(QFont::DemiBold);
        return font;
    }

    constexpr int crownSegmentPadding = 14;
    constexpr int crownSegmentIcon = 16;
    constexpr int crownSegmentHeight = 34;

}

namespace Crown::Ui {

    Switch::Switch(QWidget *parent) : Pressable(parent), m_animation(new QVariantAnimation(this)) {
        setSizePolicy(QSizePolicy::Fixed, QSizePolicy::Fixed);
        m_animation->setDuration(150);
        m_animation->setEasingCurve(QEasingCurve::OutCubic);
        connect(m_animation, &QVariantAnimation::valueChanged, this, [this](const QVariant &v) {
            m_progress = v.toReal();
            update();
        });
    }

    void Switch::setChecked(bool checked) {
        m_animation->stop();
        m_checked = checked;
        m_progress = checked ? 1 : 0;
        update();
    }

    void Switch::activate() {
        toggle();
        emit clicked();
    }

    void Switch::toggle() {
        m_checked = !m_checked;
        m_animation->stop();
        m_animation->setStartValue(m_progress);
        m_animation->setEndValue(m_checked ? 1.0 : 0.0);
        m_animation->start();
        emit toggled(m_checked);
    }

    void Switch::paintEvent(QPaintEvent *) {
        const auto &c = Colors();
        QPainter p(this);
        p.setRenderHint(QPainter::Antialiasing);
        if (!isEnabled()) p.setOpacity(0.38);
        const qreal t = m_progress;
        const QRectF track = QRectF(0, 0, 52, 32).translated((width() - 52) / 2.0, (height() - 32) / 2.0);
        // Off: container track with an outline; on: primary track.
        p.setPen(QPen(crownSwitchMix(c.outline, c.primary, t), 2));
        p.setBrush(crownSwitchMix(c.containerHighest, c.primary, t));
        p.drawRoundedRect(track.adjusted(1, 1, -1, -1), 15, 15);

        qreal thumb = 16 + 8 * t;
        if (isPressed()) thumb = 28;
        const qreal cx = track.left() + 16 + 20 * t;
        const QPointF centre(cx, track.center().y());
        if (isEnabled() && (isHovered() || isPressed())) {
            QColor halo = t > 0.5 ? c.primary : c.onSurface;
            halo.setAlphaF(0.08);
            p.setPen(Qt::NoPen);
            p.setBrush(halo);
            p.drawEllipse(centre, 20, 20);
        }
        p.setPen(Qt::NoPen);
        p.setBrush(crownSwitchMix(c.outline, c.onPrimary, t));
        p.drawEllipse(centre, thumb / 2, thumb / 2);
        p.setOpacity(1);
        paintFocusRing(p, track.adjusted(-3, -3, 3, 3), 19);
    }

    SegmentedButton::SegmentedButton(QWidget *parent) : QWidget(parent) {
        setAttribute(Qt::WA_Hover);
        setMouseTracking(true);
        setFocusPolicy(Qt::StrongFocus);
        setCursor(Qt::PointingHandCursor);
        // Narrower than its options when the place is (wrapped lines); taller then, by heightForWidth().
        QSizePolicy policy(QSizePolicy::Maximum, QSizePolicy::Minimum);
        policy.setHeightForWidth(true);
        setSizePolicy(policy);
        connect(SimpleTheme::instance(), &SimpleTheme::changed, this, qOverload<>(&QWidget::update));
    }

    void SegmentedButton::addOption(const QString &id, const QString &text, const QString &icon) {
        m_options.append({id, text, icon});
        if (m_current < 0) m_current = 0;
        updateGeometry();
        update();
    }

    void SegmentedButton::setCurrent(const QString &id) {
        for (int i = 0; i < m_options.size(); i++) {
            if (m_options[i].id == id) {
                m_current = i;
                update();
                return;
            }
        }
        // None of the options: nothing selected («настроены по отдельности» of a routing group).
        m_current = -1;
        update();
    }

    QString SegmentedButton::current() const {
        return m_current >= 0 && m_current < m_options.size() ? m_options[m_current].id : QString();
    }

    QVector<int> SegmentedButton::segmentWidths() const {
        const QFontMetrics fm(crownSegmentFont(font()));
        QVector<int> widths;
        for (const auto &o : m_options) {
            int w = crownSegmentPadding * 2 + fm.horizontalAdvance(o.text);
            if (!o.icon.isEmpty()) w += crownSegmentIcon + 6;
            widths << w;
        }
        return widths;
    }

    QVector<QVector<int>> SegmentedButton::lines(int width) const {
        // Inside the 1 px outline; the options of a line are 1 px apart.
        return WrapLines(segmentWidths(), width - 2, 1);
    }

    QSize SegmentedButton::sizeHint() const {
        int w = 0;
        for (int sw : segmentWidths()) w += sw;
        return {w + qMax(0, int(m_options.size()) - 1) + 2, crownSegmentHeight};
    }

    QSize SegmentedButton::minimumSizeHint() const {
        int w = 0;
        for (int sw : segmentWidths()) w = qMax(w, sw);
        return {w + 2, crownSegmentHeight};
    }

    int SegmentedButton::heightForWidth(int width) const {
        const int count = qMax(1, int(lines(width).size()));
        // Lines 1 px apart, as the options.
        return count * crownSegmentHeight + count - 1;
    }

    QVector<QRectF> SegmentedButton::segmentRects() const {
        const auto widths = segmentWidths();
        const auto rows = lines(width());
        QVector<QRectF> rects(widths.size());
        const qreal top = qMax(0, (height() - heightForWidth(width())) / 2);
        const qreal inner = width() - 2;
        for (int r = 0; r < rows.size(); r++) {
            const auto &row = rows[r];
            qreal natural = row.size() - 1;
            for (int i : row) natural += widths[i];
            // One line keeps the options' own widths; wrapped lines fill the width, so the outline stays a rectangle.
            const qreal extra = rows.size() > 1 ? qMax<qreal>(0, inner - natural) / row.size() : 0;
            qreal x = 1;
            for (int i : row) {
                rects[i] = QRectF(x, top + r * (crownSegmentHeight + 1), widths[i] + extra, crownSegmentHeight);
                x += widths[i] + extra + 1;
            }
        }
        return rects;
    }

    int SegmentedButton::segmentAt(const QPoint &pos) const {
        if (!rect().contains(pos)) return -1;
        const auto rects = segmentRects();
        // The 1 px gaps belong to the option on their left or above (contains() takes the right and bottom edges).
        for (int i = 0; i < rects.size(); i++) {
            if (rects[i].adjusted(-1, -1, 0, 0).contains(pos)) return i;
        }
        return -1;
    }

    void SegmentedButton::choose(int index) {
        if (index < 0 || index >= m_options.size() || index == m_current) return;
        m_current = index;
        update();
        emit currentChanged(m_options[index].id);
    }

    void SegmentedButton::paintEvent(QPaintEvent *) {
        const auto &c = Colors();
        QPainter p(this);
        p.setRenderHint(QPainter::Antialiasing);
        if (!isEnabled()) p.setOpacity(0.45);
        const auto widths = segmentWidths();
        const auto rects = segmentRects();
        const auto rows = lines(width());
        const int content = heightForWidth(width());
        const qreal top = qMax(0, (height() - content) / 2);
        const QRectF outer = QRectF(0, top, width(), content).adjusted(0.5, 0.5, -0.5, -0.5);
        const qreal radius = crownSegmentHeight / 2.0;
        QPainterPath clip;
        clip.addRoundedRect(outer, radius, radius);

        p.save();
        p.setClipPath(clip);
        p.setFont(crownSegmentFont(font()));
        const QFontMetrics fm(p.font());
        for (int i = 0; i < m_options.size(); i++) {
            const QRectF seg = rects[i];
            QColor bg = Qt::transparent;
            QColor fg = c.onSurface;
            if (i == m_current) {
                bg = c.secondaryContainer;
                fg = c.onSecondaryContainer;
            } else if (i == m_hovered && isEnabled()) {
                bg = c.onSurface;
                bg.setAlphaF(0.08);
            }
            p.fillRect(seg, bg);
            // An option widened to fill a wrapped line keeps its icon and text in the middle.
            qreal tx = seg.left() + qMax<qreal>(0, (seg.width() - widths[i]) / 2) + crownSegmentPadding;
            if (!m_options[i].icon.isEmpty()) {
                Icons::Paint(p, QRectF(tx, seg.top() + (seg.height() - crownSegmentIcon) / 2.0, crownSegmentIcon, crownSegmentIcon),
                             m_options[i].icon, fg);
                tx += crownSegmentIcon + 6;
            }
            p.setPen(fg);
            const QRectF textRect(tx, seg.top(), seg.right() - crownSegmentPadding / 2.0 - tx, seg.height());
            p.drawText(textRect, Qt::AlignVCenter | Qt::AlignLeft, fm.elidedText(m_options[i].text, Qt::ElideRight, int(textRect.width())));
        }
        // The lines between the options of a line, and between the lines.
        for (int r = 0; r < rows.size(); r++) {
            const auto &row = rows[r];
            for (int k = 0; k + 1 < row.size(); k++) p.fillRect(QRectF(rects[row[k]].right(), rects[row[k]].top(), 1, crownSegmentHeight), c.outline);
            if (r + 1 < rows.size()) p.fillRect(QRectF(0, rects[row.first()].bottom(), width(), 1), c.outline);
        }
        p.restore();
        p.setPen(QPen(c.outline, 1));
        p.setBrush(Qt::NoBrush);
        p.drawRoundedRect(outer, radius, radius);
        if (m_keyboardFocus && hasFocus()) {
            p.setPen(QPen(c.primary, 2));
            p.drawRoundedRect(outer.adjusted(0.5, 0.5, -0.5, -0.5), radius, radius);
        }
    }

    void SegmentedButton::mouseMoveEvent(QMouseEvent *event) {
        const int hovered = segmentAt(event->position().toPoint());
        if (hovered != m_hovered) {
            m_hovered = hovered;
            update();
        }
        QWidget::mouseMoveEvent(event);
    }

    // The press is taken here, not passed to the row behind; the release picks only the segment it started on.
    void SegmentedButton::mousePressEvent(QMouseEvent *event) {
        if (event->button() != Qt::LeftButton) {
            QWidget::mousePressEvent(event);
            return;
        }
        m_pressed = segmentAt(event->position().toPoint());
        event->accept();
    }

    void SegmentedButton::mouseReleaseEvent(QMouseEvent *event) {
        if (event->button() != Qt::LeftButton) {
            QWidget::mouseReleaseEvent(event);
            return;
        }
        const int released = segmentAt(event->position().toPoint());
        if (m_pressed >= 0 && released == m_pressed) {
            m_keyboardFocus = false;
            choose(released);
        }
        m_pressed = -1;
        event->accept();
    }

    void SegmentedButton::leaveEvent(QEvent *event) {
        m_hovered = -1;
        update();
        QWidget::leaveEvent(event);
    }

    void SegmentedButton::keyPressEvent(QKeyEvent *event) {
        const bool rtl = layoutDirection() == Qt::RightToLeft;
        if ((event->key() == Qt::Key_Left || event->key() == Qt::Key_Right) && !m_options.isEmpty()) {
            const bool forward = (event->key() == Qt::Key_Right) != rtl;
            choose(qBound(0, m_current + (forward ? 1 : -1), int(m_options.size()) - 1));
            return;
        }
        QWidget::keyPressEvent(event);
    }

    void SegmentedButton::focusInEvent(QFocusEvent *event) {
        const auto reason = event->reason();
        m_keyboardFocus = reason == Qt::TabFocusReason || reason == Qt::BacktabFocusReason || reason == Qt::ShortcutFocusReason;
        update();
        QWidget::focusInEvent(event);
    }

    void SegmentedButton::focusOutEvent(QFocusEvent *event) {
        m_keyboardFocus = false;
        update();
        QWidget::focusOutEvent(event);
    }

}
