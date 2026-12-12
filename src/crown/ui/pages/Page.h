#pragma once

#include <QScrollArea>

class QLabel;
class QVBoxLayout;

namespace Crown::Ui {

    // A screen of the simple window: a scrolling column, at most 720 px wide, with an optional page title.
    class Page : public QScrollArea {
        Q_OBJECT

    public:
        enum class Placement { Left, Centre };

        explicit Page(const QString &title, Placement placement = Placement::Left, QWidget *parent = nullptr);

        QVBoxLayout *column() const { return m_column; }
        // Narrow window: smaller paddings.
        virtual void setCompact(bool compact);

    private:
        QWidget *m_body;
        QVBoxLayout *m_column;
    };

}
