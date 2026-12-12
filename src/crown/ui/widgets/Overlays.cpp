#include "src/crown/ui/widgets/Overlays.h"

#include <QApplication>
#include <QHBoxLayout>
#include <QKeyEvent>
#include <QLabel>
#include <QMouseEvent>
#include <QPainter>
#include <QTimer>
#include <QVBoxLayout>

#include "src/crown/ui/theme/SimpleTheme.h"

namespace {

    // The dialog's card: surfaceContainerHigh, 24 px corners.
    class CrownDialogCard : public QWidget {
    public:
        explicit CrownDialogCard(QWidget *parent) : QWidget(parent) {}

    protected:
        void paintEvent(QPaintEvent *) override {
            QPainter p(this);
            p.setRenderHint(QPainter::Antialiasing);
            p.setPen(Qt::NoPen);
            p.setBrush(Crown::Ui::Colors().containerHigh);
            p.drawRoundedRect(QRectF(rect()), 24, 24);
        }
    };

    constexpr int crownOverlayMargin = 16;

}

namespace Crown::Ui {

    InWindowDialog::InWindowDialog(QWidget *inWindow)
        : QWidget(inWindow->window()), m_host(inWindow->window()), m_card(new CrownDialogCard(this)) {
        setObjectName(QStringLiteral("CrownInWindowDialog"));
        setAttribute(Qt::WA_NoMousePropagation);
        setFocusPolicy(Qt::ClickFocus);
        auto *layout = new QVBoxLayout(m_card);
        layout->setContentsMargins(22, 22, 22, 14);
        layout->setSpacing(10);
        m_title = MakeText({}, TextRole::DialogTitle, m_card);
        m_title->hide();
        layout->addWidget(m_title);
        m_content = new QVBoxLayout;
        m_content->setSpacing(8);
        layout->addLayout(m_content);
        m_actions = new QHBoxLayout;
        m_actions->setSpacing(4);
        m_actions->setContentsMargins(0, 4, 0, 0);
        m_actions->addStretch(1);
        layout->addLayout(m_actions);
        m_host->installEventFilter(this);
        // Content that changes its height once shown (a text laid out in the theme's font, #44) resizes the card too.
        m_card->installEventFilter(this);
        connect(SimpleTheme::instance(), &SimpleTheme::changed, this, [this] {
            update();
            m_card->update();
        });
        hide();
    }

    void InWindowDialog::setTitle(const QString &title) {
        m_title->setText(title);
        m_title->setVisible(!title.isEmpty());
        m_card->setAccessibleName(title);
    }

    void InWindowDialog::addParagraph(const QString &text) {
        m_content->addWidget(MakeText(text, TextRole::DialogBody, m_card));
    }

    TextButton *InWindowDialog::addButton(const QString &text, const std::function<void()> &action, TextButton::Style style) {
        auto *button = new TextButton(text, style, m_card);
        m_actions->addWidget(button);
        m_buttons << button;
        connect(button, &TextButton::clicked, this, [this, action] { finish(action); });
        return button;
    }

    TextButton *InWindowDialog::addCheckedButton(const QString &text, const std::function<bool()> &accept, TextButton::Style style) {
        auto *button = new TextButton(text, style, m_card);
        m_actions->addWidget(button);
        m_buttons << button;
        connect(button, &TextButton::clicked, this, [this, accept] {
            if (m_finished || m_armed) return;
            if (!accept || accept()) finish({});
        });
        return button;
    }

    void InWindowDialog::open(QWidget *focus) {
        // The name argument keeps this building on Qt 6.2: the options-only overload is 6.3+.
        for (auto *other : m_host->findChildren<InWindowDialog *>(QString(), Qt::FindDirectChildrenOnly)) {
            if (other != this && !other->isHidden()) other->finish(other->m_onReplaced ? other->m_onReplaced : other->m_onDismiss);
        }
        // After the dismissals: a dialog closed here has already given focus back to the page.
        m_returnFocus = QApplication::focusWidget();
        place();
        show();
        raise();
        if (m_armMs > 0) {
            m_armed = true;
            for (auto *button : m_buttons) button->setEnabled(false);
            focus = this;
            QTimer::singleShot(m_armMs, this, [this] {
                m_armed = false;
                for (auto *button : m_buttons) button->setEnabled(true);
                if (!m_buttons.isEmpty()) m_buttons.first()->setFocus(Qt::OtherFocusReason);
            });
        }
        if (focus == nullptr && !m_buttons.isEmpty()) focus = m_buttons.first();
        // Without a button the dialog itself takes focus, so Esc reaches it and keys stop reaching the page behind.
        if (focus == nullptr) focus = this;
        focus->setFocus(Qt::OtherFocusReason);
    }

    void InWindowDialog::dismiss() {
        finish(m_onDismiss);
    }

    void InWindowDialog::finish(const std::function<void()> &then) {
        if (m_finished) return;
        m_finished = true;
        // Before hide(): otherwise Qt moves focus to a button of this dialog, deleted right after.
        if (m_returnFocus) m_returnFocus->setFocus(Qt::OtherFocusReason);
        hide();
        emit closed();
        deleteLater();
        if (then) then();
    }

