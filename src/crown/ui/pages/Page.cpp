#include "src/crown/ui/pages/Page.h"

#include <QHBoxLayout>
#include <QLabel>
#include <QVBoxLayout>

#include "src/crown/ui/widgets/Pressable.h"

namespace Crown::Ui {

    Page::Page(const QString &title, Placement placement, QWidget *parent) : QScrollArea(parent), m_body(new QWidget) {
        setWidgetResizable(true);
        setFrameShape(QFrame::NoFrame);
        setHorizontalScrollBarPolicy(Qt::ScrollBarAlwaysOff);
        viewport()->setAutoFillBackground(false);
        m_body->setAutoFillBackground(false);

        auto *row = new QHBoxLayout(m_body);
        row->setSpacing(0);
        auto *column = new QWidget(m_body);
        column->setMaximumWidth(720);
        column->setSizePolicy(QSizePolicy::Expanding, QSizePolicy::Preferred);
        m_column = new QVBoxLayout(column);
        m_column->setContentsMargins(0, 0, 0, 0);
        m_column->setSpacing(12);
        if (placement == Placement::Centre) row->addStretch(0);
        row->addWidget(column, 1, Qt::AlignTop);
        row->addStretch(0);

        if (!title.isEmpty()) {
            auto *heading = MakeText(title, TextRole::Page, column);
            heading->setAccessibleName(title);
            m_column->addWidget(heading);
        }
        setWidget(m_body);
        setCompact(false);
    }

    void Page::setCompact(bool compact) {
        if (compact) m_body->layout()->setContentsMargins(16, 16, 16, 16);
        else m_body->layout()->setContentsMargins(28, 22, 28, 28);
    }

    QWidget *Page::makeStub(const QString &title, const QString &text) {
        auto *stub = new QWidget;
        auto *layout = new QVBoxLayout(stub);
        layout->setContentsMargins(0, 0, 0, 0);
        layout->setSpacing(6);
        if (!title.isEmpty()) layout->addWidget(MakeText(title, TextRole::Page, stub));
        layout->addWidget(MakeText(text, TextRole::Sub, stub));
        return stub;
    }

}
