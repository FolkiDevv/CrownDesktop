#pragma once

#include "src/crown/ui/widgets/Pressable.h"

class QBoxLayout;
class QHBoxLayout;
class QLabel;

namespace Crown::Ui {

    // A fixed-size line icon for layouts: chevrons, list icons, avatars' glyphs.
    class LineIcon : public QWidget {
        Q_OBJECT

    public:
        explicit LineIcon(const QString &icon = QStringLiteral("chevR"), int size = 20, QWidget *parent = nullptr);
        void setIconName(const QString &icon);
        // Without a colour of its own it paints in the widget's text colour (palette WindowText), which the style sheet
        // sets from the surrounding text role.
        void setColor(const QColor &color);

        QSize sizeHint() const override { return {m_size, m_size}; }
        QSize minimumSizeHint() const override { return sizeHint(); }

    protected:
        void paintEvent(QPaintEvent *event) override;

    private:
        QString m_icon;
        int m_size;
        QColor m_color;
    };

    // A Material 3 card: a rounded container surface, clickable unless setClickable(false). Either fill
    // contentLayout() or use setContent() for the mockup's standard card (avatar, label, title, subtitle, chevron).
    class Card : public Pressable {
        Q_OBJECT

    public:
        enum class Tone { Normal, Warning, Error, Info };

        explicit Card(QWidget *parent = nullptr);

        void setTone(Tone tone);
        Tone tone() const { return m_tone; }
        void setRadius(qreal radius);
        void setEmphasized(bool emphasized);
        bool isEmphasized() const { return m_emphasized; }

        // The standard content; an empty argument hides its part. Calling it again updates the texts in place.
        void setContent(const QString &icon, const QString &label, const QString &title, const QString &subtitle,
                        bool chevron = true);

        QHBoxLayout *contentLayout() const { return m_layout; }

    protected:
        void paintEvent(QPaintEvent *event) override;
        void resizeEvent(QResizeEvent *event) override;

    private:
        void arrangeContent();
        QWidget *ensureAvatar();
        void applyToneColors();

        QHBoxLayout *m_layout;
        Tone m_tone = Tone::Normal;
        qreal m_radius = 9;
        bool m_emphasized = false;
        QBoxLayout *m_details = nullptr;
        QWidget *m_avatar = nullptr;
        LineIcon *m_avatarIcon = nullptr;
        QLabel *m_label = nullptr;
        QLabel *m_title = nullptr;
        QLabel *m_subtitle = nullptr;
        LineIcon *m_chevron = nullptr;
    };

}
