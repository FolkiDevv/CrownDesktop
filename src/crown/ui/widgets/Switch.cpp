#include "src/crown/ui/widgets/Switch.h"

#include <QFocusEvent>
#include <QKeyEvent>
#include <QMouseEvent>
#include <QPainter>
#include <QPainterPath>
#include <QVariantAnimation>

#include "src/crown/ui/theme/SimpleTheme.h"
#include "src/crown/ui/widgets/Icons.h"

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
        setSizePolicy(QSizePolicy::Fixed, QSizePolicy::Fixed);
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

    QSize SegmentedButton::sizeHint() const {
        int w = 0;
        for (int sw : segmentWidths()) w += sw;
        return {w + qMax(0, int(m_options.size()) - 1) + 2, crownSegmentHeight};
    }

    int SegmentedButton::segmentAt(const QPoint &pos) const {
        if (!rect().contains(pos)) return -1;
        int x = 1;
        const auto widths = segmentWidths();
        for (int i = 0; i < widths.size(); i++) {
            x += widths[i] + 1;
            if (pos.x() < x) return i;
        }
        return widths.isEmpty() ? -1 : int(widths.size()) - 1;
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
        const QRectF outer = QRectF(rect()).adjusted(0.5, 0.5, -0.5, -0.5);
        const qreal radius = outer.height() / 2;
        QPainterPath clip;
        clip.addRoundedRect(outer, radius, radius);

        p.save();
        p.setClipPath(clip);
        const auto widths = segmentWidths();
        p.setFont(crownSegmentFont(font()));
        qreal x = 1;
        for (int i = 0; i < m_options.size(); i++) {
            const QRectF seg(x, 0, widths[i], height());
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
            qreal tx = seg.left() + crownSegmentPadding;
            if (!m_options[i].icon.isEmpty()) {
                Icons::Paint(p, QRectF(tx, (height() - crownSegmentIcon) / 2.0, crownSegmentIcon, crownSegmentIcon), m_options[i].icon, fg);
                tx += crownSegmentIcon + 6;
            }
            p.setPen(fg);
            p.drawText(QRectF(tx, 0, seg.right() - tx, height()), Qt::AlignVCenter | Qt::AlignLeft, m_options[i].text);
            x += widths[i];
            if (i + 1 < m_options.size()) {
                p.fillRect(QRectF(x, 0, 1, height()), c.outline);
                x += 1;
            }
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
