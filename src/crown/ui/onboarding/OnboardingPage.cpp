#include "src/crown/ui/onboarding/OnboardingPage.h"

#include <QCoreApplication>
#include <QGridLayout>
#include <QHBoxLayout>
#include <QLabel>
#include <QPainter>
#include <QResizeEvent>
#include <QScrollBar>
#include <QVBoxLayout>

#include "src/crown/CrownSettings.h"
#include "src/crown/connection/ConnectionModel.h"
#include "src/crown/onboarding/Onboarding.h"
#include "src/crown/ui/CrownUi.h"
#include "src/crown/ui/SimpleWindow.h"
#include "src/crown/ui/settings/ConnectionMethod.h"
#include "src/crown/ui/settings/ProxyAddressRow.h"
#include "src/crown/ui/theme/SimpleTheme.h"
#include "src/crown/ui/widgets/Buttons.h"
#include "src/crown/ui/widgets/Card.h"
#include "src/crown/ui/widgets/SettingsRow.h"

namespace {

    using CrownOnbMethod = Crown::Ui::ConnectionMethod::Method;

    // The mockup's .onb and .onb.narrow: the method screen's column, and the routing screen's.
    constexpr int kCrownOnbWide = 880;
    constexpr int kCrownOnbNarrow = 640;
    // Below this width of the column the three cards stand one under another (the mockup's @media max-width 900px).
    constexpr int kCrownOnbThreeColumns = 700;

    // The mockup's .badge: «Подходит большинству» and «Через VPN» on the primary container, «Напрямую» neutral.
    class CrownOnbBadge : public QWidget {
    public:
        CrownOnbBadge(const QString &text, bool primary, QWidget *parent) : QWidget(parent), m_text(text), m_primary(primary) {
            setAccessibleName(text);
            setSizePolicy(QSizePolicy::Fixed, QSizePolicy::Fixed);
            QObject::connect(Crown::Ui::SimpleTheme::instance(), &Crown::Ui::SimpleTheme::changed, this, [this] { update(); });
        }

        QSize sizeHint() const override {
            const QFontMetrics fm(badgeFont());
            return {fm.horizontalAdvance(m_text) + 16, fm.height() + 4};
        }

    protected:
        void paintEvent(QPaintEvent *) override {
            const auto &c = Crown::Ui::Colors();
            QPainter p(this);
            p.setRenderHint(QPainter::Antialiasing);
            p.setPen(Qt::NoPen);
            p.setBrush(m_primary ? c.primaryContainer : c.containerHighest);
            p.drawRoundedRect(QRectF(rect()), height() / 2.0, height() / 2.0);
            p.setFont(badgeFont());
            p.setPen(m_primary ? c.onPrimaryContainer : c.onSurfaceVariant);
            p.drawText(rect(), Qt::AlignCenter, m_text);
        }

    private:
        QFont badgeFont() const {
            QFont f = font();
            f.setPixelSize(11);
            f.setWeight(QFont::DemiBold);
            return f;
        }

        QString m_text;
        bool m_primary;
    };

    // The mockup's .radio inside a card's head: a 20 px ring, filled with a 10 px dot when chosen. Clicks go to the card.
    class CrownOnbRadio : public QWidget {
    public:
        explicit CrownOnbRadio(QWidget *parent) : QWidget(parent) {
            setFixedSize(20, 20);
            setAttribute(Qt::WA_TransparentForMouseEvents);
        }

        void setChecked(bool checked) {
            m_checked = checked;
            update();
        }

    protected:
        void paintEvent(QPaintEvent *) override {
            const auto &c = Crown::Ui::Colors();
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

    private:
        bool m_checked = false;
    };

    struct CrownOnbMethodText {
        CrownOnbMethod method;
        QString title;
        QString about;
        QStringList pros;
        QStringList cons;
    };

