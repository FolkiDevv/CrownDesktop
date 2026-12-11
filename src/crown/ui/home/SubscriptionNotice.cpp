#include "src/crown/ui/home/SubscriptionNotice.h"

#include <QCoreApplication>
#include <QDesktopServices>
#include <QHBoxLayout>
#include <QLabel>
#include <QPainter>
#include <QPointer>
#include <QResizeEvent>
#include <QSet>
#include <QAbstractTextDocumentLayout>
#include <QTextBrowser>
#include <QTextDocument>
#include <QtMath>
#include <QTextLayout>
#include <QTimer>
#include <QUrl>
#include <QVBoxLayout>

#include "include/engine/services/GroupService.h"
#include "src/crown/connection/ConnectionModel.h"
#include "src/crown/subscriptions/AnnounceLinks.h"
#include "src/crown/subscriptions/NoticeBoard.h"
#include "src/crown/subscriptions/NoticeTexts.h"
#include "src/crown/subscriptions/ProviderLinks.h"
#include "src/crown/ui/home/BannerAction.h"
#include "src/crown/ui/servers/ProviderPages.h"
#include "src/crown/ui/theme/SimpleTheme.h"
#include "src/crown/ui/widgets/Buttons.h"
#include "src/crown/ui/widgets/Overlays.h"

namespace {

    using Crown::Subscriptions::NoticeBoard;
    using Crown::Subscriptions::NoticeTexts;
    namespace Notices = Crown::Subscriptions::Notices;
    namespace Words = Crown::Subscriptions::NoticeWords;

    // The announcement asks for the height of its text, up to half the window, yet gives way to the dialog's buttons when
    // the window is shorter: then it scrolls.
    class CrownAnnounceBrowser : public QTextBrowser {
    public:
        using QTextBrowser::QTextBrowser;

        void setWanted(int height) {
            if (height == m_wanted) return;
            m_wanted = height;
            updateGeometry();
        }

        QSize sizeHint() const override { return {QTextBrowser::sizeHint().width(), m_wanted}; }
        QSize minimumSizeHint() const override { return {QTextBrowser::minimumSizeHint().width(), qMin(m_wanted, 60)}; }

    private:
        int m_wanted = 120;
    };

    // A link of the announcement opens only when it is a page Crown opens (ProviderLinks::Safe), whatever the text said.
    void crownNoticeOpenLink(const QString &href) {
        const QString link = Crown::Subscriptions::ProviderLinks::Safe(href, true);
        if (link.isEmpty()) return;
        const QUrl url(link);
        if (url.isValid()) QDesktopServices::openUrl(url);
    }

}

namespace Crown::Ui {

    ClampedText::ClampedText(int maxLines, QWidget *parent) : QWidget(parent), m_maxLines(maxLines) {
        auto *layout = new QVBoxLayout(this);
        layout->setContentsMargins(0, 0, 0, 0);
        m_label = MakeText({}, TextRole::Body, this);
        // clamp() breaks the lines itself, anywhere in a long link or key: the label never asks the page to be wider.
        m_label->setWordWrap(false);
        m_label->setSizePolicy(QSizePolicy::Ignored, QSizePolicy::Preferred);
        setSizePolicy(QSizePolicy::Ignored, QSizePolicy::Preferred);
        layout->addWidget(m_label);
    }

    void ClampedText::setText(const QString &text) {
        m_full = text;
        setAccessibleName(text);
        clamp();
    }

    void ClampedText::resizeEvent(QResizeEvent *event) {
        QWidget::resizeEvent(event);
        if (event->size().width() != event->oldSize().width()) clamp();
    }

