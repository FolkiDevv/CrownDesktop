#include "src/crown/ui/home/ConnectPanel.h"

#include <algorithm>

#include <QLabel>
#include <QPainter>
#include <QTimer>
#include <QVBoxLayout>
#include <QVariantAnimation>

#include "include/database/DatabaseManager.h"
#include "include/database/SettingsRepo.h"
#include "include/database/entities/Profile.h"
#include "include/engine/EngineEvents.h"
#include "src/crown/CrownSettings.h"
#include "src/crown/connection/ConnectionModel.h"
#include "src/crown/servers/ServerChoice.h"
#include "src/crown/ui/NavRail.h"
#include "src/crown/ui/SimpleWindow.h"
#include "src/crown/ui/pages/SettingsPage.h"
#include "src/crown/ui/settings/ConnectionMethod.h"
#include "src/crown/ui/settings/ProxyAddressRow.h"
#include "src/crown/ui/theme/SimpleTheme.h"
#include "src/crown/ui/widgets/Icons.h"

namespace {

    QColor crownHomeMix(const QColor &base, const QColor &over, qreal amount) {
        return QColor::fromRgbF(base.redF() + (over.redF() - base.redF()) * amount,
                                base.greenF() + (over.greenF() - base.greenF()) * amount,
                                base.blueF() + (over.blueF() - base.blueF()) * amount);
    }

    QColor crownHomeAlpha(QColor color, qreal alpha) {
        color.setAlphaF(alpha);
        return color;
    }

    Crown::Ui::SimpleWindow *crownHomeWindow(QWidget *widget) {
        return qobject_cast<Crown::Ui::SimpleWindow *>(widget->window());
    }

