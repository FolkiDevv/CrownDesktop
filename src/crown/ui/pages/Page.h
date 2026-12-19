#pragma once

#include <QScrollArea>

class QButtonGroup;
class QLabel;
class QVBoxLayout;

namespace Crown::Ui {

    // A screen of the simple window: a scrolling column, with an optional page title.
    class Page : public QScrollArea {
        Q_OBJECT

    public:
        enum class Placement { Left, Centre, CentreFillHeight };

        explicit Page(const QString &title, Placement placement = Placement::Left, QWidget *parent = nullptr);

        QVBoxLayout *column() const { return m_column; }
        // Narrow window: smaller paddings.
        virtual void setCompact(bool compact);

    signals:
        void tabChanged(int index);

    protected:
        void addTabs(const QStringList &titles);
        int currentTab() const;
        void selectTab(int index);

    private:
        QButtonGroup *m_tabs = nullptr;
        QWidget *m_body;
        QVBoxLayout *m_column;
    };

}
