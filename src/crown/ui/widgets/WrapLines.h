#pragma once

#include <QList>

namespace Crown::Ui {

    // Items of these widths in lines no wider than `available`, `gap` apart, in order: an item that does not fit after
    // the others starts a new line, and an item wider than `available` takes a line of its own. Returns the indexes of
    // each line's items. The wrapping of SegmentedButton and FlowLayout (#185); pure, for crown_wrap_lines_test.
    QList<QList<int>> WrapLines(const QList<int> &widths, int available, int gap);

}
