#pragma once

#include "src/crown/ui/widgets/Pressable.h"

namespace Crown::Ui {

    // A Material 3 text-bearing button: 40 px tall, fully rounded, with an optional leading icon.
    class TextButton : public Pressable {
        Q_OBJECT

    public:
        enum class Style { Filled, Tonal, Text };

        explicit TextButton(const QString &text, Style style = Style::Text, QWidget *parent = nullptr);

        void setText(const QString &text);
        QString text() const { return m_text; }
        void setIconName(const QString &icon);
        // One button that turns from «Остановить» (tonal) into «Проверить снова» (filled) keeps the keyboard focus.
        void setButtonStyle(Style style);
        // Text buttons on the inverse surface (the snackbar's action).
        void setOnInverse(bool onInverse);

        QSize sizeHint() const override;
        QSize minimumSizeHint() const override { return sizeHint(); }

    protected:
        void paintEvent(QPaintEvent *event) override;

    private:
        QString m_text;
        QString m_icon;
        Style m_style;
        bool m_onInverse = false;
    };

    // A round icon button (Material 3 icon button / FAB family). Its diameter is free, so the same widget serves a 40 px
    // toolbar button and a large round action.
    class IconButton : public Pressable {
        Q_OBJECT

    public:
        enum class Style { Standard, Filled, Tonal };

        explicit IconButton(const QString &icon, const QString &accessibleText, Style style = Style::Standard,
                            QWidget *parent = nullptr);

        void setIconName(const QString &icon);
        void setStyle(Style style);
        void setDiameter(int diameter);
        // The icon's share of the diameter; 0.5 by default.
        void setIconScale(qreal scale);

        QSize sizeHint() const override { return {m_diameter, m_diameter}; }
        QSize minimumSizeHint() const override { return sizeHint(); }

    protected:
        void paintEvent(QPaintEvent *event) override;

    private:
        QString m_icon;
        Style m_style;
        int m_diameter = 40;
        qreal m_iconScale = 0.5;
    };

}
