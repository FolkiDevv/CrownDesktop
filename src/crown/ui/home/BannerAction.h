#pragma once

#include "src/crown/ui/widgets/Pressable.h"

namespace Crown::Ui {

    class Card;

    // A text button in its banner's own colour (the mockup's .tbtn: `color: inherit`), unlike TextButton's primary: the
    // problem banner (#36) and the subscription message of «Главная» (#44).
    class BannerAction : public Pressable {
        Q_OBJECT

    public:
        BannerAction(const QString &text, Card *banner, QWidget *parent);

        QSize sizeHint() const override;
        QSize minimumSizeHint() const override { return sizeHint(); }

        void setText(const QString &text);
        // Whether the keyboard brought the focus, so the next button of a changed message can show the ring too.
        using Pressable::isKeyboardFocused;

    protected:
        void paintEvent(QPaintEvent *event) override;

    private:
        QFont actionFont() const;

        QString m_text;
        Card *m_banner;
    };

}
