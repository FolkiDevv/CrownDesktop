#include "src/crown/ui/widgets/Pressable.h"

#include <QKeyEvent>
#include <QLabel>
#include <QPainter>
#include <QTextBoundaryFinder>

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

    // `text` with zero-width spaces as break points inside long runs, for display only. Only between whole characters
    // (grapheme clusters) of simple scripts: a break point inside a flag, an emoji sequence, a combining mark, or between
    // joining letters (Arabic, Devanagari, …) would change how the name is drawn. So a long name in such a script without
    // a space is not broken.
    QString BreakableText(const QString &text, qsizetype limit) {
        const auto simple = [](char32_t c) {
            const auto script = QChar::script(c);
            const auto joining = QChar::joiningType(c);
            // Common holds the Arabic tatweel, which joins.
            return (script == QChar::Script_Latin || script == QChar::Script_Common || script == QChar::Script_Cyrillic ||
                    script == QChar::Script_Greek) &&
                   (joining == QChar::Joining_None || joining == QChar::Joining_Transparent);
        };
        const auto codePoint = [&text](qsizetype i) -> char32_t {
            if (text.at(i).isHighSurrogate() && i + 1 < text.size() && text.at(i + 1).isLowSurrogate()) {
                return QChar::surrogateToUcs4(text.at(i), text.at(i + 1));
            }
            return text.at(i).unicode();
        };
        QString out;
        out.reserve(text.size() * 2);
        QTextBoundaryFinder finder(QTextBoundaryFinder::Grapheme, text);
        qsizetype start = 0;
        qsizetype run = 0;
        char32_t previous = 0;
        for (qsizetype end = finder.toNextBoundary(); end > 0; end = finder.toNextBoundary()) {
            const char32_t first = codePoint(start);
            // Only a plain space is a break point (simplified() made every other breaking space one); a no-break space is not.
            if (first == U' ') {
                run = 0;
            } else {
                if (run >= limit && simple(previous) && simple(first)) out += QChar(0x200B);
                run++;
            }
            out += QStringView(text).mid(start, end - start);
            previous = first;
            start = end;
        }
        return out;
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

    void Pressable::paintFocusRing(QPainter &painter, const QRectF &rect, qreal radius, bool filled) const {
        if (!m_keyboardFocus || !hasFocus()) return;
        painter.save();
        painter.setRenderHint(QPainter::Antialiasing);
        painter.setPen(QPen(filled ? Colors().onPrimary : Colors().primary, 2));
        painter.setBrush(Qt::NoBrush);
        const int inset = filled ? 3 : 1;
        const qreal corner = filled ? qMax<qreal>(0, radius - inset) : radius;
        painter.drawRoundedRect(rect.adjusted(inset, inset, -inset, -inset), corner, corner);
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
        if (reason != Qt::PopupFocusReason) {
            m_keyboardFocus = reason == Qt::TabFocusReason || reason == Qt::BacktabFocusReason || reason == Qt::ShortcutFocusReason;
        }
        update();
        QWidget::focusInEvent(event);
    }

    void Pressable::focusOutEvent(QFocusEvent *event) {
        if (event->reason() != Qt::PopupFocusReason) m_keyboardFocus = false;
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