    // The mockup's METHODS.
    QList<CrownOnbMethodText> crownOnbMethods() {
        QStringList tunCons;
        // With the TUN service (the installer's, or a grant before) connecting asks for nothing: as «Настройки» says.
        if (!Crown::Ui::ConnectionMethod::ServiceAvailable()) {
            tunCons << QCoreApplication::translate("Crown::Ui::OnboardingPage", "Administrator permission is needed once");
        }
        tunCons << QCoreApplication::translate("Crown::Ui::OnboardingPage",
                                               "Games and downloads may go through the VPN too: «Routing» changes that");
        const QString address = Crown::Ui::ProxyAddressRow::CurrentAddress();
        CrownOnbMethodText tun{CrownOnbMethod::Tun,
                               QCoreApplication::translate("Crown::Ui::OnboardingPage", "Whole computer (TUN)"),
                               QCoreApplication::translate("Crown::Ui::OnboardingPage", "All of the computer's traffic goes through the VPN."),
                               {QCoreApplication::translate("Crown::Ui::OnboardingPage", "Every program works: browsers, messengers, games"),
                                QCoreApplication::translate("Crown::Ui::OnboardingPage", "Nothing to set up")},
                               tunCons};
        CrownOnbMethodText proxy{
            CrownOnbMethod::SystemProxy,
            QCoreApplication::translate("Crown::Ui::OnboardingPage", "System proxy"),
            QCoreApplication::translate("Crown::Ui::OnboardingPage", "Programs that follow the system's proxy setting go through the VPN."),
            {QCoreApplication::translate("Crown::Ui::OnboardingPage", "No administrator rights needed"),
             QCoreApplication::translate("Crown::Ui::OnboardingPage", "Games go directly: the ping does not grow")},
            {QCoreApplication::translate("Crown::Ui::OnboardingPage", "Works in browsers, but not in every program"),
             QCoreApplication::translate("Crown::Ui::OnboardingPage", "Discord voice and games go past the VPN")}};
        CrownOnbMethodText proxyOnly{
            CrownOnbMethod::ProxyOnly,
            QCoreApplication::translate("Crown::Ui::OnboardingPage", "Proxy only"),
            address.isEmpty()
                ? QCoreApplication::translate("Crown::Ui::OnboardingPage",
                                              "Crown waits for connections on this computer and changes nothing in the system.")
                : QCoreApplication::translate("Crown::Ui::OnboardingPage",
                                              "Crown waits for connections at %1 and changes nothing in the system.").arg(address),
            {QCoreApplication::translate("Crown::Ui::OnboardingPage", "Crown changes nothing in the system"),
             QCoreApplication::translate("Crown::Ui::OnboardingPage", "You decide which program goes through the VPN")},
            {QCoreApplication::translate("Crown::Ui::OnboardingPage",
                                         "Each program has to be set up by hand: enter the proxy address in it")}};
        return {tun, proxy, proxyOnly};
    }

    // A plus or a minus of a method: a check or a dash, then the text (the mockup's .pc).
    QWidget *crownOnbPoint(const QString &text, bool pro, QWidget *parent) {
        auto *row = new QWidget(parent);
        auto *layout = new QHBoxLayout(row);
        layout->setContentsMargins(0, 0, 0, 0);
        layout->setSpacing(8);
        auto *icon = new Crown::Ui::LineIcon(pro ? QStringLiteral("check") : QStringLiteral("minus"), 16, row);
        const auto paint = [icon, pro] { icon->setColor(pro ? Crown::Ui::Colors().good : Crown::Ui::Colors().warning); };
        paint();
        QObject::connect(Crown::Ui::SimpleTheme::instance(), &Crown::Ui::SimpleTheme::changed, icon, paint);
        layout->addWidget(icon, 0, Qt::AlignTop);
        auto *label = Crown::Ui::MakeText(text, Crown::Ui::TextRole::Body, row);
        label->setStyleSheet(QStringLiteral("font-size: 13px;"));
        // For a screen reader the mark is the word.
        label->setAccessibleName((pro ? QCoreApplication::translate("Crown::Ui::OnboardingPage", "Plus: %1")
                                      : QCoreApplication::translate("Crown::Ui::OnboardingPage", "Minus: %1"))
                                     .arg(text));
        layout->addWidget(label, 1);
        return row;
    }

    // A method as the mockup's .mcard: a radio and the title, the badge, what it is, the pluses and the minuses. Chosen, it
    // has the primary border on the lowest container; otherwise the middle container, a step higher under the cursor.
    class CrownOnbMethodCard : public Crown::Ui::Pressable {
    public:
        CrownOnbMethodCard(const CrownOnbMethodText &text, QWidget *parent) : Pressable(parent), m_method(text.method) {
            auto *layout = new QVBoxLayout(this);
            layout->setContentsMargins(16, 16, 16, 16);
            layout->setSpacing(8);
            auto *head = new QHBoxLayout;
            head->setSpacing(10);
            m_radio = new CrownOnbRadio(this);
            head->addWidget(m_radio, 0, Qt::AlignVCenter);
            head->addWidget(Crown::Ui::MakeText(text.title, Crown::Ui::TextRole::Title, this), 1);
            layout->addLayout(head);
            if (text.method == CrownOnbMethod::Tun) {
                const QString badge = QCoreApplication::translate("Crown::Ui::OnboardingPage", "Suits most people");
                layout->addWidget(new CrownOnbBadge(badge, true, this), 0, Qt::AlignLeft);
            }
            layout->addWidget(Crown::Ui::MakeText(text.about, Crown::Ui::TextRole::Sub, this));
            auto *points = new QVBoxLayout;
            points->setSpacing(6);
            for (const auto &pro : text.pros) points->addWidget(crownOnbPoint(pro, true, this));
            for (const auto &con : text.cons) points->addWidget(crownOnbPoint(con, false, this));
            layout->addLayout(points);
            layout->addStretch(1);
            setSizePolicy(QSizePolicy::Preferred, QSizePolicy::Preferred);
            setAccessibleName(text.title);
            setAccessibleDescription(text.about);
        }

