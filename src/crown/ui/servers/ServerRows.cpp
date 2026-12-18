#include "src/crown/ui/servers/ServerRows.h"

#include <algorithm>
#include <cmath>

#include <QEvent>
#include <QHBoxLayout>
#include <QLabel>
#include <QPainter>
#include <QPainterPath>
#include <QStyle>
#include <QTextDocument>
#include <QVBoxLayout>

#include "src/crown/ui/theme/SimpleTheme.h"
#include "src/crown/ui/widgets/Buttons.h"
#include "src/crown/ui/widgets/Card.h"
#include "src/crown/ui/widgets/Icons.h"

namespace {

    constexpr qreal crownServerRowRadius = 16;
    // Below this window width the rows are tighter, as the mockup's @media(max-width:560px): the radio stays in view at
    // the window's minimum width.
    constexpr int crownServerRowCompactWidth = 560;

    QPainterPath crownServerRowShape(const QRectF &r, bool top, bool bottom) {
        const qreal t = top ? crownServerRowRadius : 0, b = bottom ? crownServerRowRadius : 0;
        QPainterPath path;
        path.moveTo(r.left() + t, r.top());
        path.lineTo(r.right() - t, r.top());
        if (t > 0) path.arcTo(QRectF(r.right() - 2 * t, r.top(), 2 * t, 2 * t), 90, -90);
        path.lineTo(r.right(), r.bottom() - b);
        if (b > 0) path.arcTo(QRectF(r.right() - 2 * b, r.bottom() - 2 * b, 2 * b, 2 * b), 0, -90);
        path.lineTo(r.left() + b, r.bottom());
        if (b > 0) path.arcTo(QRectF(r.left(), r.bottom() - 2 * b, 2 * b, 2 * b), 270, -90);
        path.lineTo(r.left(), r.top() + t);
        if (t > 0) path.arcTo(QRectF(r.left(), r.top(), 2 * t, 2 * t), 180, -90);
        path.closeSubpath();
        return path;
    }

    QColor crownServerRowMix(const QColor &base, const QColor &over, qreal amount) {
        return QColor::fromRgbF(base.redF() + (over.redF() - base.redF()) * amount, base.greenF() + (over.greenF() - base.greenF()) * amount,
                                base.blueF() + (over.blueF() - base.blueF()) * amount);
    }

    void crownServerRowRepolish(QWidget *root) {
        for (auto *w : root->findChildren<QWidget *>()) {
            w->style()->unpolish(w);
            w->style()->polish(w);
        }
    }

}

namespace Crown::Ui {

    ServerBadge::ServerBadge(QWidget *parent) : QWidget(parent) {
        setFixedSize(36, 36);
        setAttribute(Qt::WA_TransparentForMouseEvents);
        connect(SimpleTheme::instance(), &SimpleTheme::changed, this, [this] {
            m_flagImage = {};
            update();
        });
    }

    void ServerBadge::setFlag(const QString &flag) {
        if (flag != m_flag) m_flagImage = {};
        m_flag = flag;
        m_icon.clear();
        m_primary = false;
        update();
    }

    void ServerBadge::setIcon(const QString &icon, bool primary) {
        m_icon = icon;
        m_flag.clear();
        m_primary = primary;
        update();
    }

    void ServerBadge::setCompact(bool compact) {
        if (compact == m_compact) return;
        m_compact = compact;
        setFixedSize(compact ? 30 : 36, compact ? 30 : 36);
        m_flagImage = {};
        update();
    }

    void ServerBadge::paintEvent(QPaintEvent *) {
        const auto &c = Colors();
        QPainter p(this);
        p.setRenderHint(QPainter::Antialiasing);
        p.setPen(Qt::NoPen);
        p.setBrush(m_primary ? c.primary : c.containerHighest);
        p.drawEllipse(QRectF(rect()));
        if (!m_icon.isEmpty()) {
            const QRectF box((width() - 18) / 2.0, (height() - 18) / 2.0, 18, 18);
            Icons::Paint(p, box, m_icon, m_primary ? c.onPrimary : c.onSurfaceVariant);
        } else if (!m_flag.isEmpty()) {
            paintFlag(p);
        }
    }

