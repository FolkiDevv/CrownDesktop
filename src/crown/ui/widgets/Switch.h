#pragma once

#include "src/crown/ui/widgets/Pressable.h"

class QVariantAnimation;

namespace Crown::Ui {

    // A Material 3 switch: 52x32 track, the thumb grows and slides when on.
    class Switch : public Pressable {
        Q_OBJECT

    public:
        explicit Switch(QWidget *parent = nullptr);

        bool isChecked() const { return m_checked; }
        // Without animation and without `toggled`: for loading a stored value.
        void setChecked(bool checked);
        // As a click does: animates and emits `toggled`.
        void toggle();

        // Room around the 52x32 track for the 20 px hover halo and the focus ring.
        QSize sizeHint() const override { return {60, 40}; }
        QSize minimumSizeHint() const override { return sizeHint(); }

    signals:
        // Only for a change the user made.
        void toggled(bool checked);

    protected:
        void activate() override;
        void paintEvent(QPaintEvent *event) override;

    private:
        bool m_checked = false;
        qreal m_progress = 0;
        QVariantAnimation *m_animation;
    };

    // A Material 3 segmented button: an outlined pill of options, one selected. Narrower than its options, it wraps them
    // onto more lines (the mockup's .seg{flex-wrap:wrap}), each line filled to the full width; never narrower than its
    // widest option.
    class SegmentedButton : public QWidget {
        Q_OBJECT

    public:
        explicit SegmentedButton(QWidget *parent = nullptr);

        void addOption(const QString &id, const QString &text, const QString &icon = {});
        // An id that is none of the options selects nothing.
        void setCurrent(const QString &id);
        QString current() const;

        QSize sizeHint() const override;
        QSize minimumSizeHint() const override;
        bool hasHeightForWidth() const override { return true; }
        int heightForWidth(int width) const override;

    signals:
        // Only for a change the user made.
        void currentChanged(const QString &id);

    protected:
        void paintEvent(QPaintEvent *event) override;
        void mouseMoveEvent(QMouseEvent *event) override;
        void mousePressEvent(QMouseEvent *event) override;
        void mouseReleaseEvent(QMouseEvent *event) override;
        void leaveEvent(QEvent *event) override;
        void keyPressEvent(QKeyEvent *event) override;
        void focusInEvent(QFocusEvent *event) override;
        void focusOutEvent(QFocusEvent *event) override;

    private:
        struct Option {
            QString id, text, icon;
        };
        int segmentAt(const QPoint &pos) const;
        QVector<int> segmentWidths() const;
        // The options of each line at this width.
        QVector<QVector<int>> lines(int width) const;
        // Where each option is drawn at the current size: its lines centred in the height.
        QVector<QRectF> segmentRects() const;
        void choose(int index);

        QVector<Option> m_options;
        int m_current = -1;
        int m_hovered = -1;
        int m_pressed = -1;
        bool m_keyboardFocus = false;
    };

}
