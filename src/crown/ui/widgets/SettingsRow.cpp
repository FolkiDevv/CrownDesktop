#include "src/crown/ui/widgets/SettingsRow.h"

#include <QEvent>
#include <QGridLayout>
#include <QHBoxLayout>
#include <QLabel>
#include <QPainter>
#include <QPainterPath>
#include <QStyle>
#include <QVBoxLayout>

#include "src/crown/ui/theme/SimpleTheme.h"
#include "src/crown/ui/widgets/Card.h"
#include "src/crown/ui/widgets/Switch.h"

namespace {

    constexpr qreal crownRowRadius = 9;
    // Below this width for the texts, a wide trailing control moves under them.
    constexpr int crownRowMinTextWidth = 220;

    QPainterPath crownRowShape(const QRectF &r, bool top, bool bottom) {
        const qreal t = top ? crownRowRadius : 0, b = bottom ? crownRowRadius : 0;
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

}

namespace Crown::Ui {

    SettingsRow::SettingsRow(const QString &title, const QString &subtitle, QWidget *parent)
        : Pressable(parent), m_grid(new QGridLayout(this)) {
        m_grid->setContentsMargins(16, 9, 14, 9);
        m_grid->setHorizontalSpacing(14);
        m_grid->setVerticalSpacing(10);
        setMinimumHeight(48);
        // Not Fixed: the height follows the wrapped texts and controls of a narrow window (as Card).
        setSizePolicy(QSizePolicy::Preferred, QSizePolicy::Preferred);

        m_head = new QHBoxLayout;
        m_head->setSpacing(12);
        auto *texts = new QVBoxLayout;
        texts->setSpacing(1);
        m_title = MakeText(title, TextRole::Title, this);
        m_subtitle = MakeText(subtitle, TextRole::Sub, this);
        m_subtitle->setVisible(!subtitle.isEmpty());
        // A row of a subtitle alone («Пока пусто» in «Маршрутизация»).
        m_title->setVisible(!title.isEmpty());
        // The stretches centre the texts next to a taller control. Not an AlignVCenter of the layout: Qt never gives an
        // aligned layout more than its sizeHint() height, so the lines wrapped in a narrow window would be cut off.
        texts->addStretch(1);
        texts->addWidget(m_title);
        texts->addWidget(m_subtitle);
        texts->addStretch(1);
        m_head->addLayout(texts, 1);
        m_grid->addLayout(m_head, 0, 0);
        m_grid->setColumnStretch(0, 1);

        m_value = MakeText({}, TextRole::Sub, this);
        m_value->setWordWrap(false);
        m_value->hide();
        m_grid->addWidget(m_value, 0, 1, Qt::AlignVCenter);

        m_chevron = new LineIcon(QStringLiteral("chevR"), 20, this);
        m_chevron->hide();
        m_grid->addWidget(m_chevron, 0, 3, Qt::AlignVCenter);

        setAccessibleName(title);
        updateClickable();
    }

    void SettingsRow::setTitle(const QString &title) {
        m_title->setText(title);
        m_title->setVisible(!title.isEmpty());
        setAccessibleName(title);
    }

    void SettingsRow::setSubtitle(const QString &subtitle) {
        m_subtitle->setText(subtitle);
        m_subtitle->setVisible(!subtitle.isEmpty());
    }

    void SettingsRow::setSubtitleRole(TextRole role) {
        auto *made = MakeText({}, role);
        m_subtitle->setProperty("crownText", made->property("crownText"));
        delete made;
        m_subtitle->style()->unpolish(m_subtitle);
        m_subtitle->style()->polish(m_subtitle);
    }

    void SettingsRow::setLeading(QWidget *widget) {
        if (m_leading != nullptr) {
            m_head->removeWidget(m_leading);
            m_leading->deleteLater();
        }
        m_leading = widget;
        if (widget != nullptr) {
            widget->setParent(this);
            m_head->insertWidget(0, widget, 0, Qt::AlignVCenter);
            widget->show();
        }
    }

    void SettingsRow::setNested(bool nested) {
        m_nested = nested;
        m_grid->setContentsMargins(nested ? 32 : 16, 8, 14, 8);
        setMinimumHeight(48);
        update();
    }

    void SettingsRow::addBelow(QWidget *widget) {
        m_grid->addWidget(widget, 2, 0, 1, 4);
    }

    void SettingsRow::setValue(const QString &value) {
        m_value->setText(value);
        m_value->setVisible(!value.isEmpty());
    }

    void SettingsRow::setChevron(bool chevron) {
        m_chevron->setVisible(chevron);
        updateClickable();
    }

    void SettingsRow::setTrailing(QWidget *widget) {
        if (m_trailing != nullptr) {
            m_grid->removeWidget(m_trailing);
            m_trailing->deleteLater();
        }
        m_trailing = widget;
        m_switch = qobject_cast<Switch *>(widget);
        if (widget != nullptr) {
            widget->setParent(this);
            m_trailingBelow = false;
            m_grid->addWidget(widget, 0, 2, Qt::AlignVCenter | Qt::AlignRight);
            widget->show();
            placeTrailing();
        }
        updateClickable();
    }