    void ClampedText::clamp() {
        const int width = this->width();
        QString shown = m_full;
        bool cut = false;
        if (width > 0 && m_maxLines > 0 && !m_full.isEmpty()) {
            QString text = m_full;
            text.replace(QLatin1Char('\n'), QChar::LineSeparator);
            QTextLayout layout(text, m_label->font());
            QTextOption option;
            option.setWrapMode(QTextOption::WrapAtWordBoundaryOrAnywhere);
            layout.setTextOption(option);
            layout.beginLayout();
            QStringList lines;
            qsizetype lastStart = -1;
            bool over = false;
            for (QTextLine line = layout.createLine(); line.isValid(); line = layout.createLine()) {
                line.setLineWidth(width);
                if (lines.size() == m_maxLines) {
                    over = true;
                    break;
                }
                lastStart = line.textStart();
                QString part = text.mid(line.textStart(), line.textLength());
                while (!part.isEmpty() && (part.back() == QChar::LineSeparator || part.back().isSpace())) part.chop(1);
                lines << part;
            }
            layout.endLayout();
            if (over && lastStart >= 0) {
                cut = true;
                QString rest = text.mid(lastStart);
                rest.replace(QChar::LineSeparator, QLatin1Char(' '));
                // Wider than the line so the ellipsis always shows: the rest goes on past it.
                const QFontMetrics metrics(m_label->font());
                lines.last() = metrics.elidedText(rest + QStringLiteral(" …"), Qt::ElideRight, width);
            }
            shown = lines.join(QLatin1Char('\n'));
        }
        if (m_label->text() != shown) m_label->setText(shown);
        // Plain text: a tooltip would read the provider's markup as rich text.
        m_label->setToolTip(cut ? Qt::convertFromPlainText(m_full, Qt::WhiteSpaceNormal) : QString());
    }

    NoticeQuote::NoticeQuote(QWidget *parent) : Pressable(parent) {
        auto *layout = new QVBoxLayout(this);
        layout->setContentsMargins(12, 8, 12, 8);
        m_text = new ClampedText(6, this);
        layout->addWidget(m_text);
        setClickable(false);
    }

    void NoticeQuote::setText(const QString &text) {
        m_text->setText(text);
        setAccessibleName(text);
    }

    void NoticeQuote::setColor(const QColor &color) {
        m_color = color;
        update();
    }

    void NoticeQuote::paintEvent(QPaintEvent *) {
        QColor layer = m_color.isValid() ? m_color : Colors().onSurface;
        layer.setAlphaF(isClickable() && (isHovered() || isPressed()) ? 0.14 : 0.08);
        QPainter p(this);
        p.setRenderHint(QPainter::Antialiasing);
        p.setPen(Qt::NoPen);
        p.setBrush(layer);
        p.drawRoundedRect(QRectF(rect()), 8, 8);
        if (isClickable()) paintFocusRing(p, rect(), 8);
    }

    namespace AnnouncementDialog {

        void Open(QWidget *inWindow, const Subscriptions::Notices::Notice &notice) {
            const auto &facts = notice.facts;
            auto *dialog = new InWindowDialog(inWindow);
            dialog->setTitle(Words::AnnounceTitle(facts.name));
            // Read-only, it wraps a long link or key anywhere (a label would widen the dialog), copies the text as the
            // provider wrote it, and scrolls a long announcement inside the dialog. Its links never navigate it.
            auto *text = new CrownAnnounceBrowser(dialog);
            text->setSizePolicy(QSizePolicy::Expanding, QSizePolicy::Preferred);
            text->setProperty("crownText", QStringLiteral("dialogBody"));
            text->setFrameShape(QFrame::NoFrame);
            text->setOpenLinks(false);
            text->setOpenExternalLinks(false);
            text->setWordWrapMode(QTextOption::WrapAtWordBoundaryOrAnywhere);
            text->setHorizontalScrollBarPolicy(Qt::ScrollBarAlwaysOff);
            text->viewport()->setAutoFillBackground(false);
            text->document()->setDocumentMargin(0);
            const QString message = notice.message;
            const auto paint = [text, message] { text->setHtml(Subscriptions::AnnounceLinks::Html(message, Colors().primary.name())); };
            paint();
            QObject::connect(SimpleTheme::instance(), &SimpleTheme::changed, text, paint);
            QObject::connect(text, &QTextBrowser::anchorClicked, text, [](const QUrl &url) { crownNoticeOpenLink(url.toString()); });
            // As tall as its text, up to half the window: measured again whenever the text is laid out anew, by the
            // theme's font once the dialog is shown or at a new width when the window is resized.
            QPointer<QWidget> host(inWindow->window());
            const auto fit = [text, host](const QSizeF &size) {
                const int cap = qMax(160, (host != nullptr ? host->height() : 0) / 2);
                text->setWanted(qMin(qCeil(size.height()) + 2, cap));
            };
            QObject::connect(text->document()->documentLayout(), &QAbstractTextDocumentLayout::documentSizeChanged, text, fit);
            fit(text->document()->size());
            dialog->contentLayout()->addWidget(text);

            QPointer<QWidget> window(inWindow->window());
            const int gid = facts.groupId;
            if (!facts.webUrl.isEmpty()) {
                const QString url = facts.webUrl;
                dialog->addButton(Words::Account(), [window, gid, url] {
                    if (window != nullptr) ProviderPages::Open(window, gid, url, false);
                });
            }
            if (!facts.supportUrl.isEmpty()) {
                const QString url = facts.supportUrl;
                dialog->addButton(Words::Support(), [window, gid, url] {
                    if (window != nullptr) ProviderPages::Open(window, gid, url, true);
                });
            }
            auto *ok = dialog->addButton(Words::GotIt(), {}, TextButton::Style::Filled);
            dialog->open(ok);
        }

    }