        CrownOnbMethod method() const { return m_method; }

        void setChecked(bool checked) {
            m_checked = checked;
            m_radio->setChecked(checked);
            update();
        }

    protected:
        void paintEvent(QPaintEvent *) override {
            const auto &c = Crown::Ui::Colors();
            QPainter p(this);
            p.setRenderHint(QPainter::Antialiasing);
            constexpr qreal radius = 18;
            const QRectF box = QRectF(rect()).adjusted(1, 1, -1, -1);
            if (m_checked) {
                p.setBrush(c.containerLow);
                p.setPen(QPen(c.primary, 2));
            } else {
                p.setBrush(isHovered() || isPressed() ? c.containerHigh : c.container);
                p.setPen(Qt::NoPen);
            }
            p.drawRoundedRect(box, radius, radius);
            paintFocusRing(p, box, radius);
        }

    private:
        CrownOnbMethod m_method;
        CrownOnbRadio *m_radio;
        bool m_checked = false;
    };

    // The mockup's .whereis: an outlined box with a bold line and a paragraph.
    class CrownOnbHint : public QWidget {
    public:
        CrownOnbHint(const QString &title, const QString &text, QWidget *parent) : QWidget(parent) {
            auto *layout = new QVBoxLayout(this);
            layout->setContentsMargins(16, 14, 16, 14);
            layout->setSpacing(4);
            layout->addWidget(Crown::Ui::MakeText(title, Crown::Ui::TextRole::Title, this));
            layout->addWidget(Crown::Ui::MakeText(text, Crown::Ui::TextRole::Sub, this));
            QObject::connect(Crown::Ui::SimpleTheme::instance(), &Crown::Ui::SimpleTheme::changed, this, [this] { update(); });
        }

    protected:
        void paintEvent(QPaintEvent *) override {
            QPainter p(this);
            p.setRenderHint(QPainter::Antialiasing);
            p.setPen(QPen(Crown::Ui::Colors().outlineVariant, 1));
            p.setBrush(Qt::NoBrush);
            p.drawRoundedRect(QRectF(rect()).adjusted(0.5, 0.5, -0.5, -0.5), 16, 16);
        }
    };

    // The method chosen on the screen, until «Далее» applies it.
    CrownOnbMethod &crownOnbChosen() {
        static CrownOnbMethod chosen = CrownOnbMethod::Tun;
        return chosen;
    }

}

namespace Crown::Ui {

    OnboardingPage::OnboardingPage(QWidget *parent) : QScrollArea(parent) {
        setWidgetResizable(true);
        setFrameShape(QFrame::NoFrame);
        setHorizontalScrollBarPolicy(Qt::ScrollBarAlwaysOff);
        viewport()->setAutoFillBackground(false);
        auto *body = new QWidget;
        body->setAutoFillBackground(false);
        auto *row = new QHBoxLayout(body);
        row->setSpacing(0);
        m_column = new QWidget(body);
        m_column->setSizePolicy(QSizePolicy::Expanding, QSizePolicy::Preferred);
        m_screen = new QVBoxLayout(m_column);
        m_screen->setContentsMargins(0, 0, 0, 0);
        m_screen->setSpacing(0);
        row->addStretch(0);
        row->addWidget(m_column, 1, Qt::AlignTop);
        row->addStretch(0);
        setWidget(body);
        setCompact(false);
    }

    void OnboardingPage::start(Flow flow) {
        m_flow = flow;
        if (flow == Flow::NewInstallation) {
            showMethod();
        } else {
            showRouting();
        }
    }

