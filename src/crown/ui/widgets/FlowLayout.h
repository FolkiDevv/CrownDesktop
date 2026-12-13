#pragma once

#include <QLayout>
#include <QList>

namespace Crown::Ui {

    // Items in a row that wraps onto the next line when the width runs out (the mockup's flex-wrap: .pagehead,
    // .ruleacts). Each item keeps its own width; the layout is never narrower than its widest item, so a narrow window
    // gets more lines instead of a cut-off right edge.
    class FlowLayout : public QLayout {
    public:
        // Where the items of a line go: to the left, to the right, or the first item left and the rest right while
        // they fit in one line (the mockup's justify-content: space-between of .pagehead).
        enum class Placement { Left, Right, SpreadEnds };

        explicit FlowLayout(QWidget *parent = nullptr, int spacing = 8);
        ~FlowLayout() override;

        void setPlacement(Placement placement);

        void addItem(QLayoutItem *item) override;
        int count() const override;
        QLayoutItem *itemAt(int index) const override;
        QLayoutItem *takeAt(int index) override;
        Qt::Orientations expandingDirections() const override;
        bool hasHeightForWidth() const override { return true; }
        int heightForWidth(int width) const override;
        QSize minimumSize() const override;
        QSize sizeHint() const override;
        void setGeometry(const QRect &rect) override;

    private:
        // Lays the items out in `rect`; moves them only when `apply`. Returns the height used.
        int place(const QRect &rect, bool apply) const;

        QList<QLayoutItem *> m_items;
        Placement m_placement = Placement::Left;
    };

}