    Switch *SettingsRow::addSwitch(bool checked) {
        auto *sw = new Switch(this);
        sw->setChecked(checked);
        sw->setAccessibleName(m_title->text());
        // The row takes the clicks and the keyboard focus; the switch only shows the state.
        sw->setFocusPolicy(Qt::NoFocus);
        sw->setAttribute(Qt::WA_TransparentForMouseEvents);
        setTrailing(sw);
        return sw;
    }

    void SettingsRow::updateClickable() {
        setClickable(m_chevron->isVisibleTo(this) || m_switch != nullptr);
    }

    void SettingsRow::activate() {
        if (m_switch != nullptr) m_switch->toggle();
        Pressable::activate();
    }

    void SettingsRow::setRoundedCorners(bool top, bool bottom) {
        if (top == m_roundTop && bottom == m_roundBottom) return;
        m_roundTop = top;
        m_roundBottom = bottom;
        update();
    }

    void SettingsRow::placeTrailing() {
        if (m_trailing == nullptr || m_switch != nullptr) return;
        const int needed = crownRowMinTextWidth + m_trailing->sizeHint().width() + m_grid->horizontalSpacing() + 30;
        const bool below = width() < needed;
        if (below == m_trailingBelow) return;
        m_trailingBelow = below;
        m_grid->removeWidget(m_trailing);
        if (below) m_grid->addWidget(m_trailing, 1, 0, 1, 4, Qt::AlignRight);
        else m_grid->addWidget(m_trailing, 0, 2, Qt::AlignVCenter | Qt::AlignRight);
    }

    bool SettingsRow::event(QEvent *event) {
        const bool handled = Pressable::event(event);
        if (event->type() == QEvent::LayoutRequest) placeTrailing();
        return handled;
    }

    void SettingsRow::resizeEvent(QResizeEvent *event) {
        Pressable::resizeEvent(event);
        placeTrailing();
    }

    void SettingsRow::paintEvent(QPaintEvent *) {
        const auto &c = Colors();
        QPainter p(this);
        p.setRenderHint(QPainter::Antialiasing);
        p.setPen(QPen(c.outlineVariant, 1));
        const bool hot = isClickable() && isEnabled() && (isHovered() || isPressed());
        p.setBrush(hot ? c.container : m_nested ? c.containerLowest : c.containerLow);
        const auto shape = crownRowShape(QRectF(rect()).adjusted(0.5, 0.5, -0.5, -0.5), m_roundTop, m_roundBottom);
        p.drawPath(shape);
        if (isKeyboardFocused()) {
            // Follows the row's own corners, which a plain rectangle would cut off.
            p.setPen(QPen(c.primary, 2));
            p.setBrush(Qt::NoBrush);
            p.drawPath(crownRowShape(QRectF(rect()).adjusted(1, 1, -1, -1), m_roundTop, m_roundBottom));
        }
    }

    SettingsGroup::SettingsGroup(QWidget *parent) : QWidget(parent), m_layout(new QVBoxLayout(this)) {
        m_layout->setContentsMargins(0, 0, 0, 0);
        m_layout->setSpacing(0);
    }

    void SettingsGroup::addRow(QWidget *row) {
        insertRow(row, nullptr);
    }

    void SettingsGroup::insertRow(QWidget *row, QWidget *before) {
        const int index = before != nullptr ? m_layout->indexOf(before) : -1;
        m_layout->insertWidget(index, row);
        row->installEventFilter(this);
        updateCorners();
    }

    bool SettingsGroup::eventFilter(QObject *watched, QEvent *event) {
        if (event->type() == QEvent::ShowToParent || event->type() == QEvent::HideToParent) updateCorners();
        return QWidget::eventFilter(watched, event);
    }

    void SettingsGroup::updateCorners() {
        QVector<SettingsRow *> rows;
        for (int i = 0; i < m_layout->count(); i++) {
            auto *w = m_layout->itemAt(i)->widget();
            if (w != nullptr && !w->isHidden()) {
                if (auto *row = qobject_cast<SettingsRow *>(w)) rows << row;
            }
        }
        for (int i = 0; i < rows.size(); i++) rows[i]->setRoundedCorners(i == 0, i == rows.size() - 1);
    }

    SettingsSection::SettingsSection(const QString &title, QWidget *parent) : QWidget(parent), m_group(new SettingsGroup(this)) {
        auto *layout = new QVBoxLayout(this);
        layout->setContentsMargins(0, 0, 0, 0);
        layout->setSpacing(8);
        auto *header = MakeText(title, TextRole::Section, this);
        header->setContentsMargins(0, 12, 0, 0);
        layout->addWidget(header);
        layout->addWidget(m_group);
    }

    void SettingsSection::addRow(QWidget *row) const {
        m_group->addRow(row);
    }

    void SettingsSection::insertRow(QWidget *row, QWidget *before) const {
        m_group->insertRow(row, before);
    }

}
