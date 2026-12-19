#include "src/crown/ui/home/ConnectPanel.h"

#include <QLabel>
#include <QResizeEvent>
#include <QPainter>
#include <QTimer>
#include <QVBoxLayout>
#include <QVariantAnimation>

#include "include/database/entities/Profile.h"
#include "src/crown/connection/ConnectionModel.h"
#include "src/crown/servers/ServerChoice.h"
#include "src/crown/ui/NavRail.h"
#include "src/crown/ui/SimpleWindow.h"
#include "src/crown/ui/theme/SimpleTheme.h"
#include "src/crown/ui/widgets/Card.h"
#include "src/crown/ui/widgets/FlowLayout.h"
#include "src/crown/ui/widgets/Icons.h"

namespace {

    QColor crownHomeMix(const QColor &base, const QColor &over, qreal amount) {
        return QColor::fromRgbF(base.redF() + (over.redF() - base.redF()) * amount,
                                base.greenF() + (over.greenF() - base.greenF()) * amount,
                                base.blueF() + (over.blueF() - base.blueF()) * amount);
    }

    Crown::Ui::SimpleWindow *crownHomeWindow(QWidget *widget) {
        return qobject_cast<Crown::Ui::SimpleWindow *>(widget->window());
    }

}

namespace Crown::Ui {

    // ---- ConnectButton ----

    ConnectButton::ConnectButton(QWidget *parent) : Pressable(parent), m_spin(new QVariantAnimation(this)) {
        setSizePolicy(QSizePolicy::Fixed, QSizePolicy::Fixed);
        m_spin->setStartValue(0.0);
        m_spin->setEndValue(360.0);
        m_spin->setDuration(1000);
        m_spin->setLoopCount(-1);
        connect(m_spin, &QVariantAnimation::valueChanged, this, [this](const QVariant &value) {
            m_angle = value.toReal();
            update();
        });
        connect(SimpleTheme::instance(), &SimpleTheme::changed, this, qOverload<>(&QWidget::update));
    }

    void ConnectButton::setLook(Look look, const QString &text) {
        if (m_look == look && m_text == text) return;
        m_look = look;
        m_text = text;
        setAccessibleName(text);
        updateGeometry();
        if (look == Look::Busy) {
            if (m_spin->state() != QAbstractAnimation::Running) m_spin->start();
        } else {
            m_spin->stop();
        }
        update();
    }

    void ConnectButton::setWaiting(bool waiting) {
        if (waiting == m_waiting) return;
        m_waiting = waiting;
        update();
    }

    QFont ConnectButton::actionFont() const {
        auto f = font();
        f.setPixelSize(15);
        f.setWeight(QFont::DemiBold);
        return f;
    }

    QSize ConnectButton::sizeHint() const {
        return {qMax(150, QFontMetrics(actionFont()).horizontalAdvance(m_text) + 66), 44};
    }

    void ConnectButton::paintEvent(QPaintEvent *) {
        const auto &c = Colors();
        QPainter p(this);
        p.setRenderHint(QPainter::Antialiasing);
        if (m_waiting) p.setOpacity(0.6);
        p.setPen(Qt::NoPen);
        p.setBrush(crownHomeMix(c.primary, c.onPrimary, isPressed() ? 0.15 : isHovered() ? 0.08 : 0));
        p.drawRoundedRect(QRectF(rect()), 9, 9);
        p.setFont(actionFont());
        const int x = (width() - p.fontMetrics().horizontalAdvance(m_text) - 28) / 2;
        const QRectF icon(x, (height() - 19) / 2.0, 19, 19);
        if (m_look == Look::Busy) {
            p.setPen(QPen(c.onPrimary, 2));
            p.setBrush(Qt::NoBrush);
            p.drawArc(icon.adjusted(1, 1, -1, -1), qRound(-m_angle * 16), 270 * 16);
        } else {
            Icons::Paint(p, icon, QStringLiteral("power"), c.onPrimary);
        }
        p.setPen(c.onPrimary);
        p.drawText(rect().adjusted(x + 28, 0, 0, 0), Qt::AlignLeft | Qt::AlignVCenter, m_text);
        p.setOpacity(1);
        paintFocusRing(p, rect(), 9, true);
    }