    void RecheckSubscription(QWidget *inWindow, int groupId) {
        // One check at a time per subscription: more clicks would each end in their own snackbar.
        static QSet<int> running;
        if (running.contains(groupId)) return;
        running.insert(groupId);
        QPointer<QWidget> window(inWindow->window());
        const auto refusal = Engine::GroupService::Update(groupId, [window, groupId](const Subscription::UpdateOutcome &outcome) {
            running.remove(groupId);
            if (window == nullptr) return;
            if (outcome.ok()) Snackbar::Show(window, QCoreApplication::translate("Crown::Ui::SubscriptionNotice", "The subscription is updated"));
            // The error may quote the provider's announcement: one cleaned line of it.
            else Snackbar::Show(window, QCoreApplication::translate("Crown::Ui::SubscriptionNotice", "Could not update the subscription: %1").arg(Subscriptions::AnnounceLinks::OneLine(outcome.error)));
        });
        if (refusal.has_value()) {
            running.remove(groupId);
            Snackbar::Show(inWindow, QCoreApplication::translate("Crown::Ui::SubscriptionNotice", "Could not update the subscription: %1").arg(refusal->message));
        }
    }

    SubscriptionNotice::SubscriptionNotice(QWidget *parent) : Card(parent) {
        setClickable(false);
        setRadius(16);
        auto *row = contentLayout();
        row->setContentsMargins(14, 12, 8, 12);
        row->setSpacing(12);
        m_icon = new LineIcon(QStringLiteral("warn"), 22, this);
        row->addWidget(m_icon, 0, Qt::AlignTop);

        auto *texts = new QVBoxLayout;
        texts->setSpacing(2);
        m_title = MakeText({}, TextRole::Title, this);
        m_body = MakeText({}, TextRole::Body, this);
        m_body->setTextInteractionFlags(Qt::TextSelectableByMouse);
        // The announcement: three lines, the whole in «Подробнее».
        m_clampedBody = new ClampedText(3, this);
        m_quote = new NoticeQuote(this);
        connect(m_quote, &NoticeQuote::clicked, this, [this] {
            if (const auto whole = NoticeBoard::instance()->announcementOf(m_notice.groupId())) AnnouncementDialog::Open(this, *whole);
        });
        texts->addWidget(m_title);
        texts->addWidget(m_body);
        texts->addWidget(m_clampedBody);
        texts->addSpacing(4);
        texts->addWidget(m_quote);
        m_actions = new QHBoxLayout;
        m_actions->setContentsMargins(0, 4, 0, 0);
        m_actions->setSpacing(4);
        m_actions->addStretch(1);
        texts->addLayout(m_actions);
        row->addLayout(texts, 1);

        m_close = new IconButton(QStringLiteral("x"), Words::HideMessage(), IconButton::Style::Standard, this);
        m_close->setDiameter(36);
        connect(m_close, &IconButton::clicked, this, [this] { NoticeBoard::instance()->hide(m_notice); });
        row->addWidget(m_close, 0, Qt::AlignTop);

        connect(NoticeBoard::instance(), &NoticeBoard::changed, this, &SubscriptionNotice::refresh);
        connect(ConnectionModel::instance(), &ConnectionModel::problemChanged, this, &SubscriptionNotice::refresh);
        connect(SimpleTheme::instance(), &SimpleTheme::changed, this, &SubscriptionNotice::refresh);
        // Once HomePage put it into its insertion point, which it hides while there is nothing to say.
        QTimer::singleShot(0, this, &SubscriptionNotice::refresh);
    }

    BannerAction *SubscriptionNotice::addAction(const QString &text, const std::function<void()> &action) {
        auto *button = new BannerAction(text, this, this);
        connect(button, &BannerAction::clicked, this, action);
        // Before the stretch: the buttons start at the text's edge, as the mockup's .bacts.
        m_actions->insertWidget(m_actions->count() - 1, button);
        m_buttons << button;
        return button;
    }

