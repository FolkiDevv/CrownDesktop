#pragma once

#include <QWidget>

#include "src/crown/ui/widgets/Pressable.h"

class QLabel;
class QTimer;
class QVariantAnimation;

namespace Crown::Ui {

    class HomeChip;

    // The round connect button of «Главная» (the mockup's .cbtn): grey when off, crimson when protected, a tonal disc with
    // a spinning ring while connecting or reconnecting.
    class ConnectButton : public Pressable {
        Q_OBJECT

    public:
        enum class Look { Off, Busy, On };

        explicit ConnectButton(QWidget *parent = nullptr);

        void setLook(Look look, const QString &text);
        // Dimmed while a stop runs; clicks then do nothing (ConnectionModel::toggle() ignores them).
        void setWaiting(bool waiting);

        QSize sizeHint() const override { return {kSide, kSide}; }
        QSize minimumSizeHint() const override { return sizeHint(); }

    protected:
        void paintEvent(QPaintEvent *event) override;

    private:
        // The disc is 168 px; the halo reaches 12 px beyond it and the busy focus ring 13 px, so kSide keeps 14.
        static constexpr int kDisc = 168;
        static constexpr int kSide = kDisc + 2 * 14;

        Look m_look = Look::Off;
        bool m_waiting = false;
        QString m_text;
        QVariantAnimation *m_spin;
        qreal m_angle = 0;
    };

    // An outlined chip under the button (the mockup's .ochip): the speed, the connection method that opens the settings, and the
    // local proxy's address that opens its copy menu (#170).
    class HomeChip : public Pressable {
        Q_OBJECT

    public:
        explicit HomeChip(const QString &icon, QWidget *parent = nullptr);

        void setIconName(const QString &icon);
        void setText(const QString &text);

        QSize sizeHint() const override;
        QSize minimumSizeHint() const override { return sizeHint(); }

    protected:
        void paintEvent(QPaintEvent *event) override;

    private:
        QFont chipFont() const;

        QString m_icon;
        QString m_text;
    };

    // The hero of «Главная»: the connect button, the state under it («VPN выключен», «Подключение…», «Защищено» with the
    // time, «Переподключение…»), the speed and the connection method. Driven by Crown::ConnectionModel; it also keeps
    // the status line of the side navigation and tells the model when the home screen is on screen.
    class ConnectPanel : public QWidget {
        Q_OBJECT

    public:
        explicit ConnectPanel(QWidget *parent = nullptr);

    protected:
        void showEvent(QShowEvent *event) override;
        void hideEvent(QHideEvent *event) override;

    private:
        void onClicked();
        void refresh();
        void refreshRates();
        void refreshMethod();
        void onMethodClicked();
        void openMethodSettings();
        void showProxyMenu(QWidget *anchor);

        ConnectButton *m_button;
        QLabel *m_title;
        QLabel *m_subtitle;
        HomeChip *m_down;
        HomeChip *m_up;
        HomeChip *m_method;
        // The local proxy's address while protected with TUN or the system proxy (#170); «Только прокси» shows it in m_method.
        HomeChip *m_proxy;
        QTimer *m_clock;
    };

}