    void ServerBadge::paintFlag(QPainter &p) {
        const qreal dpr = devicePixelRatioF();
        if (m_flagImage.isNull() || m_flagImageDpr != dpr) {
            // A canvas twice the badge, so a glyph that the font pushes off its box is never cut.
            const QSizeF canvas(width() * 2.0, height() * 2.0);
            QImage image((canvas * dpr).toSize(), QImage::Format_ARGB32_Premultiplied);
            image.setDevicePixelRatio(dpr);
            image.fill(Qt::transparent);
            {
                QPainter ip(&image);
                QFont font = this->font();
                font.setPixelSize(m_compact ? 16 : 19);
                ip.setFont(font);
                ip.setPen(Colors().onSurface);
                ip.drawText(QRectF(QPointF(0, 0), canvas), Qt::AlignCenter, m_flag);
            }
            int left = image.width(), top = image.height(), right = -1, bottom = -1;
            for (int y = 0; y < image.height(); ++y) {
                const auto *line = reinterpret_cast<const QRgb *>(image.constScanLine(y));
                for (int x = 0; x < image.width(); ++x) {
                    if (qAlpha(line[x]) == 0) continue;
                    left = std::min(left, x);
                    right = std::max(right, x);
                    top = std::min(top, y);
                    bottom = std::max(bottom, y);
                }
            }
            if (right < 0) return;
            m_flagImage = image.copy(left, top, right - left + 1, bottom - top + 1);
            m_flagImage.setDevicePixelRatio(dpr);
            m_flagImageDpr = dpr;
        }
        // On whole device pixels, so the glyph stays as sharp as it was drawn.
        const qreal x = std::round((width() * dpr - m_flagImage.width()) / 2.0) / dpr;
        const qreal y = std::round((height() * dpr - m_flagImage.height()) / 2.0) / dpr;
        p.drawImage(QPointF(x, y), m_flagImage);
    }

    ServerRadio::ServerRadio(QWidget *parent) : QWidget(parent) {
        // As wide as an icon button, as low as the ring: a child row keeps its height.
        setFixedSize(40, 24);
        setAttribute(Qt::WA_TransparentForMouseEvents);
        connect(SimpleTheme::instance(), &SimpleTheme::changed, this, qOverload<>(&QWidget::update));
    }

    void ServerRadio::setChecked(bool checked) {
        if (checked == m_checked) return;
        m_checked = checked;
        update();
    }

    void ServerRadio::setShown(bool shown) {
        if (shown == m_shown) return;
        m_shown = shown;
        update();
    }

    void ServerRadio::paintEvent(QPaintEvent *) {
        if (!m_shown) return;
        const auto &c = Colors();
        QPainter p(this);
        p.setRenderHint(QPainter::Antialiasing);
        const QPointF centre(width() / 2.0, height() / 2.0);
        p.setBrush(Qt::NoBrush);
        p.setPen(QPen(m_checked ? c.primary : c.outline, 2));
        p.drawEllipse(centre, 9, 9);
        if (!m_checked) return;
        p.setPen(Qt::NoPen);
        p.setBrush(c.primary);
        p.drawEllipse(centre, 5, 5);
    }

