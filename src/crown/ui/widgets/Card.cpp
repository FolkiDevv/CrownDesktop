#include "src/crown/ui/widgets/Card.h"

#include <QHBoxLayout>
#include <QLabel>
#include <QPainter>
#include <QStyle>
#include <QVBoxLayout>

#include "src/crown/ui/theme/SimpleTheme.h"
#include "src/crown/ui/widgets/Icons.h"

namespace {

    QColor crownCardLayer(const QColor &base, const QColor &content, qreal amount) {
        return QColor::fromRgbF(base.redF() + (content.redF() - base.redF()) * amount,
                                base.greenF() + (content.greenF() - base.greenF()) * amount,
                                base.blueF() + (content.blueF() - base.blueF()) * amount);
    }

    class CrownCardAvatar : public QWidget {
    public:
        CrownCardAvatar(Crown::Ui::Card *card, QWidget *parent) : QWidget(parent), m_card(card) { setFixedSize(36, 36); }

    protected:
        void paintEvent(QPaintEvent *) override {
            const auto &c = Crown::Ui::Colors();
            const bool warning = m_card->tone() == Crown::Ui::Card::Tone::Warning;
            QPainter p(this);
            p.setRenderHint(QPainter::Antialiasing);
            p.setPen(Qt::NoPen);
            p.setBrush(warning ? c.onWarningContainer : m_card->isEmphasized() ? c.primary : c.primaryContainer);
            p.drawRoundedRect(QRectF(rect()), 10, 10);
        }

    private:
        Crown::Ui::Card *m_card;
    };

}

namespace Crown::Ui {

    LineIcon::LineIcon(const QString &icon, int size, QWidget *parent) : QWidget(parent), m_icon(icon), m_size(size) {
        setSizePolicy(QSizePolicy::Fixed, QSizePolicy::Fixed);
        setAttribute(Qt::WA_TransparentForMouseEvents);
    }

    void LineIcon::setIconName(const QString &icon) {
        m_icon = icon;
        update();
    }

    void LineIcon::setColor(const QColor &color) {
        m_color = color;
        update();
    }

    void LineIcon::paintEvent(QPaintEvent *) {
        QPainter p(this);
        const QColor color = m_color.isValid() ? m_color : palette().color(QPalette::WindowText);
        const qreal side = qMin(width(), height());
        Icons::Paint(p, QRectF((width() - side) / 2.0, (height() - side) / 2.0, side, side), m_icon, color);
    }

    Card::Card(QWidget *parent) : Pressable(parent), m_layout(new QHBoxLayout(this)) {
        m_layout->setContentsMargins(16, 14, 10, 14);
        m_layout->setSpacing(14);
        // Not Fixed: a layout caps a Fixed widget at its sizeHint() height, measured at the wide width, and a narrow
        // window would cut off the lines its texts wrap onto (#185).
        setSizePolicy(QSizePolicy::Preferred, QSizePolicy::Preferred);
        setTone(Tone::Normal);
    }

    void Card::setTone(Tone tone) {
        m_tone = tone;
        static const char *const names[] = {"", "warning", "error", "info"};
        setProperty("crownTone", QString::fromLatin1(names[static_cast<int>(tone)]));
        // The style sheet matches the property only after a repolish of the card and its children.
        for (auto *w : findChildren<QWidget *>()) {
            w->style()->unpolish(w);
            w->style()->polish(w);
        }
        applyToneColors();
        update();
    }

    void Card::applyToneColors() {
        if (m_avatarIcon == nullptr) return;
        const auto &c = Colors();
        m_avatarIcon->setColor(m_tone == Tone::Warning ? c.warningContainer : m_emphasized ? c.onPrimary : c.primary);
        m_avatar->update();
    }

    void Card::setEmphasized(bool emphasized) {
        m_emphasized = emphasized;
        applyToneColors();
        update();
    }

    void Card::setRadius(qreal radius) {
        m_radius = radius;
        update();
    }

    QWidget *Card::ensureAvatar() {
        if (m_avatar != nullptr) return m_avatar;
        m_avatar = new CrownCardAvatar(this, this);
        auto *inner = new QHBoxLayout(m_avatar);
        inner->setContentsMargins(0, 0, 0, 0);
        m_avatarIcon = new LineIcon(QString(), 20, m_avatar);
        inner->addWidget(m_avatarIcon, 0, Qt::AlignCenter);
        connect(SimpleTheme::instance(), &SimpleTheme::changed, this, &Card::applyToneColors);
        return m_avatar;
    }

