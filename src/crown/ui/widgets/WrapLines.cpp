#include "src/crown/ui/widgets/WrapLines.h"

namespace Crown::Ui {

    QList<QList<int>> WrapLines(const QList<int> &widths, int available, int gap) {
        QList<QList<int>> lines;
        int used = 0;
        for (int i = 0; i < widths.size(); i++) {
            if (lines.isEmpty() || used + gap + widths[i] > available) {
                lines.append(QList<int>{i});
                used = widths[i];
            } else {
                lines.last().append(i);
                used += gap + widths[i];
            }
        }
        return lines;
    }

}