    void OnboardingPage::setCompact(bool compact) {
        m_compact = compact;
        if (compact) widget()->layout()->setContentsMargins(16, 16, 16, 16);
        else widget()->layout()->setContentsMargins(28, 22, 28, 28);
        if (m_actions != nullptr) m_actions->setDirection(compact ? QBoxLayout::TopToBottom : QBoxLayout::LeftToRight);
        placeCards();
    }

    void OnboardingPage::resizeEvent(QResizeEvent *event) {
        QScrollArea::resizeEvent(event);
        placeCards();
    }

    void OnboardingPage::clearScreen() {
        m_cards.clear();
        m_cardsHost = nullptr;
        m_actions = nullptr;
        m_columns = 0;
        while (auto *item = m_screen->takeAt(0)) {
            if (auto *w = item->widget()) {
                w->hide();
                w->deleteLater();
            }
            delete item;
        }
    }

    void OnboardingPage::showMethod() {
        clearScreen();
        // The stored method: «Далее» applied the choice, and a TUN permission dialog dismissed meanwhile took it back.
        crownOnbChosen() = ConnectionMethod::Current();
        m_column->setMaximumWidth(kCrownOnbWide);
        auto *screen = new QWidget(m_column);
        auto *layout = new QVBoxLayout(screen);
        layout->setContentsMargins(0, 0, 0, 0);
        layout->setSpacing(8);
        layout->addWidget(MakeText(tr("Step 1 of 2"), TextRole::Label, screen));
        auto *heading = MakeText(tr("How to connect?"), TextRole::Page, screen);
        heading->setWordWrap(true);
        layout->addWidget(heading);
        layout->addWidget(MakeText(tr("Choose a method. You can change it in the settings at any time."), TextRole::Sub, screen));

        m_cardsHost = new QWidget(screen);
        m_cardsHost->setAccessibleName(tr("Connection method"));
        auto *grid = new QGridLayout(m_cardsHost);
        grid->setContentsMargins(0, 8, 0, 0);
        grid->setSpacing(10);
        for (const auto &text : crownOnbMethods()) {
            auto *card = new CrownOnbMethodCard(text, m_cardsHost);
            card->setChecked(text.method == crownOnbChosen());
            connect(card, &Pressable::clicked, this, [this, card] {
                crownOnbChosen() = card->method();
                for (auto *other : std::as_const(m_cards)) static_cast<CrownOnbMethodCard *>(other)->setChecked(other == card);
            });
            m_cards << card;
        }
        layout->addWidget(m_cardsHost);

        auto *actions = new QWidget(screen);
        m_actions = new QBoxLayout(m_compact ? QBoxLayout::TopToBottom : QBoxLayout::LeftToRight, actions);
        m_actions->setContentsMargins(0, 10, 0, 0);
        m_actions->setSpacing(8);
        m_actions->addStretch(1);
        auto *next = new TextButton(tr("Next"), TextButton::Style::Filled, actions);
        connect(next, &TextButton::clicked, this, [this] {
            const CrownOnbMethod chosen = crownOnbChosen();
            // As «Настройки»: only a change is applied (a TUN chosen while connected without the right asks for it).
            if (chosen != ConnectionMethod::Current()) ConnectionMethod::Choose(chosen, this);
            CrownSettings::instance()->setValue(Onboarding::MethodDoneKey, true);
            showRouting();
        });
        m_actions->addWidget(next, 0, Qt::AlignRight);
        layout->addWidget(actions);
        m_screen->addWidget(screen);
        placeCards();
        verticalScrollBar()->setValue(0);
        for (auto *card : std::as_const(m_cards)) {
            if (static_cast<CrownOnbMethodCard *>(card)->method() == crownOnbChosen()) card->setFocus(Qt::OtherFocusReason);
        }
    }

    void OnboardingPage::placeCards() {
        if (m_cardsHost == nullptr) return;
        const int available = viewport()->width() - (m_compact ? 32 : 56);
        const int columns = !m_compact && std::min(available, kCrownOnbWide) >= kCrownOnbThreeColumns ? 3 : 1;
        if (columns == m_columns) return;
        m_columns = columns;
        auto *grid = static_cast<QGridLayout *>(m_cardsHost->layout());
        for (auto *card : std::as_const(m_cards)) grid->removeWidget(card);
        for (int i = 0; i < 3; ++i) grid->setColumnStretch(i, 0);
        for (int i = 0; i < m_cards.size(); ++i) {
            if (columns == 3) grid->addWidget(m_cards[i], 0, i);
            else grid->addWidget(m_cards[i], i, 0);
        }
        for (int i = 0; i < columns; ++i) grid->setColumnStretch(i, 1);
    }

