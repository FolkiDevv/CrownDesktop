#include "src/crown/ui/home/BannerAction.h"

#include <QPainter>

#include "src/crown/ui/theme/SimpleTheme.h"
#include "src/crown/ui/widgets/Card.h"

namespace Crown::Ui {

    BannerAction::BannerAction(const QString &text, Card *banner, QWidget *parent) : Pressable(parent), m_text(text), m_banner(banner) {
        setAccessibleName(text);
        setSizePolicy(QSizePolicy::Fixed, QSizePolicy::Fixed);
    }

    QSize BannerAction::sizeHint() const {
        return {QFontMetrics(actionFont()).horizontalAdvance(m_text) + 20, 32};
    }

    void BannerAction::setText(const QString &text) {
        m_text = text;
        setAccessibleName(text);
        updateGeometry();
        update();
    }

    void BannerAction::paintEvent(QPaintEvent *) {
        const auto &c = Colors();
        QColor fg = c.primary;
        switch (m_banner->tone()) {
            case Card::Tone::Error: fg = c.onErrorContainer; break;
            case Card::Tone::Warning: fg = c.onWarningContainer; break;
            case Card::Tone::Info: fg = c.onSecondaryContainer; break;
            case Card::Tone::Normal: break;
        }
        QPainter p(this);
        p.setRenderHint(QPainter::Antialiasing);
        if (isHovered() || isPressed()) {
            QColor layer = fg;
            layer.setAlphaF(isPressed() ? 0.14 : 0.10);
            p.setPen(Qt::NoPen);
            p.setBrush(layer);
            p.drawRoundedRect(QRectF(rect()), 16, 16);
        }
        p.setFont(actionFont());
        p.setPen(fg);
        p.drawText(rect(), Qt::AlignCenter, m_text);
        paintFocusRing(p, rect(), 16);
    }

    QFont BannerAction::actionFont() const {
        QFont font = this->font();
        font.setPixelSize(14);
        font.setBold(true);
        return font;
    }

}