    ConnectPanel::ConnectPanel(QWidget *parent)
        : QWidget(parent),
          m_button(new ConnectButton(this)),
          m_title(MakeText({}, TextRole::Page, this)),
          m_subtitle(MakeText({}, TextRole::Sub, this)),
          m_elapsed(MakeText({}, TextRole::Sub, this)),
          m_down(MakeText({}, TextRole::Sub, this)),
          m_up(MakeText({}, TextRole::Sub, this)),
          m_rates(new QWidget(this)),
          m_light(new QWidget(this)),
          m_clock(new QTimer(this)) {
        auto *row = new QBoxLayout(QBoxLayout::LeftToRight, this);
        row->setContentsMargins(0, 8, 0, 8);
        row->setSpacing(14);
        auto *identity = new QVBoxLayout;
        identity->setSpacing(7);
        auto *heading = new QHBoxLayout;
        heading->setSpacing(10);
        m_light->setAttribute(Qt::WA_StyledBackground);
        m_light->setFixedSize(18, 18);
        heading->addWidget(m_light, 0, Qt::AlignVCenter);
        m_title->setWordWrap(true);
        heading->addWidget(m_title, 1);
        identity->addLayout(heading);
        identity->addWidget(m_subtitle);
        auto *rates = new FlowLayout(m_rates, 12);
        // FlowLayout wraps whole readings first. A single oversized reading can still wrap inside the label.
        auto *duration = new QWidget(m_rates);
        auto *clock = new QHBoxLayout(duration);
        clock->setContentsMargins(0, 0, 0, 0);
        clock->setSpacing(5);
        clock->addWidget(new LineIcon(QStringLiteral("time"), 15, duration));
        clock->addWidget(m_elapsed);
        rates->addWidget(duration);
        rates->addWidget(m_down);
        rates->addWidget(m_up);
        identity->addWidget(m_rates);
        row->addLayout(identity, 1);
        row->addWidget(m_button, 0, Qt::AlignVCenter);
        m_elapsed->setToolTip(tr("Connection time"));
        m_down->setToolTip(tr("Download"));
        m_up->setToolTip(tr("Upload"));
        connect(m_button, &ConnectButton::clicked, this, &ConnectPanel::onClicked);

        m_clock->setInterval(1000);
        connect(m_clock, &QTimer::timeout, this, &ConnectPanel::refresh);

        auto *model = ConnectionModel::instance();
        connect(model, &ConnectionModel::phaseChanged, this, &ConnectPanel::refresh);
        connect(model, &ConnectionModel::problemChanged, this, &ConnectPanel::refresh);
        connect(model, &ConnectionModel::targetChanged, this, &ConnectPanel::refresh);
        connect(model, &ConnectionModel::ratesChanged, this, &ConnectPanel::refreshRates);
        connect(SimpleTheme::instance(), &SimpleTheme::changed, this, &ConnectPanel::refresh);

        refresh();
    }

    void ConnectPanel::resizeEvent(QResizeEvent *event) {
        QWidget::resizeEvent(event);
        const bool stacked = width() < 460;
        auto *row = static_cast<QBoxLayout *>(layout());
        const auto direction = stacked ? QBoxLayout::TopToBottom : QBoxLayout::LeftToRight;
        if (row->direction() == direction) return;
        row->setDirection(direction);
        m_button->setSizePolicy(stacked ? QSizePolicy::Expanding : QSizePolicy::Fixed, QSizePolicy::Fixed);
        m_title->setStyleSheet(stacked ? QStringLiteral("font-size: 21px;") : QString());
    }

    void ConnectPanel::showEvent(QShowEvent *event) {
        QWidget::showEvent(event);
        ConnectionModel::instance()->setHomeVisible(true);
        refresh();
    }

    void ConnectPanel::hideEvent(QHideEvent *event) {
        QWidget::hideEvent(event);
        // Off screen (another section, the tray): no clock ticks; showEvent's refresh() starts it again.
        m_clock->stop();
        ConnectionModel::instance()->setHomeVisible(false);
    }

    void ConnectPanel::onClicked() {
        auto *model = ConnectionModel::instance();
        if (!model->hasServers() && model->phase() == ConnectionModel::Phase::Off) {
            if (auto *window = crownHomeWindow(this)) window->showSection(SimpleWindow::Section::Add);
            return;
        }
        model->toggle();
    }

