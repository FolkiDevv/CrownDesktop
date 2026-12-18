#include "src/crown/ui/widgets/PopupMenu.h"

namespace Crown::Ui::PopupMenu {

    QPoint Position(const QRect &anchor, const QSize &size, const QRect &area, Placement placement) {
        const int right = anchor.x() + anchor.width();
        const int bottom = anchor.y() + anchor.height();
        // An oversized menu starts at the available origin on that axis.
        const int maxX = area.x() + qMax(0, area.width() - size.width());
        const int maxY = area.y() + qMax(0, area.height() - size.height());
        const int besideX = right + 5;
        int x = right - size.width();
        int y = bottom;
        if (placement == Placement::Beside && besideX <= maxX) {
            x = besideX;
            y = bottom - size.height();
        } else {
            if (x < area.left()) x = anchor.left();
            if (y > maxY) y = anchor.top() - size.height();
        }
        return {qBound(area.left(), x, maxX), qBound(area.top(), y, maxY)};
    }

}