    ServerRow::ServerRow(QWidget *parent) : Pressable(parent), m_layout(new QHBoxLayout(this)), m_trailing(new QHBoxLayout) {
        setMinimumHeight(56);
        setSizePolicy(QSizePolicy::Preferred, QSizePolicy::Fixed);

        m_badge = new ServerBadge(this);
        m_layout->addWidget(m_badge, 0, Qt::AlignVCenter);

        auto *texts = new QVBoxLayout;
        texts->setSpacing(1);
        // One line each, cut with «…» (ChoiceRow's maxLines = 1); as narrow as need be (the mockup's .rt{min-width:0}), so
        // the ping and the radio stay in view in a narrow window.
        m_title = new ElidedLabel(this);
        m_title->setProperty("crownText", QStringLiteral("title"));
        m_title->setToolTipOnlyWhenCut(true);
        m_subtitle = new ElidedLabel(this);
        m_subtitle->setToolTipOnlyWhenCut(true);
        m_subtitle->hide();
        texts->addWidget(m_title);
        texts->addWidget(m_subtitle);
        m_layout->addLayout(texts, 1);

        m_ping = new QLabel(this);
        m_ping->setTextFormat(Qt::PlainText);
        m_ping->setAlignment(Qt::AlignRight | Qt::AlignVCenter);
        m_pingWidth = QFontMetrics(m_ping->font()).horizontalAdvance(QStringLiteral("0000 ms")) + 4;
        m_layout->addWidget(m_ping, 0, Qt::AlignVCenter);

        m_trailing->setContentsMargins(0, 0, 0, 0);
        m_trailing->setSpacing(0);
        m_radio = new ServerRadio(this);
        m_trailing->addWidget(m_radio, 0, Qt::AlignVCenter);
        m_layout->addLayout(m_trailing);

        applyMetrics();
        applyPingStyle();
        connect(SimpleTheme::instance(), &SimpleTheme::changed, this, [this] {
            applyPingStyle();
            setSelected(m_selected);
            update();
        });
    }

    void ServerRow::setTexts(const QString &title, const QString &subtitle) {
        m_title->setFullText(title);
        m_subtitle->setFullText(subtitle);
        m_subtitle->setVisible(!subtitle.isEmpty());
        setAccessibleName(subtitle.isEmpty() ? title : title + QStringLiteral(", ") + subtitle);
    }

    void ServerRow::setSelected(bool selected) {
        const bool changed = selected != m_selected;
        m_selected = selected;
        m_radio->setChecked(selected);
        if (changed) {
            setProperty("crownTone", selected ? QStringLiteral("selected") : QString());
            crownServerRowRepolish(this);
            applyPingStyle();
            updateDescription();
        }
        update();
    }

    void ServerRow::setSelectable(bool selectable) {
        m_radio->setShown(selectable);
    }

    void ServerRow::updateDescription() {
        QStringList parts;
        if (m_selected) parts << tr("Chosen");
        if (!m_ping->text().isEmpty() && m_pingValue.kind != Ping::Kind::Testing) parts << m_ping->text();
        setAccessibleDescription(parts.join(QStringLiteral(", ")));
    }

    void ServerRow::setChild(bool child) {
        m_child = child;
        m_badge->setVisible(!child);
        applyMetrics();
        setMinimumHeight(child ? 46 : 56);
        m_title->setProperty("crownText", child ? QStringLiteral("body") : QStringLiteral("title"));
        crownServerRowRepolish(this);
        update();
    }

    void ServerRow::applyMetrics() {
        const int left = m_child ? (m_compact ? 16 : 62) : (m_compact ? 10 : 14);
        m_layout->setContentsMargins(left, 8, 6, 8);
        m_layout->setSpacing(m_compact ? 8 : 12);
        m_ping->setMinimumWidth(m_compact ? 0 : m_pingWidth);
        m_badge->setCompact(m_compact);
    }

    void ServerRow::updateCompact() {
        // The window's width, not the row's own: the row's width follows from these metrics.
        const QWidget *top = window();
        const bool compact = top != nullptr && top->width() < crownServerRowCompactWidth;
        if (compact == m_compact) return;
        m_compact = compact;
        applyMetrics();
    }

    void ServerRow::resizeEvent(QResizeEvent *event) {
        Pressable::resizeEvent(event);
        updateCompact();
    }

    void ServerRow::showEvent(QShowEvent *event) {
        Pressable::showEvent(event);
        updateCompact();
    }

    void ServerRow::setPing(const Ping &ping) {
        m_pingValue = ping;
        switch (ping.kind) {
            case Ping::Kind::None: m_ping->clear(); break;
            case Ping::Kind::Testing: m_ping->setText(QStringLiteral("…")); break;
            case Ping::Kind::Ms: m_ping->setText(tr("%1 ms").arg(ping.ms)); break;
            case Ping::Kind::NoAnswer: m_ping->setText(tr("No answer")); break;
            case Ping::Kind::ConnectOnly: m_ping->setText(tr("Connects")); break;
        }
        applyPingStyle();
        updateDescription();
    }

