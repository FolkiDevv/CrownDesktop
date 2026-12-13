#include "src/crown/ui/widgets/Pressable.h"

#include <QKeyEvent>
#include <QLabel>
#include <QPainter>

#include "src/crown/ui/theme/SimpleTheme.h"

namespace Crown::Ui {

    QLabel *MakeText(const QString &text, TextRole role, QWidget *parent) {
        static const char *const names[] = {"page", "section", "title", "body", "sub", "label", "dialogTitle", "dialogBody", "mono", "path", "error"};
        auto *label = new QLabel(text, parent);
        label->setProperty("crownText", QString::fromLatin1(names[static_cast<int>(role)]));
        label->setTextFormat(Qt::PlainText);
        if (role != TextRole::Page && role != TextRole::Section) label->setWordWrap(true);
        return label;
    }

    Pressable::Pressable(QWidget *parent) : QWidget(parent) {
        setAttribute(Qt::WA_Hover);
        setFocusPolicy(Qt::StrongFocus);
        setCursor(Qt::PointingHandCursor);
        connect(SimpleTheme::instance(), &SimpleTheme::changed, this, qOverload<>(&QWidget::update));
    }

    void Pressable::setClickable(bool clickable) {
        m_clickable = clickable;
        setFocusPolicy(clickable ? Qt::StrongFocus : Qt::NoFocus);
        if (clickable) setCursor(Qt::PointingHandCursor);
        else unsetCursor();
        update();
    }

    void Pressable::activate() {
        emit clicked();
    }

    void Pressable::paintFocusRing(QPainter &painter, const QRectF &rect, qreal radius) const {
        if (!m_keyboardFocus || !hasFocus()) return;
        painter.save();
        painter.setRenderHint(QPainter::Antialiasing);
        painter.setPen(QPen(Colors().primary, 2));
        painter.setBrush(Qt::NoBrush);
        painter.drawRoundedRect(rect.adjusted(1, 1, -1, -1), radius, radius);
        painter.restore();
    }

    void Pressable::enterEvent(QEnterEvent *event) {
        m_hovered = true;
        update();
        QWidget::enterEvent(event);
    }

    void Pressable::leaveEvent(QEvent *event) {
        m_hovered = false;
        m_pressed = false;
        update();
        QWidget::leaveEvent(event);
    }

    void Pressable::mousePressEvent(QMouseEvent *event) {
        if (!m_clickable || event->button() != Qt::LeftButton) return QWidget::mousePressEvent(event);
        m_pressed = true;
        m_keyboardFocus = false;
        update();
    }

    void Pressable::mouseReleaseEvent(QMouseEvent *event) {
        if (!m_clickable || event->button() != Qt::LeftButton) return QWidget::mouseReleaseEvent(event);
        const bool wasPressed = m_pressed;
        m_pressed = false;
        update();
        if (wasPressed && rect().contains(event->position().toPoint())) activate();
    }

    void Pressable::keyPressEvent(QKeyEvent *event) {
        if (m_clickable && !event->isAutoRepeat() &&
            (event->key() == Qt::Key_Space || event->key() == Qt::Key_Return || event->key() == Qt::Key_Enter)) {
            activate();
            return;
        }
        QWidget::keyPressEvent(event);
    }

    void Pressable::focusInEvent(QFocusEvent *event) {
        const auto reason = event->reason();
        m_keyboardFocus = reason == Qt::TabFocusReason || reason == Qt::BacktabFocusReason || reason == Qt::ShortcutFocusReason;
        update();
        QWidget::focusInEvent(event);
    }

    void Pressable::focusOutEvent(QFocusEvent *event) {
        m_keyboardFocus = false;
        update();
        QWidget::focusOutEvent(event);
    }

    void Pressable::changeEvent(QEvent *event) {
        if (event->type() == QEvent::EnabledChange) {
            if (!isEnabled()) m_hovered = m_pressed = false;
            update();
        }
        QWidget::changeEvent(event);
    }

}
