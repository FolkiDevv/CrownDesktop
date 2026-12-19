#pragma once

#include <QWidget>

class QLabel;
class QVBoxLayout;

namespace Crown::Ui {

    class NavItem;
    class PlanButton;

    // Sections followed by Add, subscription or connection status and Repair.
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
        void repairRequested();
        void subscriptionRequested(int groupId, QWidget *anchor);

    protected:
        void paintEvent(QPaintEvent *event) override;

    private:
        void refreshPlan();
        void updateStatusVisibility();
        PlanButton *m_plan;
        QVBoxLayout *m_layout;
        QList<NavItem *> m_sections;
        NavItem *m_add;
        NavItem *m_repair;
        QWidget *m_status;
        QWidget *m_dot;
        QLabel *m_statusText;
        bool m_compact = false;
    };

}