    void ServerRow::applyPingStyle() {
        const auto &c = Colors();
        QColor color = m_selected ? c.onSecondaryContainer : c.onSurfaceVariant;
        bool bold = false;
        if (m_pingValue.kind == Ping::Kind::Ms) {
            // The mockup's .ping.g / .ping.m.
            color = m_pingValue.ms < 100 ? c.good : c.warning;
            bold = true;
        } else if (m_pingValue.kind == Ping::Kind::ConnectOnly) {
            color = c.good;
            bold = true;
        }
        // Its own sheet outranks the window's label rules.
        m_ping->setStyleSheet(QStringLiteral("QLabel { color: %1; font-size: 13px; font-weight: %2; }").arg(color.name(), bold ? "600" : "400"));
    }

    IconButton *ServerRow::addTrailingButton(const QString &icon, const QString &accessibleText) {
        auto *button = new IconButton(icon, accessibleText, IconButton::Style::Standard, this);
        m_trailing->insertWidget(m_trailing->indexOf(m_radio), button, 0, Qt::AlignVCenter);
        return button;
    }

    void ServerRow::addTrailingSpace() {
        // A widget, not addSpacing(): a spacer gets no layout spacing before it, and the ping would stand off the buttons'.
        auto *space = new QWidget(this);
        space->setFixedSize(40, 1);
        space->setAttribute(Qt::WA_TransparentForMouseEvents);
        m_trailing->insertWidget(m_trailing->indexOf(m_radio), space, 0, Qt::AlignVCenter);
    }

    void ServerRow::setRoundedCorners(bool top, bool bottom) {
        if (top == m_roundTop && bottom == m_roundBottom) return;
        m_roundTop = top;
        m_roundBottom = bottom;
        update();
    }

    void ServerRow::paintEvent(QPaintEvent *) {
        const auto &c = Colors();
        QColor bg = m_selected ? c.secondaryContainer : (m_child ? c.containerLowest : c.containerLow);
        const bool hot = isClickable() && isEnabled() && (isHovered() || isPressed());
        if (hot) bg = crownServerRowMix(bg, m_selected ? c.onSecondaryContainer : c.onSurface, isPressed() ? 0.10 : 0.05);
        QPainter p(this);
        p.setRenderHint(QPainter::Antialiasing);
        p.setPen(Qt::NoPen);
        p.setBrush(bg);
        p.drawPath(crownServerRowShape(QRectF(rect()), m_roundTop, m_roundBottom));
        if (isKeyboardFocused()) {
            p.setPen(QPen(c.primary, 2));
            p.setBrush(Qt::NoBrush);
            p.drawPath(crownServerRowShape(QRectF(rect()).adjusted(1, 1, -1, -1), m_roundTop, m_roundBottom));
        }
    }

    ServerListGroup::ServerListGroup(QWidget *parent) : QWidget(parent), m_layout(new QVBoxLayout(this)) {
        m_layout->setContentsMargins(0, 0, 0, 0);
        m_layout->setSpacing(2);
    }

    void ServerListGroup::addRow(ServerRow *row) {
        insertAfter(row, nullptr);
    }

    void ServerListGroup::insertAfter(ServerRow *row, QWidget *after) {
        const int at = after != nullptr ? m_layout->indexOf(after) : -1;
        m_layout->insertWidget(at >= 0 ? at + 1 : -1, row);
        row->installEventFilter(this);
        updateCorners();
    }

    bool ServerListGroup::eventFilter(QObject *watched, QEvent *event) {
        if (event->type() == QEvent::ShowToParent || event->type() == QEvent::HideToParent) updateCorners();
        return QWidget::eventFilter(watched, event);
    }

    void ServerListGroup::updateCorners() {
        QList<ServerRow *> rows;
        for (int i = 0; i < m_layout->count(); ++i) {
            auto *w = m_layout->itemAt(i)->widget();
            if (w == nullptr || w->isHidden()) continue;
            if (auto *row = qobject_cast<ServerRow *>(w)) rows << row;
        }
        for (int i = 0; i < rows.size(); ++i) rows[i]->setRoundedCorners(i == 0, i == rows.size() - 1);
    }

