#include "src/crown/ui/widgets/PopupMenu.h"

#include <QtTest>

using Crown::Ui::PopupMenu::Placement;
using Crown::Ui::PopupMenu::Position;

class PopupPositionTest : public QObject {
    Q_OBJECT

private slots:
    void besideNearTop() {
        const QRect area(-1280, -900, 1280, 860);
        QCOMPARE(Position({-1250, -890, 160, 70}, {220, 290}, area, Placement::Beside), QPoint(-1085, -900));
        QCOMPARE(Position({-1250, -400, 160, 70}, {220, 290}, area, Placement::Beside), QPoint(-1085, -620));
    }

    void exactFitAndFallback() {
        const QRect area(100, 40, 800, 600);
        // The last available column and row still fit.
        QCOMPARE(Position({655, 310, 40, 30}, {200, 300}, area, Placement::Beside), QPoint(700, 40));
        QCOMPARE(Position({656, 310, 40, 30}, {200, 300}, area, Placement::Beside), QPoint(496, 340));
        QCOMPARE(Position({656, 500, 40, 30}, {200, 300}, area, Placement::Below), QPoint(496, 200));
        QCOMPARE(Position({656, 311, 40, 30}, {200, 300}, area, Placement::Below), QPoint(496, 40));
    }

    void partialAnchorAndLimitedSpace() {
        const QRect area(-900, 50, 900, 600);
        for (auto placement : {Placement::Below, Placement::Beside}) {
            QCOMPARE(Position({-25, 626, 40, 40}, {200, 180}, area, placement), QPoint(-200, 446));
            QCOMPARE(Position({-30, 310, 40, 40}, {200, 500}, area, placement), QPoint(-200, 50));
        }
        QCOMPARE(Position({-918, 60, 40, 30}, {200, 120}, area, Placement::Below), QPoint(-900, 90));
        QCOMPARE(Position({-880, 630, 40, 30}, {200, 120}, area, Placement::Beside), QPoint(-835, 530));
    }

    void oversizedMenu() {
        const QRect area(120, -800, 600, 700);
        for (auto placement : {Placement::Below, Placement::Beside}) {
            QCOMPARE(Position({340, -500, 60, 40}, {700, 800}, area, placement), area.topLeft());
            QCOMPARE(Position({340, -500, 60, 40}, {700, 100}, area, placement), QPoint(120, -460));
        }
        QCOMPARE(Position({340, -500, 60, 40}, {100, 800}, area, Placement::Beside), QPoint(405, -800));
    }
};

QTEST_GUILESS_MAIN(PopupPositionTest)
#include "PopupPositionTest.moc"
