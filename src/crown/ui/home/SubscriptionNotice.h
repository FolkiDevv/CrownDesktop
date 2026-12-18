#pragma once

#include <functional>

#include "src/crown/subscriptions/SubscriptionNotices.h"
#include "src/crown/ui/widgets/Card.h"

class QLabel;

namespace Crown::Ui {

    class BannerAction;
    class FlowLayout;
    class IconButton;

    // Plain text cut to maxLines, the last one ending in «…» (the announcement's three lines, the provider's quote).
    class ClampedText : public QWidget {
        Q_OBJECT

    public:
        ClampedText(int maxLines, QWidget *parent = nullptr);
        void setText(const QString &text);
        QLabel *label() const { return m_label; }

    protected:
        void resizeEvent(QResizeEvent *event) override;

    private:
        void clamp();

        QLabel *m_label;
        QString m_full;
        int m_maxLines;
    };

    // The provider's own words set apart from ours (Crown for Android's Quote): the placeholders' names or the
    // announcement a message quotes, up to six lines, on a faint layer of `color`. Clickable when it opens the whole
    // announcement.
    class NoticeQuote : public Pressable {
        Q_OBJECT

    public:
        explicit NoticeQuote(QWidget *parent = nullptr);
        void setText(const QString &text);
        void setColor(const QColor &color);

    protected:
        void paintEvent(QPaintEvent *event) override;

    private:
        ClampedText *m_text;
        QColor m_color;
    };

    // The whole announcement of a subscription (#44, «Объявление целиком») in a dialog inside the window: its text with
    // clickable links (http(s), tg://, t.me/, www.), the provider's account and support when it gave them, «Понятно».
    namespace AnnouncementDialog {
        void Open(QWidget *inWindow, const Subscriptions::Notices::Notice &notice);
    }

    // Updates a subscription at the user's «Проверить снова» and says how it went in a snackbar.
    void RecheckSubscription(QWidget *inWindow, int groupId);

    // The subscription message of «Главная» (#44, «Одно место для сообщений»): the one NoticeBoard::home() picks — red
    // like the problem banner when the VPN cannot work through the subscription, amber when the user has something to
    // do, the provider's announcement on a quiet card with ✕ and «Подробнее». Hidden while the problem banner is shown,
    // and its insertion point with it.
    class SubscriptionNotice : public Card {
        Q_OBJECT

    public:
        explicit SubscriptionNotice(QWidget *parent = nullptr);

    private:
        void refresh();
        BannerAction *addAction(const QString &text, const std::function<void()> &action);

        LineIcon *m_icon;
        QLabel *m_title;
        QLabel *m_body;
        ClampedText *m_clampedBody;
        NoticeQuote *m_quote;
        FlowLayout *m_actions;
        IconButton *m_close;
        QList<BannerAction *> m_buttons;
        // What the card shows now, for its buttons.
        Subscriptions::Notices::Notice m_notice;
        // What the card was last filled with; empty while it is hidden.
        QString m_signature;
    };

}