    ServerSectionHeader::ServerSectionHeader(const QString &title, const QString &note, QWidget *parent) : QWidget(parent) {
        auto *layout = new QHBoxLayout(this);
        layout->setContentsMargins(4, 12, 4, 0);
        layout->setSpacing(12);
        layout->addWidget(MakeText(title, TextRole::Section, this), 0, Qt::AlignBottom);
        layout->addStretch(1);
        m_note = MakeText({}, TextRole::Sub, this);
        m_note->setWordWrap(false);
        layout->addWidget(m_note, 0, Qt::AlignBottom);
        setNote(note);
    }

    void ServerSectionHeader::setNote(const QString &note) {
        m_note->setText(note);
        m_note->setVisible(!note.isEmpty());
    }

    ElidedLabel::ElidedLabel(QWidget *parent) : QLabel(parent) {
        setTextFormat(Qt::PlainText);
        setWordWrap(false);
        setSizePolicy(QSizePolicy::Ignored, QSizePolicy::Preferred);
        setProperty("crownText", QStringLiteral("sub"));
    }

    void ElidedLabel::setFullText(const QString &text) {
        m_full = text;
        setAccessibleName(text);
        elide();
    }

    void ElidedLabel::setToolTipOnlyWhenCut(bool onlyWhenCut) {
        m_tipOnlyWhenCut = onlyWhenCut;
        elide();
    }

    QSize ElidedLabel::minimumSizeHint() const {
        return {0, QLabel::minimumSizeHint().height()};
    }

    void ElidedLabel::resizeEvent(QResizeEvent *event) {
        QLabel::resizeEvent(event);
        elide();
    }

    void ElidedLabel::changeEvent(QEvent *event) {
        QLabel::changeEvent(event);
        if (event->type() == QEvent::FontChange) elide();
    }

    void ElidedLabel::elide() {
        const QString shown = fontMetrics().elidedText(m_full, Qt::ElideRight, std::max(0, contentsRect().width()));
        if (shown != text()) setText(shown);
        // As plain text: a tool tip that looks like HTML is shown as rich text, and the provider writes this one.
        const bool tip = !m_full.isEmpty() && (!m_tipOnlyWhenCut || shown != m_full);
        const QString toolTip = tip ? Qt::convertFromPlainText(m_full, Qt::WhiteSpaceNormal) : QString();
        if (toolTip != this->toolTip()) setToolTip(toolTip);
    }

    SubscriptionMeter::SubscriptionMeter(QWidget *parent) : QWidget(parent) {
        setFixedHeight(6);
        setSizePolicy(QSizePolicy::Expanding, QSizePolicy::Fixed);
        connect(SimpleTheme::instance(), &SimpleTheme::changed, this, qOverload<>(&QWidget::update));
    }

    void SubscriptionMeter::setShare(double share) {
        m_share = std::clamp(share, 0.0, 1.0);
        update();
    }

    void SubscriptionMeter::paintEvent(QPaintEvent *) {
        const auto &c = Colors();
        QPainter p(this);
        p.setRenderHint(QPainter::Antialiasing);
        p.setPen(Qt::NoPen);
        const QRectF track(rect());
        p.setBrush(c.containerHighest);
        p.drawRoundedRect(track, 3, 3);
        if (m_share <= 0) return;
        p.setBrush(c.primary);
        p.drawRoundedRect(QRectF(track.left(), track.top(), std::max(track.height(), track.width() * m_share), track.height()), 3, 3);
    }

