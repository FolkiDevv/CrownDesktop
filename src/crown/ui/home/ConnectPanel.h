#pragma once

#include <QWidget>

#include "src/crown/ui/widgets/Pressable.h"

class QLabel;
class QTimer;
class QVariantAnimation;

namespace Crown::Ui {

    class ConnectButton : public Pressable {
        Q_OBJECT

    public:
        enum class Look { Off, Busy, On };

        explicit ConnectButton(QWidget *parent = nullptr);

        void setLook(Look look, const QString &text);
        // Dimmed while a stop runs; clicks then do nothing (ConnectionModel::toggle() ignores them).
        void setWaiting(bool waiting);

        QSize sizeHint() const override;
        QSize minimumSizeHint() const override { return sizeHint(); }

    protected:
        void paintEvent(QPaintEvent *event) override;

    private:
        QFont actionFont() const;
        Look m_look = Look::Off;
        bool m_waiting = false;
        QString m_text;
        QVariantAnimation *m_spin;
        qreal m_angle = 0;
    };

    // The status, elapsed time, rates and primary action follow ConnectionModel.
    class ConnectPanel : public QWidget {
        Q_OBJECT

    public:
        explicit ConnectPanel(QWidget *parent = nullptr);

    protected:
        void resizeEvent(QResizeEvent *event) override;
        void showEvent(QShowEvent *event) override;
        void hideEvent(QHideEvent *event) override;

    private:
        void onClicked();
        void refresh();
        void refreshRates();
        ConnectButton *m_button;
        QLabel *m_title;
        QLabel *m_subtitle;
        QLabel *m_elapsed;
        QLabel *m_down;
        QLabel *m_up;
        QWidget *m_rates;
        QWidget *m_light;
        QTimer *m_clock;
    };

}