    void SubscriptionNotice::refresh() {
        const auto home = NoticeBoard::instance()->home();
        // The problem banner tells what matters now; the subscription waits (spec «Одно место для сообщений»).
        const bool show = home.has_value() && ConnectionModel::instance()->problem() == ConnectionModel::Problem::None;
        if (QWidget *focused = window()->focusWidget(); !show && focused != nullptr && isAncestorOf(focused)) focused->clearFocus();
        if (auto *slot = qobject_cast<ContentSlot *>(parentWidget())) slot->setVisible(show);
        setVisible(show);
        if (!show) {
            m_signature.clear();
            return;
        }

        m_notice = *home;
        const auto texts = NoticeTexts::Of(m_notice);
        const bool news = m_notice.level == Notices::Level::News;
        // The board reads everything again every minute: the same message keeps its buttons, and the keyboard focus.
        const QString signature = QStringList{QString::number(m_notice.groupId()), QString::number(static_cast<int>(m_notice.level)),
                                              m_notice.token(), texts.title, texts.body, texts.quote, texts.providerLabel,
                                              texts.providerUrl, Colors().primary.name()}
                                      .join(QChar(0x1F));
        if (signature == m_signature) return;
        m_signature = signature;
        setTone(m_notice.level == Notices::Level::Blocked ? Tone::Error : m_notice.level == Notices::Level::Warning ? Tone::Warning : Tone::Info);
        const auto &c = Colors();
        const QColor fg = tone() == Tone::Error ? c.onErrorContainer : tone() == Tone::Warning ? c.onWarningContainer : c.onSecondaryContainer;
        m_icon->setIconName(news ? QStringLiteral("info") : QStringLiteral("warn"));
        m_icon->setColor(fg);
        m_title->setText(texts.title);
        m_body->setText(texts.body);
        m_body->setVisible(!news && !texts.body.isEmpty());
        m_clampedBody->setText(news ? texts.body : QString());
        m_clampedBody->setVisible(news);
        m_quote->setText(texts.quote);
        m_quote->setColor(fg);
        m_quote->setVisible(!texts.quote.isEmpty());
        // The quote of the announcement opens it whole (six lines may not hold its instructions and links).
        m_quote->setClickable(!texts.quote.isEmpty() && texts.quote == m_notice.facts.announce);
        m_close->setVisible(news);

        // The focus stays on the card's buttons rather than jump with its ring to the server card below.
        QWidget *focused = window()->focusWidget();
        const bool hadFocus = focused != nullptr && m_buttons.contains(focused);
        // From the keyboard, the next button shows its ring as the pressed one did.
        const bool keyboard = hadFocus && static_cast<BannerAction *>(focused)->isKeyboardFocused();
        if (hadFocus) focused->clearFocus();
        for (auto *button : std::as_const(m_buttons)) {
            // Deleted later: a click on it may be what started this.
            button->hide();
            button->deleteLater();
        }
        m_buttons.clear();
        const int gid = m_notice.groupId();
        const auto openProvider = [this, gid, url = texts.providerUrl, support = texts.providerIsSupport] {
            if (!ProviderPages::Open(this, gid, url, support)) {
                Snackbar::Show(this, tr("Could not open the page"));
            }
        };
        if (news) {
            addAction(Words::More(), [this] {
                if (const auto whole = NoticeBoard::instance()->announcementOf(m_notice.groupId())) AnnouncementDialog::Open(this, *whole);
            });
        } else if (m_notice.canPutOff()) {
            // As the mockup: the provider's page first, then «Позже».
            if (!texts.providerLabel.isEmpty()) addAction(texts.providerLabel, openProvider);
            addAction(Words::Later(), [this] { NoticeBoard::instance()->putOff(m_notice); });
        } else {
            addAction(Words::CheckAgain(), [this, gid] { RecheckSubscription(this, gid); });
            if (!texts.providerLabel.isEmpty()) addAction(texts.providerLabel, openProvider);
        }
        if (hadFocus && !m_buttons.isEmpty()) m_buttons.first()->setFocus(keyboard ? Qt::TabFocusReason : Qt::OtherFocusReason);
        QStringList description{texts.body};
        if (!texts.quote.isEmpty()) description << texts.quote;
        setAccessibleName(texts.title);
        setAccessibleDescription(description.join(QStringLiteral(". ")));
    }

}