    SubscriptionCard::SubscriptionCard(const QString &name, const QString &counts, QWidget *parent) : QWidget(parent) {
        auto *column = new QVBoxLayout(this);
        m_column = column;
        column->setContentsMargins(16, 14, 10, 14);
        column->setSpacing(8);
        auto *top = new QHBoxLayout;
        top->setContentsMargins(0, 0, 0, 0);
        top->setSpacing(4);
        auto *texts = new QVBoxLayout;
        texts->setSpacing(1);
        auto *title = MakeText(BreakableText(name, 10), TextRole::Title, this);
        title->setTextFormat(Qt::PlainText);
        texts->addWidget(title);
        texts->addWidget(MakeText(counts, TextRole::Sub, this));
        top->addLayout(texts, 1);
        m_refresh = new IconButton(QStringLiteral("refresh"), tr("Update the subscription"), IconButton::Style::Standard, this);
        m_more = new IconButton(QStringLiteral("more"), tr("Manage the subscription"), IconButton::Style::Standard, this);
        m_more->setAccessibleName(tr("Manage subscription: %1").arg(name));
        top->addWidget(m_refresh, 0, Qt::AlignVCenter);
        top->addWidget(m_more, 0, Qt::AlignVCenter);
        column->addLayout(top);

        // The meter keeps clear of the buttons' column on the right, as in the mockup.
        m_meter = new SubscriptionMeter(this);
        m_meter->hide();
        auto *meterRow = new QHBoxLayout;
        meterRow->setContentsMargins(0, 0, 6, 0);
        meterRow->addWidget(m_meter);
        column->addLayout(meterRow);
        m_line = MakeText({}, TextRole::Sub, this);
        m_line->setTextFormat(Qt::PlainText);
        m_line->setWordWrap(true);
        m_line->hide();
        column->addWidget(m_line);

        m_announceRow = new Pressable(this);
        m_announceRow->setFocusPolicy(Qt::NoFocus);
        connect(m_announceRow, &Pressable::clicked, this, &SubscriptionCard::announceClicked);
        auto *announceLayout = new QHBoxLayout(m_announceRow);
        announceLayout->setContentsMargins(0, 0, 6, 0);
        announceLayout->setSpacing(8);
        announceLayout->addWidget(new LineIcon(QStringLiteral("info"), 16, m_announceRow), 0, Qt::AlignVCenter);
        m_announce = new ElidedLabel(m_announceRow);
        announceLayout->addWidget(m_announce, 1);
        m_announceRow->hide();
        column->addWidget(m_announceRow);

        setAccessibleName(tr("Your subscription %1").arg(name));
        connect(SimpleTheme::instance(), &SimpleTheme::changed, this, &SubscriptionCard::applyAccent);
    }

    void SubscriptionCard::setAccent(Accent accent) {
        if (accent == m_accent) return;
        m_accent = accent;
        applyAccent();
    }

    void SubscriptionCard::applyAccent() {
        const auto &c = Colors();
        // The amber readable on the surface (Crown for Android's warningColor); the red one stays in its part below.
        if (m_accent == Accent::Warning) m_line->setStyleSheet(QStringLiteral("color: %1;").arg(c.warning.name()));
        else m_line->setStyleSheet({});
        update();
    }

    void SubscriptionCard::setNoticePart(QWidget *part) {
        if (m_noticePart != nullptr) {
            // Deleted later: a click on one of its buttons may be what replaced it.
            m_noticePart->hide();
            m_noticePart->deleteLater();
        }
        m_noticePart = part;
        if (part != nullptr) {
            part->setParent(this);
            m_column->addWidget(part);
            part->show();
        }
    }

    void SubscriptionCard::setDetails(const Details &details) {
        m_meter->setVisible(details.leftShare >= 0);
        if (details.leftShare >= 0) {
            m_meter->setShare(details.leftShare);
            m_meter->setAccessibleName(details.line);
        }
        m_line->setText(details.line);
        m_line->setVisible(!details.line.isEmpty());
        m_announce->setFullText(details.announce);
        m_announceRow->setVisible(!details.announce.isEmpty());
        QStringList description;
        if (!details.line.isEmpty()) description << details.line;
        if (!details.announce.isEmpty()) description << details.announce;
        setAccessibleDescription(description.join(QStringLiteral(". ")));
    }

    void SubscriptionCard::paintEvent(QPaintEvent *) {
        QPainter p(this);
        p.setRenderHint(QPainter::Antialiasing);
        const auto &c = Colors();
        if (m_accent == Accent::None) {
            p.setPen(Qt::NoPen);
            p.setBrush(c.container);
            p.drawRoundedRect(QRectF(rect()), 16, 16);
            return;
        }
        p.setPen(QPen(m_accent == Accent::Error ? c.error : c.warning, 2));
        p.setBrush(c.container);
        p.drawRoundedRect(QRectF(rect()).adjusted(1, 1, -1, -1), 15, 15);
    }

}
