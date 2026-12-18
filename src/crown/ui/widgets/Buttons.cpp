#include "src/crown/ui/widgets/Buttons.h"

#include <QPainter>
#include <QTextDocument>

#include "src/crown/ui/theme/SimpleTheme.h"
#include "src/crown/ui/widgets/Icons.h"

namespace {

    QColor crownButtonOverlay(const QColor &base, const QColor &content, qreal amount) {
        if (amount <= 0) return base;
        if (base.alpha() == 0) {
            QColor c = content;
            c.setAlphaF(amount);
            return c;
        }
        return QColor::fromRgbF(base.redF() + (content.redF() - base.redF()) * amount,
                                base.greenF() + (content.greenF() - base.greenF()) * amount,
                                base.blueF() + (content.blueF() - base.blueF()) * amount);
    }

    QFont crownButtonFont(QFont font) {
        font.setPixelSize(15);
        font.setWeight(QFont::DemiBold);
        return font;
    }

}

namespace Crown::Ui {

    TextButton::TextButton(const QString &text, Style style, QWidget *parent) : Pressable(parent), m_style(style) {
        setText(text);
        setSizePolicy(QSizePolicy::Fixed, QSizePolicy::Fixed);
    }

    void TextButton::setText(const QString &text) {
        m_text = text;
        setAccessibleName(text);
        updateGeometry();
        update();
    }

    void TextButton::setIconName(const QString &icon) {
        m_icon = icon;
        updateGeometry();
        update();
    }

    void TextButton::setButtonStyle(Style style) {
        if (style == m_style) return;
        m_style = style;
        updateGeometry();
        update();
    }

    void TextButton::setOnInverse(bool onInverse) {
        m_onInverse = onInverse;
        update();
    }

    QSize TextButton::sizeHint() const {
        const QFontMetrics fm(crownButtonFont(font()));
        const int pad = m_style == Style::Text ? 12 : 18;
        int w = pad * 2 + fm.horizontalAdvance(m_text);
        if (!m_icon.isEmpty()) w += 18 + 8;
        return {w, 40};
    }

    void TextButton::paintEvent(QPaintEvent *) {
        const auto &c = Colors();
        QColor bg, fg;
        switch (m_style) {
            case Style::Filled: bg = c.primary; fg = c.onPrimary; break;
            case Style::Tonal: bg = c.primaryContainer; fg = c.onPrimaryContainer; break;
            case Style::Text: bg = Qt::transparent; fg = m_onInverse ? c.inversePrimary : c.primary; break;
        }
        const qreal layer = !isEnabled() ? 0 : isPressed() ? 0.12 : isHovered() ? 0.08 : 0;
        QPainter p(this);
        p.setRenderHint(QPainter::Antialiasing);
        if (!isEnabled()) p.setOpacity(0.45);
        const QRectF r = QRectF(rect()).adjusted(0.5, 0.5, -0.5, -0.5);
        const qreal radius = r.height() / 2;
        p.setPen(Qt::NoPen);
        p.setBrush(crownButtonOverlay(bg, fg, layer));
        p.drawRoundedRect(r, radius, radius);

        const int pad = m_style == Style::Text ? 12 : 18;
        int x = pad;
        if (!m_icon.isEmpty()) {
            Icons::Paint(p, QRectF(x, (height() - 18) / 2.0, 18, 18), m_icon, fg);
            x += 18 + 8;
        }
        p.setFont(crownButtonFont(font()));
        p.setPen(fg);
        p.drawText(QRect(x, 0, width() - x - pad + 1, height()), Qt::AlignVCenter | Qt::AlignLeft, m_text);
        p.setOpacity(1);
        paintFocusRing(p, rect(), radius, m_style == Style::Filled);
    }

    IconButton::IconButton(const QString &icon, const QString &accessibleText, Style style, QWidget *parent)
        : Pressable(parent), m_icon(icon), m_style(style) {
        setAccessibleName(accessibleText);
        // A tooltip renders what looks like markup; the text may carry a server's name.
        setToolTip(accessibleText.isEmpty() ? QString() : Qt::convertFromPlainText(accessibleText, Qt::WhiteSpaceNormal));
        setSizePolicy(QSizePolicy::Fixed, QSizePolicy::Fixed);
    }

    void IconButton::setIconName(const QString &icon) {
        m_icon = icon;
        update();
    }

    void IconButton::setStyle(Style style) {
        m_style = style;
        update();
    }

    void IconButton::setDiameter(int diameter) {
        m_diameter = diameter;
        updateGeometry();
        update();
    }

    void IconButton::setIconScale(qreal scale) {
        m_iconScale = scale;
        update();
    }

    void IconButton::paintEvent(QPaintEvent *) {
        const auto &c = Colors();
        QColor bg, fg;
        switch (m_style) {
            case Style::Standard: bg = Qt::transparent; fg = c.onSurfaceVariant; break;
            case Style::Filled: bg = c.primary; fg = c.onPrimary; break;
            case Style::Tonal: bg = c.primaryContainer; fg = c.onPrimaryContainer; break;
        }
        QPainter p(this);
        p.setRenderHint(QPainter::Antialiasing);
        if (!isEnabled()) p.setOpacity(0.45);
        const qreal side = qMin(width(), height());
        const QRectF circle((width() - side) / 2.0, (height() - side) / 2.0, side, side);
        p.setPen(Qt::NoPen);
        if (m_style == Style::Standard) {
            if (isEnabled() && (isHovered() || isPressed())) p.setBrush(c.containerHighest);
            else p.setBrush(Qt::NoBrush);
        } else {
            p.setBrush(crownButtonOverlay(bg, fg, !isEnabled() ? 0 : isPressed() ? 0.12 : isHovered() ? 0.08 : 0));
        }
        p.drawEllipse(circle);
        const qreal iconSide = side * m_iconScale;
        Icons::Paint(p, QRectF(circle.center().x() - iconSide / 2, circle.center().y() - iconSide / 2, iconSide, iconSide), m_icon, fg);
        p.setOpacity(1);
        paintFocusRing(p, circle, side / 2, m_style == Style::Filled);
    }

}