    // Throne's mode as it is, and the choice when neither is on: «Только прокси» (#165), or TUN not applied yet (no rights so
    // far: the next connect asks).
    Crown::Ui::ConnectionMethod::Method crownHomeMethod() {
        const auto &settings = Configs::dataManager->settingsRepo;
        if (settings->spmode_vpn) return Crown::Ui::ConnectionMethod::Method::Tun;
        if (settings->spmode_system_proxy) return Crown::Ui::ConnectionMethod::Method::SystemProxy;
        return Crown::Ui::ConnectionMethod::Current();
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
        m_look = look;
        m_text = text;
        setAccessibleName(text);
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

    void ConnectButton::paintEvent(QPaintEvent *) {
        const auto &c = Colors();
        QColor bg, fg;
        switch (m_look) {
            case Look::Off: bg = c.containerHighest; fg = c.onSurfaceVariant; break;
            case Look::Busy: bg = c.primaryContainer; fg = c.onPrimaryContainer; break;
            case Look::On: bg = c.primary; fg = c.onPrimary; break;
        }
        if (!m_waiting && isPressed()) bg = crownHomeMix(bg, fg, 0.12);
        else if (!m_waiting && isHovered()) bg = crownHomeMix(bg, fg, 0.06);

        QPainter p(this);
        p.setRenderHint(QPainter::Antialiasing);
        const QPointF centre(width() / 2.0, height() / 2.0);
        const qreal r = kDisc / 2.0;

        if (m_look == Look::On) {
            p.setPen(Qt::NoPen);
            p.setBrush(crownHomeAlpha(c.primary, 0.16));
            p.drawEllipse(centre, r + 12, r + 12);
        }
        if (m_look == Look::Busy) {
            // The ring 9 px outside the disc, 4 px wide: a faint track and a quarter that turns once a second.
            const qreal ring = r + 7;
            const QRectF box(centre.x() - ring, centre.y() - ring, ring * 2, ring * 2);
            QPen track(crownHomeAlpha(c.primary, 0.18), 4);
            p.setPen(track);
            p.setBrush(Qt::NoBrush);
            p.drawEllipse(box);
            QPen arc(c.primary, 4);
            arc.setCapStyle(Qt::FlatCap);
            p.setPen(arc);
            p.drawArc(box, qRound((90 - m_angle) * 16), -90 * 16);
        }

        if (m_waiting) p.setOpacity(0.6);
        p.setPen(Qt::NoPen);
        p.setBrush(bg);
        p.drawEllipse(centre, r, r);

        QFont font = this->font();
        font.setPixelSize(15);
        font.setWeight(QFont::DemiBold);
        const QFontMetricsF fm(font);
        const qreal iconSide = 44;
        const qreal gap = 8;
        const qreal top = centre.y() - (iconSide + gap + fm.height()) / 2;
        Icons::Paint(p, QRectF(centre.x() - iconSide / 2, top, iconSide, iconSide), QStringLiteral("power"), fg);
        p.setFont(font);
        p.setPen(fg);
        p.drawText(QRectF(centre.x() - r + 12, top + iconSide + gap, kDisc - 24, fm.height()), Qt::AlignHCenter | Qt::AlignTop, m_text);
        p.setOpacity(1);
        // Outside the disc (a primary disc would hide it), and outside the spinner while busy.
        const qreal focus = (m_look == Look::Busy ? r + 12 : r + 3) + 1;
        paintFocusRing(p, QRectF(centre.x() - focus, centre.y() - focus, focus * 2, focus * 2), focus - 1);
    }

    // ---- HomeChip ----

    HomeChip::HomeChip(const QString &icon, QWidget *parent) : Pressable(parent), m_icon(icon) {
        setSizePolicy(QSizePolicy::Fixed, QSizePolicy::Fixed);
        connect(SimpleTheme::instance(), &SimpleTheme::changed, this, qOverload<>(&QWidget::update));
    }

    void HomeChip::setIconName(const QString &icon) {
        m_icon = icon;
        update();
    }

    void HomeChip::setText(const QString &text) {
        if (text == m_text) return;
        m_text = text;
        setAccessibleName(text);
        updateGeometry();
        update();
    }

    QFont HomeChip::chipFont() const {
        QFont font = this->font();
        font.setPixelSize(13);
        return font;
    }

    QSize HomeChip::sizeHint() const {
        const QFontMetrics fm(chipFont());
        return {12 + 16 + 6 + fm.horizontalAdvance(m_text) + 12, 32};
    }

    void HomeChip::paintEvent(QPaintEvent *) {
        const auto &c = Colors();
        QPainter p(this);
        p.setRenderHint(QPainter::Antialiasing);
        const QRectF r = QRectF(rect()).adjusted(0.5, 0.5, -0.5, -0.5);
        p.setPen(QPen(c.outlineVariant, 1));
        p.setBrush(isClickable() && (isHovered() || isPressed()) ? c.containerHigh : QColor(Qt::transparent));
        p.drawRoundedRect(r, 8, 8);
        Icons::Paint(p, QRectF(12, (height() - 16) / 2.0, 16, 16), m_icon, c.onSurface);
        p.setFont(chipFont());
        p.setPen(c.onSurface);
        p.drawText(QRect(12 + 16 + 6, 0, width() - 12 - 16 - 6 - 11, height()), Qt::AlignVCenter | Qt::AlignLeft, m_text);
        paintFocusRing(p, rect(), 8);
    }

    // ---- HomeChipRow ----

    namespace {
        constexpr int kChipGap = 8;
        constexpr int kChipHeight = 32;

        // Shown, or will be when the panel is: before the first show every child is hidden, but only an explicit hide counts.
        bool crownChipShown(const QWidget *chip) {
            return !chip->isHidden() || !chip->testAttribute(Qt::WA_WState_ExplicitShowHide);
        }
    }

    HomeChipRow::HomeChipRow(QWidget *parent) : QWidget(parent) {
        QSizePolicy policy(QSizePolicy::Preferred, QSizePolicy::Fixed);
        policy.setHeightForWidth(true);
        setSizePolicy(policy);
    }

    void HomeChipRow::addChip(HomeChip *chip) {
        chip->setParent(this);
        m_chips << chip;
        updateGeometry();
    }

    QList<QList<HomeChip *>> HomeChipRow::rows(int width) const {
        QList<QList<HomeChip *>> result;
        int used = 0;
        for (auto *chip : m_chips) {
            if (!crownChipShown(chip)) continue;
            const int w = chip->sizeHint().width();
            if (result.isEmpty() || used + kChipGap + w > width) {
                result.append({chip});
                used = w;
            } else {
                result.last().append(chip);
                used += kChipGap + w;
            }
        }
        return result;
    }

    QSize HomeChipRow::sizeHint() const {
        int width = 0;
        for (auto *chip : m_chips) {
            if (crownChipShown(chip)) width += (width > 0 ? kChipGap : 0) + chip->sizeHint().width();
        }
        return {width, kChipHeight};
    }

    QSize HomeChipRow::minimumSizeHint() const {
        int width = 0;
        for (auto *chip : m_chips) {
            if (crownChipShown(chip)) width = std::max(width, chip->sizeHint().width());
        }
        return {width, kChipHeight};
    }

    int HomeChipRow::heightForWidth(int width) const {
        const auto count = static_cast<int>(rows(width).size());
        return count == 0 ? 0 : count * kChipHeight + (count - 1) * kChipGap;
    }

    void HomeChipRow::relayout() {
        QList<int> shape;
        for (auto *chip : m_chips) shape << (crownChipShown(chip) ? chip->sizeHint().width() : -1);
        if (shape == m_shape) return;
        m_shape = shape;
        updateGeometry();
        // Before the first show the width is Qt's default, not the layout's: the resize and Show events place the chips then.
        if (testAttribute(Qt::WA_WState_Visible)) place();
    }

    // A chip asked for a new geometry, or the row was shown.
    bool HomeChipRow::event(QEvent *event) {
        if (event->type() == QEvent::LayoutRequest) relayout();
        else if (event->type() == QEvent::Show) place();
        return QWidget::event(event);
    }

    void HomeChipRow::resizeEvent(QResizeEvent *event) {
        QWidget::resizeEvent(event);
        place();
    }

    void HomeChipRow::place() {
        // The height for this width, held as the minimum too: a parent that does not ask heightForWidth still gives it.
        const int height = heightForWidth(width());
        if (minimumHeight() != height) setMinimumHeight(height);
        int y = 0;
        for (const auto &row : rows(width())) {
            int rowWidth = -kChipGap;
            for (auto *chip : row) rowWidth += kChipGap + chip->sizeHint().width();
            int x = std::max(0, (width() - rowWidth) / 2);
            for (auto *chip : row) {
                const QSize size = chip->sizeHint();
                chip->setGeometry(x, y, size.width(), size.height());
                x += size.width() + kChipGap;
            }
            y += kChipHeight + kChipGap;
        }
    }

    // ---- ConnectPanel ----

    ConnectPanel::ConnectPanel(QWidget *parent)
        : QWidget(parent),
          m_button(new ConnectButton(this)),
          m_title(MakeText({}, TextRole::Page, this)),
          m_subtitle(MakeText({}, TextRole::Sub, this)),
          m_down(new HomeChip(QStringLiteral("down"), this)),
          m_up(new HomeChip(QStringLiteral("up"), this)),
          m_method(new HomeChip(QStringLiteral("monitor"), this)),
          m_proxy(new HomeChip(QStringLiteral("plug"), this)),
          m_chips(new HomeChipRow(this)),
          m_clock(new QTimer(this)) {
        auto *layout = new QVBoxLayout(this);
        layout->setContentsMargins(0, 12, 0, 8);
        layout->setSpacing(0);
        layout->addWidget(m_button, 0, Qt::AlignHCenter);
        layout->addSpacing(16 - 14);
        m_title->setAlignment(Qt::AlignHCenter);
        m_subtitle->setAlignment(Qt::AlignHCenter);
        m_title->setWordWrap(true);
        m_subtitle->setWordWrap(true);
        layout->addWidget(m_title);
        layout->addSpacing(2);
        layout->addWidget(m_subtitle);
        layout->addSpacing(16);
        m_chips->addChip(m_down);
        m_chips->addChip(m_up);
        m_chips->addChip(m_method);
        m_chips->addChip(m_proxy);
        layout->addWidget(m_chips);

        m_down->setClickable(false);
        m_up->setClickable(false);
        m_down->setToolTip(tr("Download"));
        m_up->setToolTip(tr("Upload"));
        m_method->setToolTip(tr("Connection method"));
        m_proxy->setVisible(false);
        connect(m_method, &HomeChip::clicked, this, &ConnectPanel::onMethodClicked);
        connect(m_proxy, &HomeChip::clicked, this, [this] { showProxyMenu(m_proxy); });
        connect(m_button, &ConnectButton::clicked, this, &ConnectPanel::onClicked);

        m_clock->setInterval(1000);
        connect(m_clock, &QTimer::timeout, this, &ConnectPanel::refresh);

        auto *model = ConnectionModel::instance();
        connect(model, &ConnectionModel::phaseChanged, this, &ConnectPanel::refresh);
        connect(model, &ConnectionModel::targetChanged, this, &ConnectPanel::refresh);
        connect(model, &ConnectionModel::ratesChanged, this, &ConnectPanel::refreshRates);
        // The method changes through a settings commit or through the engine's own mode switches (its statusChanged
        // reaches refresh() as the model's targetChanged).
        connect(Engine::EngineEvents::instance(), &Engine::EngineEvents::settingsChanged, this, &ConnectPanel::refreshMethod);
        connect(CrownSettings::instance(), &CrownSettings::changed, this, [this](const QString &key) {
            if (key == ConnectionMethod::Key) refreshMethod();
        });
        connect(SimpleTheme::instance(), &SimpleTheme::changed, this, &ConnectPanel::refresh);

        refresh();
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
                title = tr("VPN is off");
                if (model->hasServers()) {
                    subtitle = tr("Press the button to connect");
                    action = tr("Connect");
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
                title = tr("Protected");
                subtitle = tr("Connected %1").arg(ConnectionModel::formatDuration(model->connectedMs()));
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
        // Dimmed, not disabled: a disabled button would pass its keyboard focus (and its focus ring) to the chip below.
        m_button->setWaiting(phase == ConnectionModel::Phase::Disconnecting);
        m_title->setText(title);
        // Crimson only when protected; set only on a change, as the clock refreshes every second.
        const QString titleStyle = phase == ConnectionModel::Phase::Protected
                                       ? QStringLiteral("color: %1;").arg(Colors().primary.name())
                                       : QString();
        if (m_title->styleSheet() != titleStyle) m_title->setStyleSheet(titleStyle);
        m_subtitle->setText(subtitle);
        m_subtitle->setVisible(!subtitle.isEmpty());

        const bool ticking = phase == ConnectionModel::Phase::Protected && isVisible();
        if (ticking && !m_clock->isActive()) m_clock->start();
        else if (!ticking) m_clock->stop();

        if (auto *window = crownHomeWindow(this); window != nullptr && window->navRail() != nullptr) {
            window->navRail()->setStatus(title, navTone);
        }
        refreshRates();
        refreshMethod();
    }

    void ConnectPanel::refreshRates() {
        auto *model = ConnectionModel::instance();
        const bool show = model->phase() == ConnectionModel::Phase::Protected && model->hasRates();
        if (show) {
            m_down->setText(ConnectionModel::formatRate(model->downRate()));
            m_up->setText(ConnectionModel::formatRate(model->upRate()));
        }
        m_down->setVisible(show);
        m_up->setVisible(show);
        m_chips->relayout();
    }

    // The method as crownHomeMethod() sees it. The local proxy's address (#170): in the method's chip with «Только прокси»,
    // which warns when the port is off; in a chip of its own with the others, while protected.
    void ConnectPanel::refreshMethod() {
        const auto method = crownHomeMethod();
        const QString address = ProxyAddressRow::CurrentAddress();
        const QString proxyTip = ProxyAddressRow::OpenToNetwork()
                                     ? tr("Local proxy, HTTP and SOCKS5: copy a link. The port is open to the local network.")
                                     : tr("Local proxy, HTTP and SOCKS5: copy a link");
        const bool protectedNow = ConnectionModel::instance()->phase() == ConnectionModel::Phase::Protected;
        m_proxy->setVisible(protectedNow && method != ConnectionMethod::Method::ProxyOnly && !address.isEmpty());
        m_proxy->setText(address);
        m_proxy->setToolTip(proxyTip);
        m_method->setToolTip(tr("Connection method"));
        switch (method) {
            case ConnectionMethod::Method::Tun:
                m_method->setIconName(QStringLiteral("monitor"));
                m_method->setText(tr("Whole computer (TUN)"));
                break;
            case ConnectionMethod::Method::SystemProxy:
                m_method->setIconName(QStringLiteral("globe"));
                m_method->setText(tr("System proxy"));
                break;
            case ConnectionMethod::Method::ProxyOnly:
                if (address.isEmpty()) {
                    // Nothing reaches the VPN: the settings row says where the port is turned on.
                    m_method->setIconName(QStringLiteral("warn"));
                    m_method->setText(tr("Proxy only · port turned off"));
                    m_method->setToolTip(tr("The local proxy is turned off in the classic interface's settings"));
                } else {
                    m_method->setIconName(QStringLiteral("plug"));
                    m_method->setText(tr("Proxy only · %1").arg(address));
                    m_method->setToolTip(proxyTip);
                }
                break;
        }
        m_chips->relayout();
    }

    // «Только прокси» with the port on opens the copy menu; otherwise the method's settings.
    void ConnectPanel::onMethodClicked() {
        if (crownHomeMethod() != ConnectionMethod::Method::ProxyOnly || ProxyAddressRow::CurrentAddress().isEmpty()) {
            openMethodSettings();
            return;
        }
        showProxyMenu(m_method);
    }

    void ConnectPanel::showProxyMenu(QWidget *anchor) {
        ProxyAddressRow::ShowCopyMenu(anchor, {PopupMenu::Item{tr("Connection settings"), [this] { openMethodSettings(); }}});
    }

    void ConnectPanel::openMethodSettings() {
        auto *window = crownHomeWindow(this);
        if (window == nullptr) return;
        window->showSection(SimpleWindow::Section::Settings);
        window->settingsPage()->reveal(SettingsPage::Slot::ConnectionMethod);
    }

}