    void OnboardingPage::showRouting() {
        clearScreen();
        m_column->setMaximumWidth(kCrownOnbNarrow);
        const bool news = m_flow == Flow::RoutingNews;
        auto *screen = new QWidget(m_column);
        auto *layout = new QVBoxLayout(screen);
        layout->setContentsMargins(0, 0, 0, 0);
        layout->setSpacing(8);
        layout->addWidget(MakeText(news ? tr("New in Crown") : tr("Step 2 of 2"), TextRole::Label, screen));
        auto *heading = MakeText(news ? tr("New section «Routing»") : tr("What goes through the VPN"), TextRole::Page, screen);
        heading->setWordWrap(true);
        layout->addWidget(heading);
        layout->addWidget(MakeText(tr("Crown splits the traffic by itself. Now it is set up like this:"), TextRole::Sub, screen));

        struct FlowRow {
            QString title;
            QString about;
            bool vpn;
        };
        const QList<FlowRow> flows = {
            {tr("Russian sites"), tr("Banks, public services and marketplaces open as usual"), false},
            {tr("Games and launchers"),
             tr("Steam, Epic Games, CS2, Dota 2 and others: the ping does not grow, the subscription's traffic is not spent"), false},
            {tr("Everything else"), tr("Sites and programs that need the VPN"), true},
        };
        auto *group = new SettingsGroup(screen);
        for (const auto &flow : flows) {
            auto *row = new SettingsRow(flow.title, flow.about, group);
            row->setTrailing(new CrownOnbBadge(flow.vpn ? tr("Through the VPN") : tr("Directly"), flow.vpn, row));
            group->addRow(row);
        }
        layout->addSpacing(8);
        layout->addWidget(group);
        layout->addSpacing(8);
        layout->addWidget(new CrownOnbHint(
            tr("A game lags or a site does not open?"),
            tr("Open the «Routing» section and add the program or the site to your own rules: «Directly» goes past the VPN, "
               "«Through the VPN» always through it. A program can be picked from the running ones: on top are those that "
               "send the most through the VPN."),
            screen));

        auto *actions = new QWidget(screen);
        m_actions = new QBoxLayout(m_compact ? QBoxLayout::TopToBottom : QBoxLayout::LeftToRight, actions);
        m_actions->setContentsMargins(0, 10, 0, 0);
        m_actions->setSpacing(8);
        m_actions->addStretch(1);
        if (!news) {
            auto *back = new TextButton(tr("Back"), TextButton::Style::Text, actions);
            connect(back, &TextButton::clicked, this, [this] { showMethod(); });
            m_actions->addWidget(back, 0, Qt::AlignRight);
        }
        auto *open = new TextButton(tr("Open «Routing»"), TextButton::Style::Tonal, actions);
        connect(open, &TextButton::clicked, this, [this] { finish(true); });
        m_actions->addWidget(open, 0, Qt::AlignRight);
        auto *done = new TextButton(tr("Done"), TextButton::Style::Filled, actions);
        connect(done, &TextButton::clicked, this, [this] { finish(false); });
        m_actions->addWidget(done, 0, Qt::AlignRight);
        layout->addWidget(actions);
        m_screen->addWidget(screen);
        verticalScrollBar()->setValue(0);
        done->setFocus(Qt::OtherFocusReason);
    }

    void OnboardingPage::finish(bool openRouting) {
        auto *settings = CrownSettings::instance();
        settings->setValue(Onboarding::MethodDoneKey, true);
        settings->setValue(Onboarding::RoutingDoneKey, true);
        clearScreen();
        emit finished(openRouting);
    }

    void OnboardingPage::BeginAtStart(SimpleWindow *window) {
        auto *settings = CrownSettings::instance();
        const auto start = Onboarding::AtStart(settings->value(Onboarding::MethodDoneKey), settings->value(Onboarding::RoutingDoneKey),
                                               ConnectionModel::instance()->hasServers());
        for (auto it = start.writes.begin(); it != start.writes.end(); ++it) settings->setValue(it.key(), it.value());
        if (start.routingNews) window->startOnboarding(Flow::RoutingNews);
    }

    bool OnboardingPage::MethodPending() {
        return Onboarding::MethodPending(CrownSettings::instance()->value(Onboarding::MethodDoneKey));
    }

    void OnboardingPage::AfterSummary() {
        if (!MethodPending()) return;
        if (auto *window = Window()) window->startOnboarding(Flow::NewInstallation);
    }

}