    void Card::setContent(const QString &icon, const QString &label, const QString &title, const QString &subtitle, bool chevron) {
        if (m_title == nullptr) {
            m_layout->addWidget(ensureAvatar(), 0, Qt::AlignVCenter);
            auto *texts = new QVBoxLayout;
            texts->setSpacing(1);
            m_label = MakeText({}, TextRole::Label, this);
            m_title = MakeText({}, TextRole::Title, this);
            m_subtitle = MakeText({}, TextRole::Sub, this);
            texts->addStretch(1);
            texts->addWidget(m_label);
            texts->addWidget(m_title);
            texts->addStretch(1);
            m_details = new QBoxLayout(QBoxLayout::TopToBottom);
            m_details->addLayout(texts);
            m_details->addWidget(m_subtitle);
            m_layout->addLayout(m_details, 1);
            m_chevron = new LineIcon(QStringLiteral("chevR"), 18, this);
            m_layout->addWidget(m_chevron, 0, Qt::AlignVCenter);
        }
        m_avatar->setVisible(!icon.isEmpty());
        m_avatarIcon->setIconName(icon);
        m_label->setText(BreakableText(label, 10));
        m_label->setVisible(!label.isEmpty());
        m_title->setText(BreakableText(title, 10));
        m_title->setVisible(!title.isEmpty());
        m_subtitle->setText(BreakableText(subtitle, 10));
        m_subtitle->setVisible(!subtitle.isEmpty());
        m_chevron->setVisible(chevron);
        arrangeContent();
        setAccessibleDescription(subtitle);
        setAccessibleName(label.isEmpty() ? title : label + QStringLiteral(": ") + title);
        applyToneColors();
    }

    void Card::resizeEvent(QResizeEvent *event) {
        Pressable::resizeEvent(event);
        arrangeContent();
    }

    void Card::arrangeContent() {
        if (!m_details) return;
        const bool parameter = !m_label->isHidden();
        const bool wide = parameter && width() >= 460;
        const bool narrow = width() < 360;
        m_layout->setContentsMargins(narrow ? 10 : 16, 10, narrow ? 8 : 14, 10);
        m_layout->setSpacing(narrow ? 8 : 14);
        m_details->setDirection(wide ? QBoxLayout::LeftToRight : QBoxLayout::TopToBottom);
        m_details->setSpacing(wide ? 14 : 2);
        m_details->setStretch(0, wide ? 5 : 0);
        m_details->setStretch(1, wide ? 4 : 0);
        m_subtitle->setAlignment(Qt::AlignVCenter | (wide ? Qt::AlignRight : Qt::AlignLeft));
        setMinimumHeight(parameter ? 76 : 66);
    }

    void Card::paintEvent(QPaintEvent *) {
        const auto &c = Colors();
        QColor bg, fg;
        switch (m_tone) {
            case Tone::Normal: bg = c.containerLow; fg = c.onSurface; break;
            case Tone::Warning: bg = c.warningContainer; fg = c.onWarningContainer; break;
            case Tone::Error: bg = c.errorContainer; fg = c.onErrorContainer; break;
            case Tone::Info: bg = c.secondaryContainer; fg = c.onSecondaryContainer; break;
        }
        const bool interactive = isClickable() && isEnabled();
        if (m_tone == Tone::Normal && interactive && (isHovered() || isPressed())) bg = c.containerHigh;
        else if (interactive && (isHovered() || isPressed())) bg = crownCardLayer(bg, fg, 0.08);
        QPainter p(this);
        p.setRenderHint(QPainter::Antialiasing);
        p.setPen(m_tone == Tone::Normal ? QPen(m_emphasized ? c.primary : c.outlineVariant, 1) : QPen(Qt::NoPen));
        p.setBrush(bg);
        p.drawRoundedRect(QRectF(rect()).adjusted(0.5, 0.5, -0.5, -0.5), m_radius, m_radius);
        paintFocusRing(p, rect(), m_radius);
    }

}
