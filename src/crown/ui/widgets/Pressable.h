#pragma once

#include <QWidget>

class QLabel;
class QPainter;

namespace Crown::Ui {

    // Mono: an address. Path: a path or a file name, as the mockup's .mono. Error: what is wrong with a field, under it.
    enum class TextRole { Page, Section, Title, Body, Sub, Label, DialogTitle, DialogBody, Mono, Path, Error };

    // A label in one of the simple interface's text roles; the colours and sizes live in SimpleTheme::styleSheet().
    QLabel *MakeText(const QString &text, TextRole role, QWidget *parent = nullptr);

    // Display-only break opportunities in unbroken names, hosts and addresses.
    QString BreakableText(const QString &text, qsizetype limit = 16);

    // Base of the simple interface's clickable surfaces: hover and press state, a pointing cursor, Space/Enter, a focus
    // ring only for keyboard focus. Subclasses paint themselves from SimpleTheme's colours.
    class Pressable : public QWidget {
        Q_OBJECT

    public:
        explicit Pressable(QWidget *parent = nullptr);

        void setClickable(bool clickable);
        bool isClickable() const { return m_clickable; }

    signals:
        void clicked();

    protected:
        bool isHovered() const { return m_hovered; }
        bool isPressed() const { return m_pressed; }
        // A reused row can change its target between mouse press and release.
        void cancelPress() { m_pressed = false; }
        bool isKeyboardFocused() const { return m_keyboardFocus && hasFocus(); }
        // Draws a contrasting focus ring inside `rect` when the widget got focus from the keyboard.
        void paintFocusRing(QPainter &painter, const QRectF &rect, qreal radius, bool filled = false) const;
        virtual void activate();

        void enterEvent(QEnterEvent *event) override;
        void leaveEvent(QEvent *event) override;
        void mousePressEvent(QMouseEvent *event) override;
        void mouseReleaseEvent(QMouseEvent *event) override;
        void keyPressEvent(QKeyEvent *event) override;
        void focusInEvent(QFocusEvent *event) override;
        void focusOutEvent(QFocusEvent *event) override;
        void changeEvent(QEvent *event) override;

    private:
        bool m_clickable = true;
        bool m_hovered = false;
        bool m_pressed = false;
        bool m_keyboardFocus = false;
    };

}