    void ConnectPanel::refresh() {
        auto *model = ConnectionModel::instance();
        const auto phase = model->phase();
        QString title, subtitle, action;
        auto look = ConnectButton::Look::Off;
        auto navTone = NavRail::StatusTone::Off;
        switch (phase) {
            case ConnectionModel::Phase::Off:
                title = tr("Disconnected");
                if (model->hasServers()) {
                    const bool lost = model->problem() == ConnectionModel::Problem::ConnectionLost;
                    if (lost) title = tr("Connection lost");
                    subtitle = tr("Traffic goes directly");
                    action = lost ? tr("Retry") : tr("Connect");
                } else {
                    subtitle = tr("Add a server to connect");
                    action = tr("Add");
                }
                break;
            case ConnectionModel::Phase::Connecting: {
                title = tr("Connecting…");
                const auto target = model->targetProfile();
                subtitle = target != nullptr ? tr("Server: %1").arg(Servers::ServerChoice::instance()->displayName(target)) : QString();
                action = tr("Cancel");
                look = ConnectButton::Look::Busy;
                navTone = NavRail::StatusTone::Warning;
                break;
            }
            case ConnectionModel::Phase::Protected:
                title = tr("Connected");
                {
                    const auto seconds = model->connectedMs() / 1000;
                    m_elapsed->setText(QStringLiteral("%1:%2:%3").arg(seconds / 3600, 2, 10, QLatin1Char('0'))
                                           .arg(seconds / 60 % 60, 2, 10, QLatin1Char('0')).arg(seconds % 60, 2, 10, QLatin1Char('0')));
                }
                action = tr("Disconnect");
                look = ConnectButton::Look::On;
                navTone = NavRail::StatusTone::On;
                break;
            case ConnectionModel::Phase::Reconnecting:
                title = tr("Reconnecting…");
                subtitle = tr("Restoring the connection");
                action = tr("Disconnect");
                look = ConnectButton::Look::Busy;
                navTone = NavRail::StatusTone::Warning;
                break;
            case ConnectionModel::Phase::Disconnecting:
                title = tr("Disconnecting…");
                subtitle = tr("Stopping the connection");
                action = tr("Disconnect");
                look = ConnectButton::Look::Busy;
                navTone = NavRail::StatusTone::Warning;
                break;
        }
        m_button->setLook(look, action);
        // Dimmed, not disabled: a disabled button would pass its keyboard focus (and its focus ring) to the next control.
        m_button->setWaiting(phase == ConnectionModel::Phase::Disconnecting);
        m_title->setText(title);
        const auto &c = Colors();
        const QColor lamp = look == ConnectButton::Look::On ? c.good : look == ConnectButton::Look::Off ? c.outline
                           : phase == ConnectionModel::Phase::Reconnecting ? c.warning : c.primary;
        const auto style = QStringLiteral("background: %1; border: 4px solid %2; border-radius: 9px;")
                               .arg(lamp.name(), crownHomeMix(c.surface, lamp, 0.14).name());
        if (m_light->styleSheet() != style) m_light->setStyleSheet(style);
        m_subtitle->setText(BreakableText(subtitle, 12));
        m_subtitle->setVisible(!subtitle.isEmpty());

        if (phase != ConnectionModel::Phase::Protected) m_elapsed->clear();
        const bool ticking = phase == ConnectionModel::Phase::Protected && isVisible();
        if (ticking && !m_clock->isActive()) m_clock->start();
        else if (!ticking) m_clock->stop();

        if (auto *window = crownHomeWindow(this); window != nullptr && window->navRail() != nullptr) {
            window->navRail()->setStatus(title, navTone);
        }
        refreshRates();
    }

    void ConnectPanel::refreshRates() {
        auto *model = ConnectionModel::instance();
        const bool show = model->phase() == ConnectionModel::Phase::Protected && model->hasRates();
        if (show) {
            const QString down = ConnectionModel::formatRate(model->downRate());
            const QString up = ConnectionModel::formatRate(model->upRate());
            m_down->setText(QStringLiteral("↓  ") + down);
            m_up->setText(QStringLiteral("↑  ") + up);
            m_down->setAccessibleName(tr("Download") + QLatin1Char(' ') + down);
            m_up->setAccessibleName(tr("Upload") + QLatin1Char(' ') + up);
        } else if (!m_down->text().isEmpty()) {
            m_down->clear();
            m_up->clear();
            m_down->setAccessibleName({});
            m_up->setAccessibleName({});
        }
        m_down->setVisible(show);
        m_up->setVisible(show);
        m_rates->setVisible(model->phase() == ConnectionModel::Phase::Protected);
    }

}
