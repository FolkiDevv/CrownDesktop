#pragma once

#include <QWidget>

class QLabel;
class QVBoxLayout;

namespace Crown::Ui {

    class NavItem;

    // The window's side navigation: «Добавить», then «Главная / Серверы / Маршрутизация / Настройки», a status line at
    // the bottom.
    // Compact (a column of icons) on a narrow window.
    class NavRail : public QWidget {
        Q_OBJECT

    public:
        explicit NavRail(QWidget *parent = nullptr);

        // Index 0 is «Добавить»; the others in the order added.
        int addItem(const QString &icon, const QString &text);
        void setCurrent(int index);
        void setCompact(bool compact);
        bool isCompact() const { return m_compact; }

        enum class StatusTone { Off, On, Warning };
        // The line at the bottom (the connection state, #36); hidden until set.
        void setStatus(const QString &text, StatusTone tone);

        QSize sizeHint() const override;

    signals:
        void currentChanged(int index);

    protected:
        void paintEvent(QPaintEvent *event) override;

    private:
        QVBoxLayout *m_layout;
        QList<NavItem *> m_items;
        QWidget *m_status;
        QWidget *m_dot;
        QLabel *m_statusText;
        bool m_compact = false;
    };

}
