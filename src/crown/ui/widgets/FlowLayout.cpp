#include "src/crown/ui/widgets/FlowLayout.h"

#include <QWidget>

#include <algorithm>

#include "src/crown/ui/widgets/WrapLines.h"

namespace Crown::Ui {

    FlowLayout::FlowLayout(QWidget *parent, int spacing) : QLayout(parent) {
        setContentsMargins(0, 0, 0, 0);
        setSpacing(spacing);
    }

    FlowLayout::~FlowLayout() {
        while (auto *item = takeAt(0)) delete item;
    }

    void FlowLayout::setPlacement(Placement placement) {
        m_placement = placement;
        invalidate();
    }

    void FlowLayout::addItem(QLayoutItem *item) {
        m_items.append(item);
    }

    int FlowLayout::count() const {
        return static_cast<int>(m_items.size());
    }

    QLayoutItem *FlowLayout::itemAt(int index) const {
        return index >= 0 && index < m_items.size() ? m_items.at(index) : nullptr;
    }

    QLayoutItem *FlowLayout::takeAt(int index) {
        return index >= 0 && index < m_items.size() ? m_items.takeAt(index) : nullptr;
    }

    Qt::Orientations FlowLayout::expandingDirections() const {
        return {};
    }

    int FlowLayout::heightForWidth(int width) const {
        return place(QRect(0, 0, width, 0), false);
    }

    QSize FlowLayout::minimumSize() const {
        QSize size;
        for (auto *item : m_items) {
            if (!item->isEmpty()) size = size.expandedTo(item->minimumSize());
        }
        const QMargins m = contentsMargins();
        return size + QSize(m.left() + m.right(), m.top() + m.bottom());
    }

    QSize FlowLayout::sizeHint() const {
        int width = 0, height = 0;
        for (auto *item : m_items) {
            if (item->isEmpty()) continue;
            const QSize hint = item->sizeHint();
            width += (width > 0 ? spacing() : 0) + hint.width();
            height = std::max(height, hint.height());
        }
        const QMargins m = contentsMargins();
        return {width + m.left() + m.right(), height + m.top() + m.bottom()};
    }

    void FlowLayout::setGeometry(const QRect &rect) {
        QLayout::setGeometry(rect);
        place(rect, true);
    }

    int FlowLayout::place(const QRect &rect, bool apply) const {
        const QRect area = rect.marginsRemoved(contentsMargins());
        const int available = std::max(0, area.width());
        QList<QLayoutItem *> items;
        QList<QSize> sizes;
        QList<int> widths;
        for (auto *item : m_items) {
            if (item->isEmpty()) continue;
            const int width = std::max(std::min(item->sizeHint().width(), available), item->minimumSize().width());
            items << item;
            sizes << QSize(width, item->hasHeightForWidth() ? item->heightForWidth(width) : item->sizeHint().height());
            widths << width;
        }

        int y = area.top();
        const auto lines = WrapLines(widths, available, spacing());
        for (const auto &line : lines) {
            int lineHeight = 0, lineWidth = -spacing();
            for (int i : line) {
                lineHeight = std::max(lineHeight, sizes[i].height());
                lineWidth += spacing() + sizes[i].width();
            }
            if (apply) {
                // SpreadEnds: the first item at the left edge, the others together at the right one.
                const int restWidth = lineWidth - sizes[line.first()].width() - spacing();
                // An item wider than the place starts at the left edge, as with Left: cut off on the right, not the left.
                int x = m_placement == Placement::Right ? std::max(area.left(), area.left() + available - lineWidth) : area.left();
                for (int k = 0; k < line.size(); k++) {
                    if (m_placement == Placement::SpreadEnds && k == 1) x = std::max(x, area.left() + available - restWidth);
                    const QSize size = sizes[line[k]];
                    items[line[k]]->setGeometry(QRect(QPoint(x, y + (lineHeight - size.height()) / 2), size));
                    x += size.width() + spacing();
                }
            }
            y += lineHeight + spacing();
        }
        const QMargins m = contentsMargins();
        return (lines.isEmpty() ? 0 : y - spacing() - area.top()) + m.top() + m.bottom();
    }

}
