#include "src/crown/ui/pages/Page.h"

#include <QButtonGroup>
#include <QHBoxLayout>
#include <QScrollBar>
#include <QToolButton>
#include <QLabel>
#include <QVBoxLayout>

#include "src/crown/ui/widgets/FlowLayout.h"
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
        column->setMaximumWidth(960);
        column->setSizePolicy(QSizePolicy::Expanding, QSizePolicy::Preferred);
        m_column = new QVBoxLayout(column);
        m_column->setContentsMargins(0, 0, 0, 0);
        m_column->setSpacing(12);
        if (placement != Placement::Left) row->addStretch(0);
        row->addWidget(column, 1, placement == Placement::CentreFillHeight ? Qt::Alignment{} : Qt::AlignTop);
        row->addStretch(0);

        if (!title.isEmpty()) {
            auto *heading = MakeText(title, TextRole::Page, column);
            heading->setWordWrap(true);
            heading->setAccessibleName(title);
            m_column->addWidget(heading);
        }
        setWidget(m_body);
        setCompact(false);
    }

    // Real checkable buttons keep Tab/Space and the exclusive group's arrow-key navigation.
    // The strip wraps with the translated captions instead of scrolling sideways.
    void Page::addTabs(const QStringList &titles) {
        m_tabs = new QButtonGroup(this);
        auto *strip = new QWidget(this);
        strip->setObjectName(QStringLiteral("CrownTabs"));
        auto *flow = new FlowLayout(strip, 10);
        flow->setContentsMargins(0, 6, 0, 8);
        for (int i = 0; i < titles.size(); ++i) {
            auto *tab = new QToolButton(strip);
            tab->setText(titles[i]);
            tab->setToolButtonStyle(Qt::ToolButtonTextOnly);
            tab->setCheckable(true);
            tab->setFocusPolicy(Qt::TabFocus);
            tab->setCursor(Qt::PointingHandCursor);
            m_tabs->addButton(tab, i);
            flow->addWidget(tab);
        }
        m_column->addWidget(strip);
        connect(m_tabs, &QButtonGroup::idClicked, this, &Page::selectTab);
    }

    int Page::currentTab() const {
        return m_tabs ? m_tabs->checkedId() : -1;
    }

    void Page::selectTab(int index) {
        auto *tab = m_tabs ? m_tabs->button(index) : nullptr;
        if (!tab) return;
        tab->setChecked(true);
        emit tabChanged(index);
        verticalScrollBar()->setValue(0);
    }

    void Page::setCompact(bool compact) {
        if (compact) m_body->layout()->setContentsMargins(12, 12, 12, 12);
        else m_body->layout()->setContentsMargins(22, 20, 22, 20);
    }

}
