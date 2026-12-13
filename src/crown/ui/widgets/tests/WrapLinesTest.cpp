// The wrapping of a narrow window (FolkiDevv/CrownDesktop#185): the options of a segmented button and the items of a
// flow row move onto the next line instead of past the right edge.

#include <QtTest>

#include "src/crown/ui/widgets/WrapLines.h"

using Crown::Ui::WrapLines;
using Lines = QList<QList<int>>;

class WrapLinesTest : public QObject {
    Q_OBJECT

private slots:
    void nothing() {
        QCOMPARE(WrapLines({}, 200, 8), Lines{});
    }

    void allInOneLine() {
        QCOMPARE(WrapLines({60, 60, 60}, 200, 8), (Lines{{0, 1, 2}}));
    }

    // The gap counts: 60 + 8 + 60 + 8 + 60 = 196 fits in 196, not in 195.
    void exactFit() {
        QCOMPARE(WrapLines({60, 60, 60}, 196, 8), (Lines{{0, 1, 2}}));
        QCOMPARE(WrapLines({60, 60, 60}, 195, 8), (Lines{{0, 1}, {2}}));
    }

    // In order, never reordered to fill a line: the short third option stays after the long second one.
    void greedyInOrder() {
        QCOMPARE(WrapLines({120, 150, 40}, 200, 1), (Lines{{0}, {1, 2}}));
    }

    // «Весь компьютер (TUN)», «Системный прокси», «Только прокси» at the minimum width: one per line.
    void onePerLine() {
        QCOMPARE(WrapLines({198, 160, 140}, 200, 1), (Lines{{0}, {1}, {2}}));
    }

    // Wider than the place: a line of its own, the next item after it on a new line.
    void tooWide() {
        QCOMPARE(WrapLines({300, 50, 50}, 200, 8), (Lines{{0}, {1, 2}}));
        QCOMPARE(WrapLines({50, 300}, 200, 8), (Lines{{0}, {1}}));
    }
};

QTEST_GUILESS_MAIN(WrapLinesTest)
#include "WrapLinesTest.moc"