    void InWindowDialog::place() {
        setGeometry(m_host->rect());
        const int width = qMax(200, qMin(m_maxWidth, m_host->width() - 2 * crownOverlayMargin));
        auto *layout = m_card->layout();
        layout->activate();
        int height = layout->hasHeightForWidth() ? layout->totalHeightForWidth(width) : layout->totalSizeHint().height();
        height = qMin(height, m_host->height() - 2 * crownOverlayMargin);
        m_card->setGeometry((m_host->width() - width) / 2, (m_host->height() - height) / 2, width, height);
    }

    void InWindowDialog::paintEvent(QPaintEvent *) {
        QPainter p(this);
        p.fillRect(rect(), Colors().scrim);
    }

    void InWindowDialog::mousePressEvent(QMouseEvent *event) {
        if (!m_armed && !m_card->geometry().contains(event->position().toPoint())) dismiss();
    }

    void InWindowDialog::keyPressEvent(QKeyEvent *event) {
        if (event->key() == Qt::Key_Escape) {
            dismiss();
            return;
        }
        QWidget::keyPressEvent(event);
    }

    bool InWindowDialog::eventFilter(QObject *watched, QEvent *event) {
        if (watched == m_host && event->type() == QEvent::Resize && isVisible()) place();
        if (watched == m_card && event->type() == QEvent::LayoutRequest && isVisible()) place();
        return QWidget::eventFilter(watched, event);
    }

    // Tab stays inside the dialog.
    bool InWindowDialog::focusNextPrevChild(bool next) {
        QList<QWidget *> chain;
        for (auto *w : m_card->findChildren<QWidget *>()) {
            if (w->isVisibleTo(this) && w->isEnabled() && (w->focusPolicy() & Qt::TabFocus)) chain << w;
        }
        if (chain.isEmpty()) return true;
        int i = chain.indexOf(QApplication::focusWidget());
        i = i < 0 ? 0 : (i + (next ? 1 : -1) + chain.size()) % chain.size();
        chain[i]->setFocus(next ? Qt::TabFocusReason : Qt::BacktabFocusReason);
        return true;
    }

    Snackbar *Snackbar::Show(QWidget *inWindow, const QString &text, const QString &actionText, const std::function<void()> &action) {
        auto *host = inWindow->window();
        for (auto *old : host->findChildren<Snackbar *>(QString(), Qt::FindDirectChildrenOnly)) {
            old->hide();
            old->deleteLater();
        }
        auto *bar = new Snackbar(host, text, actionText, action);
        bar->place();
        bar->show();
        bar->raise();
        return bar;
    }

    Snackbar::Snackbar(QWidget *host, const QString &text, const QString &actionText, const std::function<void()> &action)
        : QWidget(host), m_host(host), m_timer(new QTimer(this)) {
        setObjectName(QStringLiteral("CrownSnackbar"));
        setProperty("crownTone", QStringLiteral("inverse"));
        setAccessibleName(text);
        auto *layout = new QHBoxLayout(this);
        layout->setContentsMargins(16, 6, 8, 6);
        layout->setSpacing(8);
        auto *label = new QLabel(text, this);
        label->setTextFormat(Qt::PlainText);
        label->setWordWrap(true);
        label->setMinimumHeight(36);
        layout->addWidget(label, 1);
        if (!actionText.isEmpty()) {
            auto *button = new TextButton(actionText, TextButton::Style::Text, this);
            button->setOnInverse(true);
            layout->addWidget(button);
            connect(button, &TextButton::clicked, this, [this, action] {
                // Once only: a second click lands before deleteLater runs.
                if (m_acted) return;
                m_acted = true;
                m_timer->stop();
                hide();
                deleteLater();
                if (action) action();
            });
        }
        m_timer->setSingleShot(true);
        m_timer->setInterval(actionText.isEmpty() ? 4000 : 7000);
        connect(m_timer, &QTimer::timeout, this, &QObject::deleteLater);
        m_timer->start();
        host->installEventFilter(this);
        connect(SimpleTheme::instance(), &SimpleTheme::changed, this, qOverload<>(&QWidget::update));
    }

    void Snackbar::place() {
        const int maxWidth = m_host->width() - 2 * crownOverlayMargin;
        const int width = qMin(maxWidth, qMax(layout()->minimumSize().width(), qMin(560, layout()->sizeHint().width())));
        const int height = layout()->hasHeightForWidth() ? layout()->totalHeightForWidth(width) : layout()->sizeHint().height();
        setGeometry((m_host->width() - width) / 2, m_host->height() - crownOverlayMargin - height, width, height);
    }

    void Snackbar::paintEvent(QPaintEvent *) {
        QPainter p(this);
        p.setRenderHint(QPainter::Antialiasing);
        p.setPen(Qt::NoPen);
        p.setBrush(Colors().inverseSurface);
        p.drawRoundedRect(QRectF(rect()), 8, 8);
    }

    bool Snackbar::eventFilter(QObject *watched, QEvent *event) {
        if (watched == m_host && event->type() == QEvent::Resize) place();
        return QWidget::eventFilter(watched, event);
    }

    ContentSlot::ContentSlot(QWidget *parent) : QWidget(parent) {
        auto *layout = new QVBoxLayout(this);
        layout->setContentsMargins(0, 0, 0, 0);
        layout->setSpacing(0);
        hide();
    }

    void ContentSlot::setContent(QWidget *content) {
        if (content == m_content) return;
        if (m_content != nullptr) {
            layout()->removeWidget(m_content);
            m_content->hide();
            m_content->deleteLater();
        }
        m_content = content;
        if (content != nullptr) layout()->addWidget(content);
        setVisible(content != nullptr);
    }

}
